package runtime

import (
	"agentflow/internal/domain"
	"os"
	"testing"
)

func TestMonorepoMounts(t *testing.T) {
	w := t.TempDir()
	for _, dir := range []string{"repo/.git", "repo/apps/admin", "repo/shared"} {
		if err := os.MkdirAll(w+"/"+dir, 0755); err != nil {
			t.Fatal(err)
		}
	}
	scoped := []domain.RepositoryContext{{WorkspaceDir: "repo", Monorepo: &domain.MonorepoPolicy{Root: "apps/admin", Write: []string{"apps/admin"}}}}
	a, err := scopeBinds(w, "/workspace", scoped)
	if err != nil || len(a) != 4 || a[1] != w+"/repo:/workspace/repo:ro" || a[3] != w+"/repo/apps/admin:/workspace/repo/apps/admin:rw" {
		t.Fatalf("%v %v", a, err)
	}
	if err := os.Symlink("../shared", w+"/repo/apps/link"); err != nil {
		t.Fatal(err)
	}
	scoped[0].Monorepo.Write = []string{"apps/link"}
	if _, err := scopeBinds(w, "/root/ws", scoped); err == nil {
		t.Fatal("symlink accepted")
	}
}

func TestMonorepoFileBinds(t *testing.T) {
	w := t.TempDir()
	for _, dir := range []string{"r/.git", "r/apps/web", "r/apps/api"} {
		if err := os.MkdirAll(w+"/"+dir, 0755); err != nil {
			t.Fatal(err)
		}
	}
	r := []domain.RepositoryContext{{WorkspaceDir: "r", Monorepo: &domain.MonorepoPolicy{Root: "apps/web", Write: []string{"apps/web", "apps/api"}, Files: []string{"package.json"}}}}
	path := w + "/r/package.json"
	reject := func() {
		t.Helper()
		if _, err := scopeBinds(w, "/workspace", r); err == nil {
			t.Fatal("unsafe bind")
		}
	}
	reject()
	if err := os.Symlink("apps/web", path); err != nil {
		t.Fatal(err)
	}
	reject()
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("{}"), 0644); err != nil {
		t.Fatal(err)
	}
	args, err := scopeBinds(w, "/workspace", r)
	if err != nil || len(args) != 8 || args[7] != path+":/workspace/r/package.json:rw" {
		t.Fatal(args, err)
	}
	if err := os.Link(path, w+"/r/alias"); err != nil {
		t.Fatal(err)
	}
	reject()
}
