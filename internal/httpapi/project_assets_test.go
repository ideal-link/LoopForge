package httpapi

import (
	"agentflow/internal/domain"
	"agentflow/internal/repo"
	"context"
	"encoding/json"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestProjectAssetsLifecycle(t *testing.T) {
	t.Setenv("AGENTFLOW_ASSISTANT_SESSION_DIR", t.TempDir())
	a := cvBNewHTTPFixture(t)
	b := a
	b.user = domain.User{ID: 799, LoginName: "asset-member"}
	if err := a.s.PutUser(b.user); err != nil {
		t.Fatal(err)
	}
	p := domain.Project{ID: "show", Name: "Show", OwnerID: a.user.ID, Members: []domain.ProjectMember{{UserID: b.user.ID, Role: "member"}}}
	if err := a.s.PutProject(p); err != nil {
		t.Fatal(err)
	}
	h := &projectAssetHandlers{&deps{repo: a.s}}
	ctx := context.Background()
	now := time.Now().UTC().Truncate(time.Millisecond)
	const body = "交付样稿"
	file := domain.AssistantAttachment{ID: assetKey("sample"), Name: "sample.md", Size: int64(len(body))}
	dir := workbenchAttachmentDir(b.user.ID)
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	metadata, _ := json.Marshal(workbenchAttachmentRecord{AssistantAttachment: file, ProjectID: p.ID})
	if err := os.WriteFile(filepath.Join(dir, file.ID+".json"), metadata, 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, file.ID+".bin"), []byte(body), 0600); err != nil {
		t.Fatal(err)
	}
	session := domain.AssistantSession{ID: "chat-sample", UserID: b.user.ID, ProjectID: p.ID, Messages: []domain.AssistantMessage{{Role: "assistant", CreatedAt: now, Attachments: []domain.AssistantAttachment{file}}}}
	if err := a.s.PutAssistantSession(b.user.ID, session); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if err := h.collect(ctx, now.Add(-time.Hour)); err != nil {
			t.Fatal(err)
		}
	}
	rows, err := a.s.ProjectAssets(p.ID, b.user.ID)
	if err != nil || len(rows) != 1 {
		t.Fatal("missing or repeated", rows, err)
	}
	id := rows[0].ID
	url := "/api/project-assets/show?id=" + id
	check := func(f cvBHTTPFixture, method, path string, code int) string {
		rec := cvBRequest(t, f, method, path, nil, true)
		if rec.Code != code {
			t.Fatalf("%s %d: %s", path, rec.Code, rec.Body.String())
		}
		return rec.Body.String()
	}
	check(a, "GET", url, 404)
	check(b, "GET", "/api/project-assets/unknown?id="+id, 403)
	check(b, "POST", url+"&op=published", 403)
	check(b, "POST", url+"&op=review", 200)
	gw := &agentToolGateway{deps: h.deps}
	s := &AgentToolSession{Mode: AgentToolAssistant, ProjectID: p.ID, UserID: b.user.ID, User: b.user}
	read := func() string {
		v, err := gw.readProjectAsset(ctx, s, map[string]any{"id": id})
		if err != nil {
			t.Fatal(err)
		}
		return v
	}
	if read() != "[]" {
		t.Fatal("unapproved data")
	}
	check(a, "POST", url+"&op=published", 200)
	if err := a.s.DeleteAssistantSession(b.user.ID, session.ID); err != nil {
		t.Fatal(err)
	}
	removeWorkbenchAttachment(b.user.ID, file.ID)
	if check(a, "GET", url, 200) != body || !strings.Contains(read(), body) {
		t.Fatal("missing saved file")
	}
	req := httptest.NewRequest("POST", url+"&op=upload&name=sample.md", strings.NewReader("v2"))
	req.Header.Set("X-Asset-Upload", "1")
	rec := httptest.NewRecorder()
	b.h.ServeHTTP(rec, authedRequest(t, req, b.user))
	var v2 repo.ProjectAsset
	if rec.Code != 200 || json.Unmarshal(rec.Body.Bytes(), &v2) != nil || v2.Revision != 2 {
		t.Fatal(rec.Code, rec.Body.String())
	}
	pending, err := a.s.AssetsForMaintenance(now.Add(31*24*time.Hour), assetColdSize)
	if err != nil || len(pending) != 1 || pending[0].ID != v2.ID {
		t.Fatal(pending, err)
	}
	if err = h.maintain(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err = os.Stat(assetPath(v2.ID)); !os.IsNotExist(err) {
		t.Fatal("expired draft retained")
	}
	check(a, "GET", url, 200)
	p, _ = a.s.Project("show")
	p.Members = []domain.ProjectMember{}
	if err = a.s.PutProject(p); err != nil {
		t.Fatal(err)
	}
	if _, err = gw.readProjectAsset(ctx, s, nil); err == nil {
		t.Fatal("revoked user")
	}
	check(b, "GET", url, 403)
}
func TestProjectLibraryContribution(t *testing.T) {
	a := cvBNewHTTPFixture(t)
	b := a
	b.user = domain.User{ID: 911, LoginName: "author"}
	if err := a.s.PutUser(b.user); err != nil {
		t.Fatal(err)
	}
	if err := a.s.PutProject(domain.Project{ID: "test", Name: "test", OwnerID: a.user.ID, Members: []domain.ProjectMember{{UserID: b.user.ID, Role: "member"}}}); err != nil {
		t.Fatal(err)
	}
	path := "/api/library/p:test"
	d := repo.LibraryEntry{Title: "上线手册", Body: "先看监控", Category: "article"}
	if rec := cvBRequest(t, b, "POST", path, d, true); rec.Code != 200 {
		t.Fatal(rec.Code, rec.Body.String())
	}
	d.Verified = true
	if rec := cvBRequest(t, b, "POST", path, d, true); rec.Code != 403 {
		t.Fatal(rec.Code)
	}
	if rec := cvBRequest(t, a, "GET", path+"?related=1&q=deploy", nil, true); !strings.Contains(rec.Body.String(), d.Title) {
		t.Fatal(rec.Body.String())
	}
	if x := a.s.ProjectLibraryContext("test", a.user.ID, "上线"); x != "" {
		t.Fatal("draft retrieved", x)
	}
}
