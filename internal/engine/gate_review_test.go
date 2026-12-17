package engine

import (
	"agentflow/internal/domain"
	"testing"
)

func TestGateRoundAndPositionChange(t *testing.T) {
	e, _ := cvEEngine(t)
	e.executeRuns = false
	p := domain.Project{ID: "review", Name: "Review", OwnerID: 1, Members: []domain.ProjectMember{{UserID: 96, Role: "member"}}, Positions: map[string][]int64{"QA": {1, 96}}}
	if err := e.repo.PutUser(domain.User{ID: 96, LoginName: "tester96"}); err != nil {
		t.Fatal(err)
	}
	if err := e.repo.PutProject(p); err != nil {
		t.Fatal(err)
	}
	g := &domain.GatePolicy{Source: "positions", Positions: []string{"QA"}, Mode: "all"}
	r := domain.Run{ID: "round-test", Status: "waiting", ExecutionContext: domain.TelemetryContext{ProjectID: p.ID, ResponsibleUserID: 1}, WorkflowSnapshot: domain.WorkflowDefinition{ID: "wf", Nodes: []domain.WorkflowNode{{ID: "gate", Type: "approval", GatePolicy: g}}}, Nodes: map[string]*domain.NodeRun{"gate": {NodeID: "gate", Status: "waiting_approval", Attempt: 1}}}
	e.event(&r, "gate", "gate.waiting", "")
	if partial, err := e.gateVote(&r, "gate", 1, "approve", "同意"); !partial || err != nil {
		t.Fatal(partial, err)
	}
	if v := e.GateReview(r, "gate"); len(v.Pending) != 1 || v.Pending[0] != 96 {
		t.Fatal(v)
	}
	e.event(&r, "gate", "gate.waiting", "")
	if v := e.GateReview(r, "gate"); len(v.Pending) != 2 || len(v.Approved) > 0 {
		t.Fatal(v)
	}
	p, _ = e.repo.Project("review")
	p.Positions["QA"] = []int64{1}
	if err := e.repo.PutProject(p); err != nil {
		t.Fatal(err)
	}
	if _, err := e.gateVote(&r, "gate", 96, "approve", ""); err == nil {
		t.Fatal("former position holder could sign")
	}
	if partial, err := e.gateVote(&r, "gate", 1, "approve", ""); partial || err != nil {
		t.Fatal(partial, err)
	}
}
