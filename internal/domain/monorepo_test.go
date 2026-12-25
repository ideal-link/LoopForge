package domain

import (
	"strings"
	"testing"
)

func TestMonorepoFullStack(t *testing.T) {
	m := &MonorepoPolicy{Root: "apps/web", Write: []string{"apps/web", "apps/api", "packages/shared"}, Files: []string{"package.json", "pnpm-lock.yaml"}, Watch: []string{"docs/spec"}}
	if err := m.Normalize("product"); err != nil {
		t.Fatal(err)
	}
	run := Run{Repositories: []RepositoryContext{{RepositoryID: "product", WorkspaceDir: "repo", Monorepo: m}}}
	for path, ok := range map[string]bool{"apps/web/pages/a": true, "apps/api/src/a": true, "packages/shared/a": true, "package.json": true, "pnpm-lock.yaml": true, "docs/spec/a": false, "pnpm-lock.yaml/sub": false, "apps/web2/page": false, "apps/hidden/page": false, "apps/web/../../other": false, ".git/config": false, ".env": false} {
		if m.Writable(path) != ok || (run.CheckWorkspaceEdit("repo/"+path) == nil) != ok {
			t.Errorf("wrong access %s", path)
		}
		if m.Watches(path) != (ok || path == "docs/spec/a") {
			t.Errorf("wrong deploy trigger %s", path)
		}
	}
	prev := *m
	prev.Files = nil
	if m.Same(&prev) {
		t.Fatal("unchanged after file permission change")
	}
	for _, x := range []string{"apps/web", "apps/api", "packages/shared", "pnpm-lock.yaml"} {
		if !strings.Contains(run.ScopePrompt(), x) {
			t.Fatal(x)
		}
	}
	run.Repositories[0].ReadOnly = true
	if strings.Contains(run.ScopePrompt(), "pnpm-lock.yaml") || run.CheckWorkspaceEdit("repo/package.json") == nil {
		t.Fatal("read-only files")
	}
	for _, name := range []string{"../package.json", "package.json/child", "*", ".env", ".npmrc", ".github/workflows/task.yml", ".git/config", "apps/admin"} {
		p := MonorepoPolicy{Root: "apps/web", Files: []string{name}}
		if p.Normalize("p") == nil {
			t.Errorf("bad file accepted %s", name)
		}
	}
}
