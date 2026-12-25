package httpapi

import (
	"agentflow/internal/domain"
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"
)

func TestModuleGateDecisions(t *testing.T) {
	x := domain.ModuleChange{SHA: "new", ModuleImpact: domain.ModuleImpact{Reviews: []domain.ModuleReview{{Module: "ui", Owners: []string{"alice", "bob"}}, {Module: "api", Owners: []string{"carol"}}}, Checks: []string{"test"}}}
	review := func(login, sha, state string) moduleReview {
		rv := moduleReview{State: state, Commit: sha}
		rv.User.Login = login
		return rv
	}
	a := review("alice", "new", "APPROVED")
	c := review("CAROL", "new", "APPROVED")
	ci := moduleCheck{Name: "test", SHA: "new", Status: "completed", Conclusion: "success"}
	ci.App.Slug = "github-actions"
	run := func(want string, checks []moduleCheck, rs ...moduleReview) {
		t.Helper()
		if got, why := assessModules(x, "bob", rs, checks); got != want {
			t.Fatalf("%s expected %s: %s", got, want, why)
		}
	}
	ok := []moduleCheck{ci}
	run("success", ok, a, c)
	run("pending", ok, a)
	run("pending", ok, a, review("carol", "old", "APPROVED"))
	run("pending", ok, c, review("bob", "new", "APPROVED"))
	run("pending", ok, a, c, review("alice", "new", "DISMISSED"))
	run("failure", ok, a, c, review("alice", "new", "CHANGES_REQUESTED"))
	run("pending", nil, a, c)
	ci.Conclusion = "skipped"
	run("failure", []moduleCheck{ci}, a, c)
	ci.SHA = "old"
	run("pending", []moduleCheck{ci}, a, c)
	ci.SHA = "new"
	ci.App.Slug = "untrusted"
	run("pending", []moduleCheck{ci}, a, c)
}

func TestModulePullDelivery(t *testing.T) {
	f := cvBNewHTTPFixture(t)
	p := domain.Project{ID: "development", Name: "Demo", OwnerID: f.user.ID}
	if err := f.s.PutProject(p); err != nil {
		t.Fatal(err)
	}
	r := domain.Repository{ID: "rep", Name: "App", Provider: "github", CloneURL: "https://github.com/example/demo.git", ProjectID: p.ID, DefaultBranch: "main", Monorepo: &domain.MonorepoPolicy{Root: "ui", Modules: []domain.CodeModule{{Name: "ui", Access: "contribute", Paths: []string{"ui"}, Owners: []string{"reviewer"}, Checks: []string{"unit"}}}}}
	if err := r.Monorepo.Normalize(p.ID); err != nil {
		t.Fatal(err)
	}
	if err := f.s.PutRepository(r); err != nil {
		t.Fatal(err)
	}
	h := &releaseHandlers{deps: &deps{repo: f.s}}
	sha := strings.Repeat("b", 40)
	branch := r.Monorepo.Prefix + "work"
	plan, err := r.Monorepo.Impact([]string{"ui/index.js"})
	if err != nil {
		t.Fatal(err)
	}
	if err = f.s.EditReleaseBook(p.ID, r.ID, p.OwnerID, -1, func(_ domain.Project, _ domain.Repository, b *domain.ReleaseBook) error {
		b.RecordChange(domain.ModuleChange{Branch: branch, SHA: sha, Policy: r.ModuleRevision(), ModuleImpact: plan})
		b.Hook = "test"
		b.HookOwner = p.OwnerID
		b.HookSlug = "example/demo"
		b.ModuleGate = ""
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	prev := releaseHTTP
	defer func() { releaseHTTP = prev }()
	pr := `{"number":3,"user":{"login":"dev"},"state":"open","changed_files":1,"head":{"ref":"` + branch + `","sha":"` + sha + `","repo":{"full_name":"example/demo"}},"base":{"ref":"main","repo":{"full_name":"example/demo"}}}`
	file := `[{"filename":"ui/index.js"}]`
	status := ""
	invited := false
	releaseHTTP = &http.Client{Transport: releaseTransport(func(req *http.Request) (*http.Response, error) {
		path := strings.TrimPrefix(req.URL.Path, "/repos/example/demo")
		switch req.Method + " " + path {
		case "GET /pulls":
			return releaseReply(200, "[]"), nil
		case "POST /pulls", "GET /pulls/3":
			return releaseReply(200, pr), nil
		case "POST /pulls/3/requested_reviewers":
			var body struct{ Reviewers []string }
			if json.NewDecoder(req.Body).Decode(&body) == nil && len(body.Reviewers) == 1 && body.Reviewers[0] == "reviewer" {
				invited = true
			}
			return releaseReply(201, pr), nil
		case "GET /pulls/3/reviews":
			return releaseReply(200, `[{"user":{"login":"reviewer"},"state":"APPROVED","commit_id":"`+sha+`"}]`), nil
		case "GET /pulls/3/files":
			return releaseReply(200, file), nil
		case "GET /commits/" + sha + "/check-runs":
			return releaseReply(200, `{"total_count":1,"check_runs":[{"name":"unit","status":"completed","conclusion":"success","head_sha":"`+sha+`","app":{"slug":"github-actions"}}]}`), nil
		case "POST /statuses/" + sha:
			var result struct{ State, Context string }
			if json.NewDecoder(req.Body).Decode(&result) != nil || result.Context != moduleStatus {
				t.Fatal("bad status")
			}
			status = result.State
			return releaseReply(201, `{"state":"`+status+`"}`), nil
		}
		t.Fatal("unexpected request", req.Method, path)
		return nil, nil
	})}
	ctx := context.Background()
	url, err := h.modulePR(ctx, p.OwnerID, r, domain.RunnerWorkBranchHead{WorkBranch: branch, Head: sha, Impact: &plan}, "Test")
	if err != nil || !invited || url != "https://github.com/example/demo/pull/3" {
		t.Fatalf("PR %s %v", url, err)
	}
	if err = f.s.EditReleaseBook(p.ID, r.ID, p.OwnerID, -1, func(_ domain.Project, _ domain.Repository, b *domain.ReleaseBook) error {
		b.ModuleGate = r.ModuleRevision()
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if err = h.refreshModules(ctx, p, r, p.OwnerID, sha, "test"); err != nil || status != "success" {
		t.Fatal(err, status)
	}
	file = `[{"filename":"ui/index.js","previous_filename":"other/index.js"}]`
	if err = h.refreshModules(ctx, p, r, p.OwnerID, sha, "test"); err == nil || status != "failure" {
		t.Fatal("unexpected rename permitted")
	}
	status = ""
	if err = h.refreshModules(ctx, p, r, p.OwnerID, strings.Repeat("f", 40), "test"); err == nil || status != "" {
		t.Fatal("untracked commit")
	}
}
