package httpapi

import (
	"agentflow/internal/credcrypt"
	"agentflow/internal/domain"
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

type releaseTransport func(*http.Request) (*http.Response, error)

func (f releaseTransport) RoundTrip(req *http.Request) (*http.Response, error) { return f(req) }
func releaseReply(status int, text string) *http.Response {
	return &http.Response{StatusCode: status, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(text))}
}
func TestReleaseWorkflow(t *testing.T) {
	f := cvBNewHTTPFixture(t)
	keyring, err := credcrypt.Parse("k1:" + base64.StdEncoding.EncodeToString(bytes.Repeat([]byte{1}, 32)))
	if err != nil {
		t.Fatal(err)
	}
	f.s.SetCredentialKeyring(keyring)
	member := f
	member.user = domain.User{ID: 91, LoginName: "deployuser"}
	if err = f.s.PutUser(member.user); err != nil {
		t.Fatal(err)
	}
	p := domain.Project{ID: "releases", Name: "Demo", OwnerID: f.user.ID, Members: []domain.ProjectMember{{UserID: 91, Role: "member"}}}
	if err = f.s.PutProject(p); err != nil {
		t.Fatal(err)
	}
	r := domain.Repository{ID: "api", ProjectID: p.ID, Name: "Demo", CloneURL: "https://github.com/sample/demo.git"}
	if err = f.s.PutRepository(r); err != nil {
		t.Fatal(err)
	}
	path := "/api/projects/releases/releases?repository=api"
	call := func(who cvBHTTPFixture, in releaseInput, status int) string {
		t.Helper()
		rec := cvBRequest(t, who, "POST", path, in, true)
		if rec.Code != status {
			t.Fatalf("%s status %d: %s", in.Action, rec.Code, rec.Body.String())
		}
		return rec.Body.String()
	}
	sha := strings.Repeat("a", 40)
	req := releaseInput{Action: "create", Tag: "v1", SHA: sha}
	call(f, req, 200)
	call(f, req, 409)
	call(member, releaseInput{Revision: 1, Action: "deploy", Environment: "prod", Tag: "v1", Notes: "validate"}, 200)
	book := func() domain.ReleaseBook {
		b, err := f.s.ReleaseBook("releases", "api")
		if err != nil {
			t.Fatal(err)
		}
		return b
	}
	id := book().Operations[0].ID
	act := releaseInput{Revision: 2, Action: "approved", ID: id}
	call(member, act, 400)
	if rec := cvBRequest(t, f, "GET", "/api/release-inbox", nil, true); rec.Code != 200 || !strings.Contains(rec.Body.String(), id) {
		t.Fatalf("inbox: %d %s", rec.Code, rec.Body.String())
	}
	call(f, act, 200)
	call(member, releaseInput{Revision: 3, Action: "succeeded", ID: id, Notes: "OK"}, 200)
	if book().Environments["prod"].Current != "v1" {
		t.Fatal("missing production pointer")
	}
	var secrets struct{ Secret string }
	json.Unmarshal([]byte(call(f, releaseInput{Revision: 4, Action: "rotate"}, 200)), &secrets)
	if secrets.Secret == "" || strings.Contains(book().Hook, secrets.Secret) {
		t.Fatal("missing or plaintext secret")
	}
	oldHost, oldGit := siteClient, releaseHTTP
	defer func() { siteClient = oldHost; releaseHTTP = oldGit }()
	active := ""
	siteClient = &http.Client{Transport: releaseTransport(func(req *http.Request) (*http.Response, error) {
		if req.URL.Path == "/deploy" {
			body, _ := io.ReadAll(req.Body)
			if string(body) != "archive" {
				t.Fatal("bad archive")
			}
			active = req.URL.Query().Get("id")
			return releaseReply(204, ""), nil
		}
		return releaseReply(200, `{"host":"demo.localhost","active":"`+active+`"}`), nil
	})}
	releaseHTTP = &http.Client{CheckRedirect: oldGit.CheckRedirect, Transport: releaseTransport(func(req *http.Request) (*http.Response, error) {
		if req.URL.Host == "codeload.github.com" {
			if req.Header.Get("Authorization") != "" {
				t.Fatal("forwarded token")
			}
			return releaseReply(200, "archive"), nil
		}
		if strings.Contains(req.URL.Path, "tarball") {
			res := releaseReply(302, "")
			res.Header.Set("Location", "https://codeload.github.com/sample/demo/tar.gz/"+sha)
			return res, nil
		}
		return releaseReply(200, `{"sha":"`+sha+`"}`), nil
	})}
	cfg := releaseInput{Action: "configure", Revision: 5, Environment: "test", Settings: domain.ReleaseEnvironment{Hosted: true, Branch: "main", Auto: true}}
	call(member, cfg, 400)
	call(f, cfg, 200)
	rec := cvBRequest(t, f, "GET", path, nil, true)
	if rec.Code != 200 || strings.Contains(rec.Body.String(), secrets.Secret) || strings.Contains(rec.Body.String(), book().Hook) {
		t.Fatal("release response not safe")
	}
	send := func(body, secret string, expected int) {
		t.Helper()
		mac := hmac.New(sha256.New, []byte(secret))
		mac.Write([]byte(body))
		req := httptest.NewRequest("POST", "/api/hooks/releases/releases/api", strings.NewReader(body))
		req.Header.Set("X-Hub-Signature-256", "sha256="+hex.EncodeToString(mac.Sum(nil)))
		req.Header.Set("X-GitHub-Event", "push")
		rec := httptest.NewRecorder()
		f.h.ServeHTTP(rec, req)
		if rec.Code != expected {
			t.Fatalf("hook %d %s", rec.Code, rec.Body.String())
		}
	}
	event := `{"repository":{"full_name":"sample/demo"},"ref":"refs/heads/main","after":"` + sha + `"}`
	send(event, "bad", 403)
	send(strings.Replace(event, "main", "other", 1), secrets.Secret, 204)
	send(event, secrets.Secret, 202)
	send(event, secrets.Secret, 204)
	h := &releaseHandlers{deps: &deps{repo: f.s}}
	h.processRelease(context.Background(), p.ID, r.ID)
	h.processRelease(context.Background(), p.ID, r.ID)
	b := book()
	if active == "" || b.Environments["test"].ActiveID != active || b.Environments["test"].Current != "git-"+sha {
		t.Fatalf("not deployed: %+v", b.Operations)
	}
	send(event, secrets.Secret, 204)
}
func TestReleasePreview(t *testing.T) {
	b := domain.NewReleaseBook()
	b.Environments["dev"] = &domain.ReleaseEnvironment{Branch: "main", Preview: true, Hosted: true, Owner: 1, Auto: true, Slug: "org/demo"}
	ev := releaseWebhook{Number: 2, Action: "opened"}
	ev.PR.Base.Ref = "main"
	ev.PR.Head.SHA = strings.Repeat("1", 40)
	ev.PR.Head.Ref = "work"
	if recordHook(&b, "pull_request", ev, "org/demo", 1) == nil {
		t.Fatal("accepted fork")
	}
	ev.PR.Head.Repo.Full = "org/demo"
	if recordHook(&b, "pull_request", ev, "org/demo", 1) != nil || b.Environments["pr-2"].NextSHA == "" {
		t.Fatal("missing preview")
	}
	ev.Action = "closed"
	recordHook(&b, "pull_request", ev, "org/demo", 1)
	if !b.Environments["pr-2"].Close {
		t.Fatal("preview not closed")
	}
}
