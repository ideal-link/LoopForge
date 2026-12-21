package httpapi

import (
	"agentflow/internal/domain"
	"agentflow/internal/engine"
	"agentflow/internal/runtime"
	"bytes"
	"encoding/json"
	"github.com/gin-gonic/gin"
	"os"
	"path/filepath"
	goruntime "runtime"
	"testing"
)

func TestConversationCleanupSelection(t *testing.T) {
	for _, mode := range []string{"delete", "keep", "new-reference", "lease", "new-loop"} {
		t.Run(mode, func(t *testing.T) {
			h, owner := workbenchFixture(t)
			h.engine = engine.New(h.repo, runtime.NewManager(t.TempDir()))
			const chat = "chat-example"
			const id = "run-123"
			create := func(session string) {
				if err := h.repo.PutAssistantSession(owner.ID, domain.AssistantSession{ID: session, ProjectID: "workbench", Messages: []domain.AssistantMessage{{Role: "user", Content: "hello"}}}); err != nil {
					t.Fatal(err)
				}
				if err := h.repo.SetAssistantSessionWorkspaceRun(owner.ID, session, "workbench", id, true); err != nil {
					t.Fatal(err)
				}
			}
			run := domain.Run{ID: id, Kind: domain.RunKindWorkspace, WorkflowID: domain.ConversationWorkspaceWorkflowID, Status: "waiting", Nodes: map[string]*domain.NodeRun{}, ExecutionContext: domain.TelemetryContext{ProjectID: "workbench", ResponsibleUserID: owner.ID}}
			if err := h.repo.PutRun(run); err != nil {
				t.Fatal(err)
			}
			create(chat)
			root := h.engine.RunWorkspace(id)
			if err := os.MkdirAll(root, 0700); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(root, "example"), bytes.Repeat([]byte("x"), 8192), 0600); err != nil {
				t.Fatal(err)
			}
			call := func(method, query string) []byte {
				c, w := workbenchContext(owner, method, "/?"+query, bytes.NewBuffer(nil))
				c.Params = gin.Params{{Key: "id", Value: chat}}
				h.session(c)
				if w.Code != 200 {
					t.Fatalf("%s %d %s", method, w.Code, w.Body.String())
				}
				return w.Body.Bytes()
			}
			var plan conversationCleanupPreview
			raw := call("GET", "view=cleanup")
			if json.Unmarshal(raw, &plan) != nil || len(plan.WorkspaceIDs) != 1 || plan.WorkspaceBytes < 8192 {
				t.Fatalf("preview %s", raw)
			}
			q := "cleanup=selected&workspace=" + id
			switch mode {
			case "keep":
				q = "cleanup=selected&workspace=run-other"
			case "new-reference":
				create("chat-other")
			case "lease":
				if _, err := h.engine.BeginConversationWorkspaceUse(id); err != nil {
					t.Fatal(err)
				}
			case "new-loop":
				if err := h.repo.PutRun(domain.Run{ID: "run-456", Status: "cancelled", ExecutionContext: domain.TelemetryContext{ProjectID: "workbench", WorkspaceRunID: id}}); err != nil {
					t.Fatal(err)
				}
			}
			reply := call("DELETE", q)
			_, exists := h.repo.RunState(id)
			_, err := os.Stat(root)
			if exists != (mode != "delete") || exists != (err == nil) {
				t.Fatalf("run=%v stat=%v %s", exists, err, reply)
			}
			if _, ok := h.repo.AssistantSession(owner.ID, chat); ok {
				t.Fatal("chat retained")
			}
		})
	}
}

func TestConversationCleanupLinks(t *testing.T) {
	dir := t.TempDir()
	outside := filepath.Join(t.TempDir(), "retained")
	if err := os.WriteFile(outside, bytes.Repeat([]byte("x"), 8192), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(dir, "link")); err != nil {
		t.Skip(err)
	}
	if err := os.Link(outside, filepath.Join(dir, "linked")); err != nil {
		t.Skip(err)
	}
	if goruntime.GOOS == "linux" {
		if size, err := cleanupDirectoryBytes(t.Context(), dir); err != nil || size != 0 {
			t.Fatal(size, err)
		}
	}
}
