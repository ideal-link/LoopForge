//go:build linux

package httpapi

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"agentflow/internal/domain"
	"agentflow/internal/engine"
	"agentflow/internal/locale"
	"agentflow/internal/repo"
	"agentflow/internal/runtime"
)

func TestProjectCheckoutIsolation(t *testing.T) {
	h, owner, peer, outsider, _ := sharedWorkbenchFixture(t)
	base := t.TempDir()
	if runtime.RepositoryCacheRoot() != "" {
		t.Skip("requires isolated cache root")
	}
	if err := runtime.SetRepositoryCacheRoot(base); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(runtime.RepositoryCacheRoot()); runtime.SetRepositoryCacheRoot("") })
	en := engine.New(h.repo, runtime.NewManager(base))
	h.engine = en
	gateway := agentToolGateway{deps: h.deps}
	run := domain.Run{ID: "project-test", Kind: domain.RunKindWorkspace, Status: "waiting", ExecutionContext: domain.TelemetryContext{ProjectID: "workbench"}, Nodes: map[string]*domain.NodeRun{}}
	if err := h.repo.PutRun(run); err != nil {
		t.Fatal(err)
	}
	root, why := en.LocalRunWorkspace(run)
	if why != "" {
		t.Fatal(why)
	}
	if err := os.MkdirAll(root, 0700); err != nil {
		t.Fatal(err)
	}
	const remote = "https://github.com/example/project.git"
	r := domain.Repository{ID: "registered", ProjectID: "workbench", Name: "web", DefaultBranch: "main", CloneURL: remote}
	if err := h.repo.PutRepository(r); err != nil {
		t.Fatal(err)
	}
	s := &AgentToolSession{Mode: AgentToolAssistant, RuntimeMode: domain.AssistantModeWorkspace, ProjectID: "workbench", User: peer, UserID: peer.ID, ChatOwnerID: owner.ID, ChatSessionID: "test", workspaceRunID: run.ID, workspaceTurn: &assistantWorkspaceTurn{token: "test-lease", runID: run.ID}, ExpiresAt: time.Now().Add(time.Minute)}
	ctx := context.Background()
	tool, ok := lookupAgentTool(gateway.buildCatalog(ctx, s), projectCheckoutTool)
	if !ok {
		t.Fatal("checkout missing from workspace catalog")
	}
	args := map[string]any{"repositoryId": r.ID}
	s.User, s.UserID = outsider, outsider.ID
	if _, err := gateway.dispatch(ctx, s, tool, args); !errors.Is(err, errAgentToolForbidden) {
		t.Fatal("non-member admitted")
	}
	s.User, s.UserID = peer, peer.ID
	s.ExecMode.ReadOnly = true
	if _, err := gateway.dispatch(ctx, s, tool, args); !errors.Is(err, errAgentToolForbidden) {
		t.Fatal("read-only turn admitted")
	}
	s.ExecMode.ReadOnly = false
	for _, addr := range []string{"https://internal.test/example/repo", "https://user@github.com/a/b", "https://github.com.evil.example/a", "http://github.com/a/b", "https://github.com/a/b?token=value"} {
		if _, _, _, _, err := checkoutSource(domain.Repository{CloneURL: addr, DefaultBranch: "main"}, args); err == nil {
			t.Fatalf("accepted unsafe address %q", addr)
		}
	}
	for _, bad := range []string{"..", "/bad", ".git", "a/b", "../repo"} {
		if _, _, _, _, err := checkoutSource(r, map[string]any{"directory": bad}); err == nil {
			t.Fatal(bad)
		}
	}
	// The real Git client operates on a disposable local origin in this test.
	git, err := exec.LookPath("git")
	if err != nil {
		t.Fatal(err)
	}
	origin := gitRepo(t)
	t.Setenv("TEST_ORIGIN", origin)
	t.Setenv("TEST_GIT", git)
	bin := t.TempDir()
	if err := os.WriteFile(filepath.Join(bin, "git"), []byte(`#!/bin/sh
for arg do
 shift
 case "$arg" in
 https://github.com/example/project.git) case " $* " in *" refs/"*|*" +refs/"*) arg="file://$TEST_ORIGIN";; esac ;;
 esac
 set -- "$@" "$arg"
done
exec "$TEST_GIT" "$@"
`), 0755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+":"+os.Getenv("PATH"))
	if _, err := gateway.dispatch(ctx, s, tool, args); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(root, "project", "README.md")); err != nil {
		t.Fatal(err)
	}
	if _, err := gateway.dispatch(ctx, s, tool, args); err == nil {
		t.Fatal("overwrote checkout")
	}
	if err := publishProjectCheckout(t.TempDir(), filepath.Join(root, "project")); err == nil {
		t.Fatal("concurrent creation not protected")
	}
}

func TestProjectProgressAndStandingMemory(t *testing.T) {
	h, _, peer, other, _ := sharedWorkbenchFixture(t)
	for i := 0; i < 8; i++ {
		if err := h.repo.PutIssue(domain.Issue{ID: fmt.Sprintf("issue-%d", i), ProjectID: "workbench", Title: fmt.Sprintf("需求%d", i), Status: "todo", Description: "not shared"}); err != nil {
			t.Fatal(err)
		}
	}
	if h.projectProgress("workbench", other.ID, locale.Chinese) != "" {
		t.Fatal("non-member read project progress")
	}
	progress := h.projectProgress("workbench", peer.ID, locale.Chinese)
	if strings.Count(progress, `"title"`) != 6 || strings.Contains(progress, "not shared") {
		t.Fatal(progress)
	}
	for i := 0; i < 7; i++ {
		item := repo.LibraryEntry{Scope: "p:workbench", DocID: fmt.Sprintf("test-%d", i), Version: 1, Category: "article", Title: "发布规范", Body: "发布规范流程", Verified: true, CreatedAt: time.Now()}
		if i == 0 {
			item.Category = "project"
			item.Title = "长期约定"
			item.Body = "长期记忆"
		}
		if err := h.repo.AppendLibraryEntry(&item); err != nil {
			t.Fatal(err)
		}
	}
	if text := h.repo.ProjectLibraryContext("workbench", peer.ID, "发布规范"); !strings.Contains(text, "长期记忆") || strings.Count(text, `"Excerpt"`) != 5 {
		t.Fatal(text)
	}
}
