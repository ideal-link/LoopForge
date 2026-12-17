package httpapi

import (
	"agentflow/internal/domain"
	"agentflow/internal/repo"
	"encoding/json"
	"strings"
	"testing"
)

func TestProjectLibrary(t *testing.T) {
	a := cvBNewHTTPFixture(t)
	b := a
	b.user = domain.User{ID: 91, LoginName: "library-reader"}
	if err := a.s.PutUser(b.user); err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{"shared", "private"} {
		p := domain.Project{ID: id, Name: id, OwnerID: a.user.ID}
		if id == "shared" {
			p.Members = []domain.ProjectMember{{UserID: b.user.ID, Role: "viewer"}}
		}
		if err := a.s.PutProject(p); err != nil {
			t.Fatal(err)
		}
	}
	path := "/api/library/p:shared"
	post := func(f cvBHTTPFixture, url string, d repo.LibraryEntry, status int) repo.LibraryEntry {
		rec := cvBRequest(t, f, "POST", url, d, true)
		if rec.Code != status {
			t.Fatal(url, rec.Code, rec.Body.String())
		}
		var row repo.LibraryEntry
		if status == 200 {
			if err := json.Unmarshal(rec.Body.Bytes(), &row); err != nil {
				t.Fatal(err)
			}
		}
		return row
	}
	d := repo.LibraryEntry{Title: "开票", Body: "开票材料内容", Category: "article"}
	post(b, path, d, 403)
	post(b, "/api/library/system", d, 403)
	d = post(a, path, d, 200)
	if a.s.ProjectLibraryContext("shared", 91, "如何开票") != "" {
		t.Fatal("draft")
	}
	d.Verified = true
	prev := d
	d = post(a, path, d, 200)
	post(a, path, prev, 409)
	if !strings.Contains(a.s.ProjectLibraryContext("shared", 91, "如何开票"), d.Body) {
		t.Fatal("missing article")
	}
	if rec := cvBRequest(t, b, "GET", path+"?q=开票", nil, true); rec.Code != 200 || !strings.Contains(rec.Body.String(), d.DocID) || strings.Contains(rec.Body.String(), d.Body) {
		t.Fatal(rec.Body.String())
	}
	if rec := cvBRequest(t, b, "GET", "/api/library/p:private?id="+d.DocID, nil, true); rec.Code != 403 {
		t.Fatal("private", rec.Code)
	}
	d = post(a, path+"?archive=1", d, 200)
	if a.s.ProjectLibraryContext("shared", 91, "如何开票") != "" {
		t.Fatal("archive")
	}
	d = post(a, path+"?restore=2", d, 200)
	if d.Version != 4 || !d.Verified || d.Archived {
		t.Fatal("restore")
	}
	post(a, "/api/library/p:private", repo.LibraryEntry{Title: "保密", Category: "feedback", Body: "绝密", Verified: true}, 200)
	if a.s.ProjectLibraryContext("private", 91, "保密") != "" || strings.Contains(a.s.ProjectLibraryContext("shared", a.user.ID, "保密"), "绝密") {
		t.Fatal("isolation")
	}
}

func TestProjectLibrarySystemAndMemory(t *testing.T) {
	a := cvBNewHTTPFixture(t)
	t.Setenv("AGENTFLOW_PLATFORM_ADMINS", a.user.LoginName)
	if err := a.s.PutProject(domain.Project{ID: "demo", Name: "demo", OwnerID: a.user.ID}); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		scope, category, body string
		status                int
	}{
		{"system", "article", "发布规范文档", 200}, {"system", "feedback", "不应保存", 400},
		{"p:demo", "feedback", "反馈记忆", 200}, {"p:demo", "project", strings.Repeat("a", 4097), 400},
	} {
		rec := cvBRequest(t, a, "POST", "/api/library/"+tc.scope, repo.LibraryEntry{Category: tc.category, Title: "发布规范", Body: tc.body, Verified: true}, true)
		if rec.Code != tc.status {
			t.Fatal(rec.Code, rec.Body.String())
		}
	}
	result := a.s.ProjectLibraryContext("demo", a.user.ID, "发布规范")
	if !strings.Contains(result, "发布规范文档") || !strings.Contains(result, "反馈记忆") || a.s.ProjectLibraryContext("", a.user.ID, "发布规范") != "" {
		t.Fatal(result)
	}
	if !strings.Contains(a.s.ProjectLibraryContext("demo", a.user.ID, "无关问题"), "反馈记忆") {
		t.Fatal("missing persistent feedback")
	}
}
