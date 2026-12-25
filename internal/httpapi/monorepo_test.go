package httpapi

import (
	"agentflow/internal/domain"
	"context"
	"encoding/json"
	"net/http"
	"strings"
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

func TestMonorepoDirectoryChoices(t *testing.T) {
	var tree monoTree
	if err := json.Unmarshal([]byte(`{"tree":[{"type":"tree","path":"apps/web"},{"type":"tree","path":"apps/api"},{"type":"tree","path":"node_modules"},{"type":"tree","path":".github/workflows"},{"type":"blob","mode":"120000","path":"pnpm-lock.yaml"},{"type":"blob","mode":"100644","path":"package.json"},{"type":"blob","mode":"100644","path":".env"}]}`), &tree); err != nil {
		t.Fatal(err)
	}
	dirs, files := tree.choices()
	if len(dirs) != 2 || dirs[0] != "apps/api" || dirs[1] != "apps/web" || len(files) != 1 || files[0] != "package.json" {
		t.Fatal(dirs, files)
	}
}

func TestMonorepoPathPickerAccess(t *testing.T) {
	f := cvBNewHTTPFixture(t)
	if err := f.s.PutProject(domain.Project{ID: "fullstack", Name: "Test", OwnerID: f.user.ID, Members: []domain.ProjectMember{{UserID: 981, Role: "member"}}}); err != nil {
		t.Fatal(err)
	}
	other := f
	other.user = domain.User{ID: 981, LoginName: "member-only"}
	if err := f.s.PutUser(other.user); err != nil {
		t.Fatal(err)
	}
	before := releaseHTTP
	defer func() { releaseHTTP = before }()
	calls := 0
	releaseHTTP = &http.Client{Transport: releaseTransport(func(req *http.Request) (*http.Response, error) {
		calls++
		if req.Method != "GET" || req.URL.Host != "api.github.com" || req.URL.Path != "/repos/acme/demo/git/trees/main" || req.URL.Query().Get("recursive") != "1" {
			t.Fatal(req.URL)
		}
		return releaseReply(200, `{"tree":[{"type":"tree","path":"apps/api"},{"type":"tree","path":"apps/web"},{"type":"blob","path":"package.json","mode":"100644"},{"type":"blob","path":"other.js","mode":"100644"}]}`), nil
	})}
	path := "/api/projects/fullstack/monorepo-paths?branch=main&repo="
	target := path + "https://github.com/acme/demo.git"
	if got := cvBRequest(t, other, "GET", target, nil, true); got.Code != 403 {
		t.Fatal("non-manager", got.Code)
	}
	if got := cvBRequest(t, f, "GET", path+"https://example.org/test.git", nil, true); got.Code != 400 {
		t.Fatal("incorrect host", got.Code)
	}
	if got := cvBRequest(t, f, "GET", target, nil, true); got.Code != 200 || !strings.Contains(got.Body.String(), "apps/api") || !strings.Contains(got.Body.String(), "package.json") || strings.Contains(got.Body.String(), "other.js") {
		t.Fatal(got.Code, got.Body.String())
	}
	if calls != 1 {
		t.Fatal(calls)
	}
}
