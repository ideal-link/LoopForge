package httpapi

import (
	"agentflow/internal/domain"
	"context"
	"testing"
)

func TestMonorepoBinding(t *testing.T) {
	f := cvBNewHTTPFixture(t)
	for _, id := range []string{"web", "admin"} {
		if err := f.s.PutProject(domain.Project{ID: id, OwnerID: f.user.ID, Name: id}); err != nil {
			t.Fatal(err)
		}
		r := domain.Repository{ID: "repo-" + id, Name: "product", Provider: "github", ProjectID: id, DefaultBranch: "main", CloneURL: "https://github.com/example/mono.git", Monorepo: &domain.MonorepoPolicy{Root: "apps/" + id, Watch: []string{"packages/ui", "package-lock.json"}}}
		response := cvBRequest(t, f, "POST", "/api/repositories", r, true)
		if response.Code != 200 {
			t.Fatalf("%d %s", response.Code, response.Body.String())
		}
		saved, ok := f.s.Repository(r.ID)
		if !ok || saved.Monorepo == nil || !saved.Monorepo.Writable("apps/"+id+"/index.js") {
			t.Fatal("binding missing")
		}
		for _, name := range []string{"../root", ".git", "apps/../../tmp", "/etc", "apps/*", ".github/workflows", "."} {
			r.Monorepo.Root = name
			if cvBRequest(t, f, "POST", "/api/repositories", r, true).Code == 200 {
				t.Fatal("bad directory:", name)
			}
		}
	}
}
func TestMonorepoReleaseFilter(t *testing.T) {
	r := domain.Repository{Monorepo: &domain.MonorepoPolicy{Write: []string{"apps/admin"}, Watch: []string{"packages/ui", "package-lock.json"}}}
	h := &releaseHandlers{}
	for name, expected := range map[string]bool{"apps/admin/lib/index.ts": true, "apps/admin2/file.js": false, "apps/site/index.ts": false, "packages/ui/button.js": true, "package-lock.json": true, "README.md": false} {
		evt := releaseWebhook{Commits: []pushFiles{{Added: []string{}, Modified: []string{}, Removed: []string{name}}}}
		if h.releaseTouches(context.Background(), 1, r, "push", evt) != expected {
			t.Error(name)
		}
	}
}
