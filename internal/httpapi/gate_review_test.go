package httpapi

import (
	"agentflow/internal/domain"
	"encoding/json"
	"strings"
	"testing"
	"time"
)

func TestAssignedGate(t *testing.T) {
	a := cvBNewHTTPFixture(t)
	a.e.ConfigureExecution("test", "", time.Minute, false)
	b, c := a, a
	b.user = domain.User{ID: 90, LoginName: "director"}
	c.user = domain.User{ID: 91, LoginName: "lead"}
	for _, u := range []domain.User{b.user, c.user} {
		if err := a.s.PutUser(u); err != nil {
			t.Fatal(err)
		}
	}
	p := domain.Project{ID: "gate-test", OwnerID: a.user.ID, Name: "demo", Members: []domain.ProjectMember{{UserID: 90, Role: "member"}, {UserID: 91, Role: "member"}}, Positions: map[string][]int64{"编导": {90, 91}, "审核": {91}}}
	if err := a.s.PutProject(p); err != nil {
		t.Fatal(err)
	}
	seed := func(id string, g *domain.GatePolicy) {
		wf := domain.WorkflowDefinition{ID: "gate-fixture", Nodes: []domain.WorkflowNode{{ID: "start", Type: "script"}, {ID: "gate", Type: "approval", GatePolicy: g, RejectTo: "start"}}, Edges: []domain.WorkflowEdge{{Source: "start", Target: "gate"}}}
		r := domain.Run{ID: id, Status: "waiting", WorkflowID: wf.ID, WorkflowSnapshot: wf, ExecutionContext: domain.TelemetryContext{ProjectID: p.ID, ResponsibleUserID: 90, InitiatorID: 91}, Nodes: map[string]*domain.NodeRun{"start": {NodeID: "start", Status: "succeeded", Attempt: 1}, "gate": {NodeID: "gate", Status: "waiting_approval", Attempt: 1, GatePolicy: g, GateRound: 1}}}
		if err := a.s.PutRun(r); err != nil {
			t.Fatal(err)
		}
	}
	post := func(f cvBHTTPFixture, id, action string, status int) {
		r := cvBRequest(t, f, "POST", "/api/runs/"+id+"/"+action, map[string]any{"nodeId": "gate", "reason": "补充片尾", "context": "checked"}, true)
		if r.Code != status {
			t.Fatalf("%s %s %d %s", id, action, r.Code, r.Body.String())
		}
	}
	seed("multi", &domain.GatePolicy{Source: "positions", Mode: "all", Positions: []string{"编导", "审核"}})
	post(a, "multi", "approve", 403)
	post(a, "multi", "reject", 403)
	post(b, "multi", "approve", 200)
	post(b, "multi", "approve", 403)
	resp := cvBRequest(t, c, "GET", "/api/runs", nil, true)
	var runs []domain.Run
	if err := json.Unmarshal(resp.Body.Bytes(), &runs); err != nil {
		t.Fatal(err)
	}
	found := false
	for _, run := range runs {
		if run.ID == "multi" {
			found = true
			v := run.Nodes["gate"].GateReview
			if run.Status != "waiting" || v == nil || len(v.Pending) != 1 || v.Pending[0] != 91 {
				t.Fatalf("inbox %+v", v)
			}
		}
	}
	if !found {
		t.Fatal("missing waiting run")
	}
	post(c, "multi", "approve", 200)
	r, _ := a.s.RunState("multi")
	if r.Status != "running" || len(r.Nodes["gate"].GateVotes) != 2 {
		t.Fatalf("final %s %+v", r.Status, r.Nodes["gate"].GateVotes)
	}
	seed("single", &domain.GatePolicy{Source: "users", Mode: "any", Users: []int64{90, 91}})
	post(c, "single", "reject", 200)
	r, _ = a.s.RunState("single")
	if r.Nodes["start"].Status != "pending" || len(r.Nodes["gate"].GateVotes) != 1 || !strings.Contains(r.Nodes["gate"].GateVotes[0].Note, "片尾") {
		t.Fatal("missing rejection")
	}
	seed("empty", &domain.GatePolicy{Source: "positions", Mode: "any", Positions: []string{"空岗"}})
	post(a, "empty", "approve", 409)
	seed("default", nil)
	post(a, "default", "approve", 403)
	post(b, "default", "approve", 200)
	seed("owner", &domain.GatePolicy{Source: "owner", Mode: "any"})
	post(a, "owner", "approve", 200)
	seed("starter", &domain.GatePolicy{Source: "initiator", Mode: "any"})
	post(b, "starter", "approve", 403)
	post(c, "starter", "approve", 200)
}
