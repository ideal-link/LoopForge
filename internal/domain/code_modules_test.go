package domain

import (
	"slices"
	"strings"
	"testing"
)

func TestModulePermissions(t *testing.T) {
	m := MonorepoPolicy{Root: "apps/web", Write: []string{"apps", "db"}, Files: []string{"package.json"}, Modules: []CodeModule{
		{Name: "web", Paths: []string{"apps/web", "apps/api"}, Access: "write", Depends: []string{"ui"}, Checks: []string{"unit", "web"}},
		{Name: "ui", Paths: []string{"packages/ui"}, Access: "contribute", Owners: []string{"@Alice", "ALICE"}, Depends: []string{"tokens"}, Checks: []string{"unit"}},
		{Name: "shop", Paths: []string{"apps/shop"}, Access: "read", Depends: []string{"ui"}, Checks: []string{"shop"}},
		{Name: "tokens", Paths: []string{"tokens"}, Access: "maintain", Owners: []string{"bob"}, Protected: true},
		{Name: "database", Paths: []string{"db", ".github"}, Access: "read", Protected: true},
	}}
	if err := m.Normalize("demo"); err != nil {
		t.Fatal(err)
	}
	for file, want := range map[string]bool{"apps/web/file": true, "apps/api/a": true, "tokens/a": true, "packages/ui/file": true, "package.json": false, "db/file": false, "apps/shop/a": false, ".github/a": false, "apps/web/../shop/file": false} {
		if m.Writable(file) != want {
			t.Error(file)
		}
		if _, err := m.Impact([]string{file}); (err == nil) != want {
			t.Error(file, err)
		}
	}
	plan, err := m.Impact([]string{"tokens/theme", "packages/ui/index.js", "packages/ui/old.js"})
	if err != nil || !slices.Equal(plan.Changed, []string{"tokens", "ui"}) || !slices.Equal(plan.Affected, []string{"shop", "tokens", "ui", "web"}) || !slices.Equal(plan.Checks, []string{"shop", "unit", "web"}) || len(plan.Reviews) != 2 || !slices.Equal(plan.Reviews[1].Owners, []string{"alice"}) {
		t.Fatalf("%+v %v", plan, err)
	}
	run := Run{ID: "run-1", ExecutionContext: TelemetryContext{ProjectID: "demo", IssueID: "T-1"}, Repositories: []RepositoryContext{{Monorepo: &m}}}
	for _, term := range []string{"T-1", "run-1", "协作", "受保护", "依赖", "回归检查"} {
		if !strings.Contains(run.ScopePrompt(), term) {
			t.Error(term)
		}
	}
	prev := m
	prev.Modules = slices.Clone(m.Modules)
	prev.Modules[0].Checks = []string{"changed"}
	if m.Same(&prev) {
		t.Fatal("stale policy accepted")
	}
}

func TestModuleInvalid(t *testing.T) {
	for _, v := range []CodeModule{
		{Name: "bad", Paths: []string{"apps"}, Access: "write"},
		{Name: "bad", Paths: []string{"apps/web/private"}, Access: "read", Protected: true},
		{Name: "bad", Paths: []string{"ui"}, Access: "contribute"},
		{Name: "bad", Paths: []string{"ui"}, Access: "maintain", Owners: []string{"user;cmd"}},
		{Name: "bad", Paths: []string{"ui"}, Access: "write", Protected: true},
		{Name: "bad", Paths: []string{"ui"}, Access: "owner"},
		{Name: "bad", Paths: []string{"ui"}, Access: "read", Depends: []string{"missing"}},
		{Name: "bad", Paths: []string{".github"}, Access: "maintain", Owners: []string{"u"}, Protected: true},
		{Name: "bad", Paths: []string{"../db"}, Access: "write"},
		{Name: "bad", Paths: []string{"api"}, Access: "write", Checks: []string{"npm test; sh"}},
	} {
		m := MonorepoPolicy{Root: "apps/web", Modules: []CodeModule{{Name: "web", Paths: []string{"apps/web"}, Access: "write"}, v}}
		if m.Normalize("p") == nil {
			t.Fatalf("accepted %+v", v)
		}
	}
	m := MonorepoPolicy{Root: "apps/web", Modules: []CodeModule{{Name: "only", Paths: []string{"apps/web"}, Access: "read"}}}
	if m.Normalize("p") != nil || m.Writable("apps/web/x") || len(m.Write) != 0 {
		t.Fatal("read only escalated")
	}
}

func TestModuleSharedOwners(t *testing.T) {
	m := &MonorepoPolicy{Modules: []CodeModule{{Name: "ui", Paths: []string{"packages/ui"}, Access: "maintain", Owners: []string{"alice"}, Checks: []string{"unit"}}}}
	b := &MonorepoPolicy{Modules: []CodeModule{{Name: "shared", Paths: []string{"packages/ui"}, Access: "contribute", Owners: []string{"alice"}, Checks: []string{"web", "unit"}}}}
	if !m.CompatibleOwners(b) || !b.CompatibleOwners(m) {
		t.Fatal("same owner contribution denied")
	}
	for _, bad := range []CodeModule{
		{Access: "write", Paths: []string{"packages"}},
		{Access: "maintain", Paths: []string{"packages/ui"}},
		{Access: "contribute", Paths: []string{"packages/ui"}, Owners: []string{"bob"}, Checks: []string{"unit"}},
		{Access: "contribute", Paths: []string{"packages/ui"}, Owners: []string{"alice"}},
	} {
		rule := &MonorepoPolicy{Modules: []CodeModule{bad}}
		if m.CompatibleOwners(rule) || rule.CompatibleOwners(m) {
			t.Fatal("maintenance bypass", bad)
		}
	}
	m.Modules[0].Protected = true
	if m.CompatibleOwners(b) {
		t.Fatal("protected access")
	}
}
