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
