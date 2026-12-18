//go:build linux

package httpapi

import (
	"agentflow/internal/domain"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
)

func TestLoopOutputFiles(t *testing.T) {
	t.Setenv("AGENTFLOW_AUTH_REQUIRED", "true")
	a := cvBNewHTTPFixture(t)
	b := a
	b.user = domain.User{ID: 95, LoginName: "unrelated"}
	if err := a.s.PutUser(b.user); err != nil {
		t.Fatal(err)
	}
	if err := a.s.PutProject(domain.Project{ID: "private", Name: "private", OwnerID: a.user.ID}); err != nil {
		t.Fatal(err)
	}
	id := "run-fixture"
	if err := a.s.PutRun(domain.Run{ID: id, Status: "waiting", ExecutionContext: domain.TelemetryContext{ProjectID: "private", ResponsibleUserID: a.user.ID}}); err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	t.Setenv("LOOPFORGE_RUN_OUTPUT_DIR", dir)
	t.Setenv("LOOPFORGE_LEGACY_OUTPUT_RUN", id)
	t.Setenv("LOOPFORGE_LEGACY_OUTPUT_PREFIXES", "render")
	root := filepath.Join(dir, id, "render")
	if err := os.MkdirAll(root, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "review.mp4"), []byte("0123456789"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("/etc/passwd", filepath.Join(root, "link")); err != nil {
		t.Fatal(err)
	}
	path := "/api/runs/" + id + "/outputs/render/review.mp4"
	check := func(f cvBHTTPFixture, method, target string, code int, auth bool) *httptest.ResponseRecorder {
		r := httptest.NewRequest(method, target, nil)
		if auth {
			r = authedRequest(t, r, f.user)
		}
		if code == 206 {
			r.Header.Set("Range", "bytes=4-7")
		}
		r.Header.Set("Accept-Encoding", "gzip")
		w := httptest.NewRecorder()
		f.h.ServeHTTP(w, r)
		if w.Code != code {
			t.Fatalf("%s %s wanted %d got %d", method, target, code, w.Code)
		}
		return w
	}
	if check(a, "GET", "/render/review.mp4", 307, true).Header().Get("Location") != path {
		t.Fatal("redirect")
	}
	check(a, "GET", path, 401, false)
	check(b, "GET", path, 403, true)
	check(b, "HEAD", path, 403, true)
	check(a, "HEAD", path, 200, true)
	check(a, "GET", "/api/runs/"+id+"/outputs/render/link", 404, true)
	check(a, "GET", "/api/runs/"+id+"/outputs/render/.env", 404, true)
	check(a, "GET", "/api/runs/"+id+"/outputs/render/", 200, true)
	w := check(a, "GET", path, 206, true)
	if w.Body.String() != "4567" || w.Header().Get("Content-Range") != "bytes 4-7/10" || w.Header().Get("Content-Encoding") != "" {
		t.Fatal(w.Header())
	}
}
