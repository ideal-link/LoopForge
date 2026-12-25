package engine

import (
	"agentflow/internal/domain"
	"agentflow/internal/repo"
	"agentflow/internal/runtime"
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestMonorepoScope(t *testing.T) {
	e, s := newRecoveryEngine(t)
	for _, id := range []string{"admin", "web"} {
		p := domain.Project{ID: id, Name: id, OwnerID: 1}
		if err := s.PutProject(p); err != nil {
			t.Fatal(err)
		}
		r := domain.Repository{ID: "repo-" + id, Name: "product", DefaultBranch: "main", CloneURL: "https://github.com/example/mono.git", ProjectID: id, Monorepo: &domain.MonorepoPolicy{Root: "apps/" + id, Watch: []string{"packages/ui"}, Prefix: id}}
		if err := r.Monorepo.Normalize(id); err != nil {
			t.Fatal(err)
		}
		if err := s.PutRepository(r); err != nil {
			t.Fatal(err)
		}
		ec := domain.TelemetryContext{ProjectID: id, ResponsibleUserID: 1, ExecutionMode: domain.ExecutionModeCloud}
		repos, err := e.scopeRepositories(ec, nil)
		if err != nil || len(repos) != 1 || !strings.HasPrefix(repos[0].WorkBranch, id+"/") {
			t.Fatalf("%+v: %v", repos, err)
		}
		run := domain.Run{ExecutionContext: ec, Repositories: repos}
		if err := s.CheckRunScope(run); err != nil {
			t.Fatal(err)
		}
		if len(e.resolveRunCredentials(run).GitHTTPCredentials) > 0 {
			t.Fatal("credentials leaked")
		}
		dir := repos[0].WorkspaceDir + "/"
		if run.CheckWorkspaceEdit(dir+"apps/"+id+"/file.js") != nil {
			t.Fatal("allowed denied")
		}
		for _, name := range []string{"package.json", "packages/ui/lib.js", "apps/" + id + "2/x", "apps/" + id + "/../sibling/x", "apps/" + id + "/.git/config"} {
			if run.CheckWorkspaceEdit(dir+name) == nil {
				t.Fatal(name)
			}
		}
		r.Monorepo.Write = append(r.Monorepo.Write, "packages/ui")
		if err := s.PutRepository(r); err != nil {
			t.Fatal(err)
		}
		if !errors.Is(s.CheckRunScope(run), repo.ErrScopeChanged) {
			t.Fatal("stale workspace allowed")
		}
		ec.ExecutionRunnerID = "remote"
		if _, err := e.scopeRepositories(ec, nil); err == nil {
			t.Fatal("remote runner allowed")
		}
	}
}

func TestMonorepoConversation(t *testing.T) {
	e, s := newRecoveryEngine(t)
	remote := t.TempDir()
	gitInit(t, remote)
	gitCommitFile(t, remote, "apps/admin/index.js", "admin")
	gitCommitFile(t, remote, "apps/shop/index.js", "shop")
	gitCommitFile(t, remote, "apps/api/index.js", "api")
	gitCommitFile(t, remote, "packages/shared/index.js", "shared")
	gitCommitFile(t, remote, "package.json", "{}")
	p := domain.Project{ID: "mono", Name: "Mono", OwnerID: 1}
	if err := s.PutProject(p); err != nil {
		t.Fatal(err)
	}
	r := domain.Repository{ID: "mono-r", ProjectID: p.ID, Name: "product", CloneURL: remote, DefaultBranch: "master", Monorepo: &domain.MonorepoPolicy{Root: "apps/admin", Modules: []domain.CodeModule{
		{Name: "admin", Paths: []string{"apps/admin", "apps/api", "package.json"}, Access: "write", Depends: []string{"shared"}, Checks: []string{"admin-test"}},
		{Name: "shop", Paths: []string{"apps/shop"}, Access: "read", Protected: true, Depends: []string{"shared"}, Checks: []string{"shop-test"}},
		{Name: "shared", Paths: []string{"packages/shared"}, Access: "contribute", Owners: []string{"owner"}},
	}}}
	if err := r.Monorepo.Normalize(p.ID); err != nil {
		t.Fatal(err)
	}
	if err := s.PutRepository(r); err != nil {
		t.Fatal(err)
	}
	sandbox := domain.SandboxProfile{ID: "mono-sandbox", Name: "Mono", ProjectID: p.ID, Driver: domain.SandboxDriverDocker, Dockerfile: &domain.SandboxDockerfile{Content: "FROM golang:1.26.12-bookworm\n"}}
	if err := s.PutSandbox(sandbox); err != nil {
		t.Fatal(err)
	}
	actor := domain.TelemetryContext{ProjectID: p.ID, ResponsibleUserID: 1, ExecutionPinned: true, ExecutionMode: domain.ExecutionModeCloud}
	run, err := e.StartConversationWorkspace("test", actor, sandbox.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(run.ScopedRepositories()) != 1 {
		t.Fatal("scope lost")
	}
	ctx := context.Background()
	if err = e.MaterializeConversationWorkspace(ctx, run.ID); err != nil {
		t.Fatal(err)
	}
	root := e.RunWorkspace(run.ID)
	dir := run.Repository.WorkspaceDir
	if _, err = os.Stat(filepath.Join(root, dir, "apps/admin/index.js")); err != nil {
		t.Fatal(err)
	}
	if os.Getenv("LF_TEST_MONO_DOCKER") == "1" {
		t.Setenv("AGENTFLOW_DOCKER_NETWORK", "none")
		defer e.sandboxes.DiscardRunContainer(ctx, run.ID)
		env, err := e.acquireConversationEnvironment(ctx, run)
		if err != nil {
			t.Fatal(err)
		}
		home := t.TempDir()
		if err = runtime.ConfigureConversationSandbox(ctx, env.Unwrap(), home); err != nil {
			t.Fatal(err)
		}
		script := "set -eu; for ws in /workspace " + home + "/ws; do cd $ws/" + dir + "; echo ok >apps/admin/index.js; echo api2 >apps/api/index.js; echo shared2 >packages/shared/index.js; echo changed >package.json; if touch apps/shop/file 2>/dev/null || touch .git/config 2>/dev/null || touch root.js 2>/dev/null; then exit 1; fi; done"
		if out, err := env.Exec(ctx, runtime.CommandSpec{Argv: []string{"sh", "-ec", script}}, nil); err != nil {
			t.Fatalf("docker exec: %s %v", out, err)
		}
	}
	if err = os.WriteFile(filepath.Join(root, dir, "apps/admin/index.js"), []byte("changed"), 0644); err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(filepath.Join(root, dir, "packages/shared/index.js"), []byte("changed"), 0644); err != nil {
		t.Fatal(err)
	}
	heads, err := e.PushConversationWorkspace(ctx, run.ID, 1, "demo", "demo@example.com", "update", "")
	if err != nil || len(heads) != 1 {
		t.Fatalf("push %v %v", heads, err)
	}
	book, err := s.ReleaseBook(p.ID, r.ID)
	if err != nil || len(book.Changes) != 1 || len(book.Changes[0].Checks) != 2 || len(book.Changes[0].Reviews) != 1 || book.Changes[0].SHA != heads[0].Head || book.Changes[0].Policy != r.ModuleRevision() {
		t.Fatalf("ledger %+v %v", book.Changes, err)
	}
	another, err := e.StartConversationWorkspace("other", actor, sandbox.ID)
	if err != nil || another.Repository.WorkBranch == run.Repository.WorkBranch || e.RunWorkspace(another.ID) == root {
		t.Fatal("task workspace reused", err)
	}
}
