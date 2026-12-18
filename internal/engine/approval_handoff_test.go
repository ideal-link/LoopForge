package engine

import (
	"agentflow/internal/domain"
	"agentflow/internal/repo"
	"agentflow/internal/runtime"
	"strings"
	"testing"
)

func TestPlannedApprovalSafety(t *testing.T) {
	a := domain.WorkflowNode{ID: "sample", Type: "agent"}
	g := domain.WorkflowNode{ID: "gate", Type: "approval"}
	wf := domain.WorkflowDefinition{Nodes: []domain.WorkflowNode{a, g}}
	if _, ok := plannedApproval(wf, a.ID); !ok {
		t.Fatal("linear review missing")
	}
	edge := domain.WorkflowEdge{Source: a.ID, Target: g.ID, When: "success"}
	wf.Edges = []domain.WorkflowEdge{edge}
	for _, mutate := range []func(*domain.WorkflowDefinition){
		func(w *domain.WorkflowDefinition) { w.Edges[0].Condition = &domain.WorkflowCondition{Type: "route"} },
		func(w *domain.WorkflowDefinition) {
			w.Edges = append(w.Edges, domain.WorkflowEdge{Source: a.ID, Target: "other"})
		},
		func(w *domain.WorkflowDefinition) {
			w.Edges = append(w.Edges, domain.WorkflowEdge{Source: "other", Target: g.ID})
		},
		func(w *domain.WorkflowDefinition) { w.Nodes[1].Approvers = &domain.NodeApprovers{UserIDs: []int64{1}} },
		func(w *domain.WorkflowDefinition) {
			w.Nodes[0].GatePolicy = &domain.GatePolicy{Source: "owner", Mode: "any"}
		},
		func(w *domain.WorkflowDefinition) { w.Nodes[1].Type = "agent" },
	} {
		wf.Nodes = []domain.WorkflowNode{a, g}
		wf.Edges = []domain.WorkflowEdge{edge}
		mutate(&wf)
		if _, ok := plannedApproval(wf, a.ID); ok {
			t.Fatalf("unsafe handoff %+v", wf)
		}
	}
	for _, v := range []domain.GateResult{
		{Decision: "human", ActionRequired: "missing source"},
		{Decision: "human", ActionRequired: "[approval:other] check"},
		{Decision: "human", ActionRequired: "[approval:gate] "},
		{Decision: "human", ActionRequired: "[approval:gate] check", Route: domain.RouteValues{"other"}},
		{Decision: "fail", ActionRequired: "[approval:gate] check"},
	} {
		if handoffRequest(g, &v) != "" {
			t.Fatal(v)
		}
	}
}

func TestPlannedApprovalVideo(t *testing.T) {
	s, err := repo.OpenTest()
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	wf := domain.WorkflowDefinition{ID: "video-review", Name: "Video", SandboxProfileID: repo.TestNativeSandboxID}
	add := func(id, typ, decision, action string) {
		n := domain.WorkflowNode{ID: id, Name: id, Type: typ, MaxAttempts: 1}
		if typ == "agent" {
			n.AgentID = "agent-" + id
			n.ExecutorID = "mock"
			putGateTestAgent(t, s, n.AgentID, nil)
			a, _ := s.Agent(n.AgentID)
			a.Prompt = "[[mock:gate=" + decision + "]][[mock:action=" + action + "]]"
			if err := s.PutAgent(a); err != nil {
				t.Fatal(err)
			}
		}
		if i := len(wf.Nodes); i > 0 {
			prev := wf.Nodes[i-1].ID
			wf.Edges = append(wf.Edges, domain.WorkflowEdge{ID: "e-" + id, Source: prev, Target: id, When: "success"})
			if typ == "approval" {
				n.RejectTo = prev
			}
		}
		wf.Nodes = append(wf.Nodes, n)
	}
	add("story", "agent", "human", "[approval:script] storyboard.md")
	add("script", "approval", "", "")
	add("sample", "agent", "pass", "sample.mp4")
	add("demo", "approval", "", "")
	add("render", "agent", "pass", "")
	add("verify", "agent", "human", "[approval:usage] review.mp4")
	add("usage", "approval", "", "")
	add("delivery", "agent", "human", "separate blocker")
	if err := s.PutWorkflow(wf); err != nil {
		t.Fatal(err)
	}
	e := New(s, runtime.NewManager(t.TempDir()))
	r, err := e.Start(wf.ID, "")
	if err != nil {
		t.Fatal(err)
	}
	for _, v := range []struct{ id, notes string }{{"script", "storyboard.md"}, {"demo", "sample.mp4"}, {"usage", "review.mp4"}, {"delivery", ""}} {
		waitFor(t, s, r.ID, "waiting")
		current, _ := s.Run(r.ID)
		n := current.Nodes[v.id]
		if n == nil || n.Status != "waiting_approval" || n.ApprovalNotes != v.notes || !strings.Contains(domain.ApprovalWaitReason(current, v.id), v.notes) {
			t.Fatalf("expected %s %q got %+v", v.id, v.notes, n)
		}
		if err := e.Approve(r.ID, v.id, ""); err != nil {
			t.Fatal(err)
		}
	}
	waitFor(t, s, r.ID, "succeeded")
	done, _ := s.Run(r.ID)
	count := 0
	for _, event := range done.Events {
		if event.Type == "gate.waiting" {
			count++
		}
	}
	if count != 4 {
		t.Fatalf("got %d waits", count)
	}
}
