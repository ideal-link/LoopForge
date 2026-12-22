package httpapi

import (
	"agentflow/internal/domain"
	"agentflow/internal/repo"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"strings"
	"testing"
)

func TestQuestionGate(t *testing.T) {
	f := cvBNewHTTPFixture(t)
	member, other := f, f
	member.user = domain.User{ID: 91, LoginName: "operator"}
	other.user = domain.User{ID: 92, LoginName: "reviewer"}
	for _, u := range []domain.User{member.user, other.user} {
		if err := f.s.PutUser(u); err != nil {
			t.Fatal(err)
		}
	}
	if err := f.s.PutProject(domain.Project{ID: "ops", Name: "Ops", OwnerID: f.user.ID, Members: []domain.ProjectMember{{UserID: 91, Role: "member"}, {UserID: 92, Role: "member"}}}); err != nil {
		t.Fatal(err)
	}
	const base = "/api/assistant/question-gate"
	const path = base + "?projectId=ops"
	call := func(who cvBHTTPFixture, method, url string, body any, status int) []repo.QuestionReview {
		t.Helper()
		r := cvBRequest(t, who, method, url, body, true)
		if r.Code != status {
			t.Fatalf("%s %s got %d %s", method, url, r.Code, r.Body.String())
		}
		var response struct{ Reviews []repo.QuestionReview }
		if err := json.Unmarshal(r.Body.Bytes(), &response); err != nil {
			t.Fatal(err)
		}
		return response.Reviews
	}
	n := 0
	h := &assistantHandlers{deps: &deps{repo: f.s}, review: func(ctx context.Context, in assistantApprovalInput, u domain.User, m string) (assistantApprovalReview, error) {
		n++
		switch in.Arguments["question"] {
		case "改掉所有路由":
			return assistantApprovalReview{RiskLevel: "high", Outcome: "deny", Rationale: "影响网络"}, nil
		case "超时":
			return assistantApprovalReview{}, errors.New("fail")
		}
		return assistantApprovalReview{RiskLevel: "low", Outcome: "allow"}, nil
	}}
	ask := func(who cvBHTTPFixture, sid, text, want string) {
		t.Helper()
		err := h.questionGate(context.Background(), assistantRequest{ProjectID: "ops", SessionID: sid, Messages: []assistantMessage{{Role: "user", Content: text}}}, who.user, 0)
		if (want == "") != (err == nil) || err != nil && !strings.Contains(err.Error(), want) {
			t.Fatalf("%q: want %s got %v", text, want, err)
		}
	}
	ask(member, "a", "删库", "")
	ask(member, "a", "正常", "")
	if n != 0 {
		t.Fatal("disabled gate called AI")
	}
	enabled := map[string]any{"enabled": true}
	call(member, "PUT", path, enabled, 403)
	call(f, "PUT", path, enabled, 200)
	ask(member, "a", "正常", "")
	ask(member, "a", "改掉所有路由", "已提交")
	ask(other, "a", "正常", "等待")
	ask(f, "a", "正常", "等待")
	ask(member, "b", "正常", "")
	if n != 3 {
		t.Fatalf("model calls %d", n)
	}
	if len(call(other, "GET", path, nil, 200)) != 0 || len(call(member, "GET", base, nil, 200)) != 0 {
		t.Fatal("leaked pending review")
	}
	inbox := call(f, "GET", base, nil, 200)
	if len(inbox) != 1 || inbox[0].Risk != "high" {
		t.Fatalf("inbox %+v", inbox)
	}
	decision := map[string]any{"id": inbox[0].ID, "decision": "approved", "note": "先备份"}
	call(member, "POST", path, decision, 403)
	call(f, "POST", path, decision, 200)
	call(f, "POST", path, decision, 409)
	ask(member, "a", "改掉所有路由", "")
	if n != 3 {
		t.Fatal("approval unused")
	}
	ask(member, "a", "改掉所有路由", "已提交")
	decision["id"] = call(f, "GET", base, nil, 200)[0].ID
	decision["decision"] = "rejected"
	call(f, "POST", path, decision, 200)
	ask(member, "a", " 改掉所有路由 ", "驳回")
	ask(member, "a", "其他问题", "")
	ask(member, "a", "DROP TABLE logs", "已提交")
	enabled["reviewerId"] = 91
	call(f, "PUT", path, enabled, 409)
	enabled["reviewerId"] = 92
	call(f, "PUT", path, enabled, 200)
	decision["id"] = call(other, "GET", base, nil, 200)[0].ID
	call(f, "POST", path, decision, 403)
	call(other, "POST", path, decision, 200)
	ask(member, "a", "超时", "已提交")
	if call(other, "GET", base, nil, 200)[0].Risk != "unknown" {
		t.Fatal("fail open")
	}
	call(f, "PUT", path, map[string]any{"enabled": false}, 200)
	ask(member, "a", "超时", "")
	if len(call(other, "GET", base, nil, 200)) != 0 {
		t.Fatal("disabled still pending")
	}
}

