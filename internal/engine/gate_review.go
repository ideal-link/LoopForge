package engine

import (
	"agentflow/internal/apperr"
	"agentflow/internal/domain"
	"slices"
	"strings"
	"time"
)

func gatePolicyFor(r domain.Run, id string) *domain.GatePolicy {
	for _, step := range r.WorkflowSnapshot.Nodes {
		if step.ID == id {
			return step.GatePolicy
		}
	}
	if n := r.Nodes[id]; n != nil {
		return n.GatePolicy
	}
	return nil
}

// GateReview returns the same live assignment for the inbox and command
// paths. A missing explicit assignment never grants a substitute a vote.
func (e *Engine) GateReview(r domain.Run, id string) *domain.GateReview {
	n := r.Nodes[id]
	if n == nil || n.Status != "waiting_approval" || n.RecoveryKind() != "" || n.AwaitingRetryDecision() || r.PauseRequested || r.ExecutionContext.IsEvolutionReplay() {
		return nil
	}
	g := gatePolicyFor(r, id)
	ec := r.ExecutionContext
	if g == nil {
		if !n.Approvers.Empty() || !r.WorkflowSnapshot.ApprovalNodeApprovers(id).Empty() {
			return nil
		}
		if ec.ResponsibleUserID == 0 {
			return nil
		}
		g = &domain.GatePolicy{Source: "responsible", Mode: "any"}
	}
	v := &domain.GateReview{Source: g.Source, Mode: g.Mode, Names: map[int64]string{}}
	if err := g.Validate(); err != nil {
		v.Block = err.Error()
		return v
	}
	var p domain.Project
	if ec.ProjectID != "" {
		var ok bool
		p, ok = e.repo.Project(ec.ProjectID)
		if !ok || p.ArchivedAt != nil {
			v.Block = "项目不可用"
			return v
		}
	}
	add := func(uid int64) bool {
		if uid <= 0 {
			return false
		}
		if _, ok := v.Names[uid]; ok {
			return true
		}
		u, ok := e.repo.User(uid)
		if !ok || u.Disabled() {
			return false
		}
		if p.ID == "" {
			if uid != ec.ResponsibleUserID {
				return false
			}
		} else if !p.HasWritableMember(uid) && !(g.Source == "responsible" && e.repo.IsPlatformAdmin(u.LoginName)) {
			return false
		}
		v.Names[uid] = u.LoginName
		for _, vote := range n.GateVotes {
			if vote.Round == n.GateRound && vote.UserID == uid && vote.Action == "approve" {
				v.Approved = append(v.Approved, uid)
				return true
			}
		}
		v.Pending = append(v.Pending, uid)
		return true
	}
	switch g.Source {
	case "owner":
		add(p.OwnerID)
	case "responsible":
		add(ec.ResponsibleUserID)
	case "initiator":
		uid := ec.InitiatorID
		if uid == 0 {
			uid = ec.ResponsibleUserID
		}
		add(uid)
	case "users":
		for _, uid := range g.Users {
			if !add(uid) && g.Mode == "all" {
				v.Block = "会签人已不可用，请检查项目成员和账号状态"
			}
		}
	case "positions":
		for _, name := range g.Positions {
			found := false
			for _, uid := range p.Positions[name] {
				if add(uid) {
					found = true
				}
			}
			if !found && g.Mode == "all" {
				v.Block = "岗位「" + name + "」暂无可审批成员"
			}
		}
	}
	if len(v.Pending) == 0 && v.Block == "" {
		v.Block = "暂无可签署成员，请检查岗位及项目成员配置"
	}
	return v
}

func (e *Engine) FillGateReviews(r *domain.Run) {
	for id, n := range r.Nodes {
		if n != nil && n.Status == "waiting_approval" {
			n.GateReview = e.GateReview(*r, id)
		}
	}
}

func (e *Engine) gateVote(r *domain.Run, id string, uid int64, action, note string) (bool, error) {
	n := r.Nodes[id]
	if n == nil || n.Status != "waiting_approval" {
		return false, apperr.New(apperr.Conflict, "此门禁已处理，请刷新")
	}
	review := e.GateReview(*r, id)
	if review == nil {
		return false, nil
	}
	if review.Block != "" {
		return false, apperr.New(apperr.Conflict, review.Block)
	}
	if !slices.Contains(review.Pending, uid) {
		return false, apperr.New(apperr.Forbidden, "你不是本轮待签审批人，或已签署")
	}
	if action == "reject" && strings.TrimSpace(note) == "" {
		return false, apperr.New(apperr.Invalid, "请填写退回意见")
	}
	if len(note) > 65536 {
		return false, apperr.New(apperr.Invalid, "审批意见过长")
	}
	n.GateVotes = append(n.GateVotes, domain.GateVote{UserID: uid, Login: review.Names[uid], Action: action, Note: note, At: time.Now().UTC(), Round: n.GateRound})
	return action == "approve" && review.Mode == "all" && len(review.Pending) > 1, nil
}
