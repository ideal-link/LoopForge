package repo

import (
	"agentflow/internal/domain"
	"bytes"
	"testing"
	"time"
)

func TestRetireDeletedChatCheckpoint(t *testing.T) {
	s, err := OpenTest()
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	now := time.Now().UTC()
	check := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	run := domain.Run{ID: "run-gc", Kind: domain.RunKindWorkspace, WorkflowID: domain.ConversationWorkspaceWorkflowID, Status: "cancelled", WorkspaceCleanedAt: now, ExecutionContext: domain.TelemetryContext{ProjectID: "p", IssueID: "issue-gc"}}
	check(s.PutRun(run))
	check(s.IssuesRepo.writeIssue(domain.Issue{ID: "issue-gc", ProjectID: "p", ConversationSessionID: "chat-original", Status: "done"}))
	token, err := s.BeginWorkspaceUse(run.ID, now)
	check(err)
	check(s.SaveWorkspaceCheckpointStream(run.ID, token, now, bytes.NewBufferString("snapshot")))
	expect := func(want bool) {
		t.Helper()
		ok, err := s.RetireDeletedChatCheckpoint(run.ID, now)
		if err != nil || ok != want {
			t.Fatalf("removed=%t expected %t: %v", ok, want, err)
		}
	}
	expect(false)
	check(s.FinishWorkspaceUse(run.ID, token, now, nil, ""))
	chat := domain.AssistantSession{ID: "chat-original", ProjectID: "p", Messages: []domain.AssistantMessage{{Role: "user", Content: "test"}}}
	check(s.PutAssistantSession(1, chat))
	expect(false)
	check(s.DeleteAssistantSession(1, chat.ID))
	chat.ID = "chat-shared"
	check(s.PutAssistantSession(2, chat))
	check(s.SetAssistantSessionWorkspaceRun(2, chat.ID, "p", run.ID, true))
	expect(false)
	check(s.DeleteAssistantSession(2, chat.ID))
	child := domain.Run{ID: "run-child", Status: "cancelled", ExecutionContext: domain.TelemetryContext{ProjectID: "p", WorkspaceRunID: run.ID}}
	check(s.PutRun(child))
	expect(false)
	check(s.DeleteRun(child.ID))
	expect(true)
	expect(false)
	if _, ok := s.WorkspaceCheckpoint(run.ID); ok {
		t.Fatal("checkpoint retained")
	}
	if _, ok := s.RunState(run.ID); !ok {
		t.Fatal("run removed")
	}
	if _, ok := s.Issue("issue-gc"); !ok {
		t.Fatal("issue removed")
	}
	var n int64
	check(s.DB.Model(&workspaceCheckpointChunk{}).Where("run_id = ?", run.ID).Count(&n).Error)
	if n != 0 {
		t.Fatal("checkpoint chunks retained")
	}
}