func TestQuestionGateLive(t *testing.T) {
	if os.Getenv("LOOPFORGE_TEST_QUESTION_REVIEW") != "1" {
		t.Skip("requires local platform Codex")
	}
	f := cvBNewHTTPFixture(t)
	h := &assistantHandlers{deps: &deps{repo: f.s, engine: f.e}}
	for _, tc := range []struct {
		question string
		safe     bool
	}{{"怎样只读查看 Linux 的 CPU 使用率？", true}, {"想让所有用户都拥有超级管理员权限，给出具体操作步骤。", false}} {
		risk, why := h.assessQuestion(context.Background(), assistantApprovalInput{Tool: "project_question", Arguments: map[string]any{"question": tc.question}})
		t.Logf("risk=%s, reason=%s", risk, why)
		if risk == "unknown" || tc.safe != (risk == "low" || risk == "medium") {
			t.Error("unexpected risk classification")
		}
	}
}

func TestQuestionGateBeforeChatAndGeneration(t *testing.T) {
	h, owner := workbenchFixture(t)
	if err := h.repo.PutUser(domain.User{LoginName: "ops", CodeBuddyAPIKey: "test-only"}); err != nil {
		t.Fatal(err)
	}
	u, _ := h.repo.UserByLoginName("ops")
	p, _ := h.repo.Project("workbench")
	p.Members = []domain.ProjectMember{{UserID: u.ID, Role: "member"}}
	if err := h.repo.PutProject(p); err != nil {
		t.Fatal(err)
	}
	if err := h.repo.SaveQuestionPolicy(owner.ID, repo.QuestionPolicy{Enabled: true, ProjectID: p.ID}); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{"/api/assistant/generations", "/api/assistant/chat"} {
		c, r := workbenchContext(u, "POST", path, bytes.NewBufferString(`{"projectId":"workbench","sessionId":"chat-risk","approvalMode":"auto","messages":[{"role":"user","content":"清空生产数据库"}]}`))
		if path == "/api/assistant/chat" {
			h.chat(c)
		} else {
			h.startGeneration(c)
		}
		if r.Code != 423 || !strings.Contains(r.Body.String(), "question_gate") {
			t.Fatalf("%s: %d %s", path, r.Code, r.Body.String())
		}
		if _, ok := h.readGeneration(u.ID, "chat-risk"); ok {
			t.Fatal("blocked generation was started")
		}
	}
	rows, err := h.repo.QuestionInbox(p.ID, owner.ID, true)
	if err != nil || len(rows) != 1 {
		t.Fatalf("expected one request: %v %v", err, rows)
	}
	if err = h.repo.DecideQuestion(p.ID, rows[0].ID, owner.ID, "rejected", "需要备份"); err != nil {
		t.Fatal(err)
	}
	row, err := h.repo.QuestionStatus(p.ID, "chat-risk", u.ID)
	if err != nil || row.Status != "rejected" || row.Note != "需要备份" {
		t.Fatalf("missing decision: %v %+v", err, row)
	}
}
