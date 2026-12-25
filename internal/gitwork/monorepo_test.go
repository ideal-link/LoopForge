package gitwork

import (
	"agentflow/internal/domain"
	"context"
	"os"
	"path/filepath"
	"testing"
)

func TestMonorepoDelivery(t *testing.T) {
	ctx := context.Background()
	for _, mode := range []string{"allowed", "full-stack", "file-delete", "sibling", "delete", "move", "symlink", "root", "outside-commit"} {
		t.Run(mode, func(t *testing.T) {
			w := t.TempDir()
			remote := t.TempDir()
			git := func(args ...string) {
				t.Helper()
				if _, err := C(ctx, w, args...); err != nil {
					t.Fatal(err)
				}
			}
			write := func(name, data string) {
				t.Helper()
				if err := os.WriteFile(filepath.Join(w, name), []byte(data), 0644); err != nil {
					t.Fatal(err)
				}
			}
			git("init", "--bare", remote)
			git("init", "-b", "agentflow-base")
			git("config", "user.name", "test")
			git("config", "user.email", "test@example.org")
			git("remote", "add", "origin", remote)
			for _, dir := range []string{"apps/admin", "apps/admin2", "packages/ui", "apps/api"} {
				if err := os.MkdirAll(filepath.Join(w, dir), 0755); err != nil {
					t.Fatal(err)
				}
				write(dir+"/index.js", "base")
			}
			write("package.json", "{}")
			git("add", ".")
			git("commit", "-m", "base")
			git("checkout", "-b", "admin/feature")
			rc := domain.RepositoryContext{CloneURL: remote, WorkBranch: "admin/feature", DefaultBranch: "main", Monorepo: &domain.MonorepoPolicy{Root: "apps/admin", Write: []string{"apps/admin"}, Prefix: "admin/"}}
			write("apps/admin/a b.js", "ok")
			switch mode {
			case "full-stack", "file-delete":
				rc.Monorepo.Write = append(rc.Monorepo.Write, "apps/api", "packages/ui")
				rc.Monorepo.Files = []string{"package.json"}
				write("apps/api/index.js", "api")
				write("packages/ui/index.js", "shared")
				write("package.json", "changed")
				if mode == "file-delete" {
					git("rm", "-f", "package.json")
				}
			case "sibling":
				write("apps/admin2/index.js", "bad")
			case "delete":
				git("rm", "packages/ui/index.js")
			case "move":
				git("mv", "packages/ui/index.js", "apps/admin/moved.js")
			case "symlink":
				if err := os.Symlink("../../packages/ui", filepath.Join(w, "apps/admin/link")); err != nil {
					t.Fatal(err)
				}
			case "root":
				write("root.js", "bad")
			case "outside-commit":
				write("root.js", "bad")
				git("add", ".")
				git("commit", "-m", "outside")
			}
			head, err := PushScoped(ctx, w, rc, "change")
			if mode == "allowed" || mode == "full-stack" {
				if err != nil || len(head) != 40 {
					t.Fatalf("allowed: %v %s", err, head)
				}
			} else if err == nil {
				t.Fatal("unauthorized push")
			}
			if _, ok := RevParse(ctx, remote, "refs/heads/admin/feature"); ok != (mode == "allowed" || mode == "full-stack") {
				t.Fatal("remote branch state")
			}
		})
	}
}
