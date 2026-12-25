package httpapi

import (
	"agentflow/internal/domain"
	"fmt"
	"strings"
	"testing"
)

func TestOwnerPrivateProjects(t *testing.T) {
	s, client, owner, other := platformSettingsFixture(t)
	user, _ := s.UserByLoginName("owner")
	t.Setenv("LOOPFORGE_PLATFORM_OWNER_ID", fmt.Sprint(user.ID))
	const origin = "http://localhost"
	const body = `{"id":"secret-test","name":"HiddenExample","ownerPrivate":true,"autoSyncEnabled":true}`
	if err := s.PutProject(domain.Project{ID: "ordinary", Name: "Ordinary"}); err != nil {
		t.Fatal(err)
	}
	w := client.call(owner, "GET", "/api/auth/current", "", "")
	if !strings.Contains(w.Body.String(), `"isPlatformOwner":true`) {
		t.Fatal(w.Body.String())
	}
	w = client.call(owner, "POST", "/api/projects", origin, body)
	if w.Code != 200 || !strings.Contains(w.Body.String(), `"ownerPrivate":true`) {
		t.Fatalf("%d %s", w.Code, w.Body.String())
	}
	if err := s.PutAgent(domain.AgentDefinition{ID: "hidden-role", Name: "HiddenRole", ProjectID: "secret-test", Shared: true}); err != nil {
		t.Fatal(err)
	}
	if err := s.PutIssue(domain.Issue{ID: "hidden-issue", Title: "HiddenIssue", ProjectID: "secret-test"}); err != nil {
		t.Fatal(err)
	}
	for _, admin := range []bool{false, true} {
		if admin {
			if _, err := s.GrantPlatformAdmin("member"); err != nil {
				t.Fatal(err)
			}
		}
		for _, path := range []string{"/api/projects", "/api/projects?scope=all", "/api/bootstrap"} {
			w = client.call(other, "GET", path, "", "")
			if w.Code != 200 || strings.Contains(w.Body.String(), "secret-test") || !strings.Contains(w.Body.String(), "ordinary") {
				t.Errorf("admin=%v %s status=%d leak=%v", admin, path, w.Code, strings.Contains(w.Body.String(), "secret-test"))
			}
		}
		for _, path := range []string{"/api/agents", "/api/assistant/references?scope=all", "/api/issues", "/api/mcp-servers", "/api/runs"} {
			w = client.call(other, "GET", path, "", "")
			if w.Code != 200 || strings.Contains(w.Body.String(), "secret-test") || strings.Contains(w.Body.String(), "HiddenRole") {
				t.Errorf("%s status=%d or private data", path, w.Code)
			}
		}
		for _, req := range [][3]string{
			{"GET", "/api/sync/logs?projectId=secret-test", ""},
			{"GET", "/api/sync/status?projectId=secret-test", ""},
			{"POST", "/api/sync/now?projectId=secret-test", "{}"},
			{"POST", "/api/sync/now", `{"projectId":"secret-test"}`},
		} {
			w = client.call(other, req[0], req[1], origin, req[2])
			if w.Code != 404 && w.Code != 403 {
				t.Errorf("private sync admin=%v %s: %d", admin, req[1], w.Code)
			}
		}
		for _, v := range [][3]string{{"GET", "/api/agents/hidden-role", ""}, {"GET", "/api/issues/hidden-issue", ""}, {"GET", "/api/projects/secret-test", ""}, {"POST", "/api/projects/secret-test/join-requests", "{}"}, {"DELETE", "/api/projects/secret-test", ""}, {"PUT", "/api/projects", body}, {"POST", "/api/projects", strings.Replace(body, "secret-test", "forged", 1)}, {"GET", "/api/issues?projectId=secret-test", ""}, {"PUT", fmt.Sprintf("/api/platform/accounts/%d/password", user.ID), `{"password":"anotherpassword"}`}} {
			w = client.call(other, v[0], v[1], origin, v[2])
			if w.Code != 404 && w.Code != 403 {
				t.Errorf("%v %s %s %d", admin, v[0], v[1], w.Code)
			}
		}
	}
	w = client.call(owner, "PUT", "/api/projects", `http://localhost`, `{"id":"secret-test","name":"Edited"}`)
	if w.Code != 200 || !strings.Contains(w.Body.String(), `"ownerPrivate":true`) {
		t.Fatal(w.Code, w.Body.String())
	}
	// A legacy form omitting both flags must preserve both settings.
	saved, ok := s.Project("secret-test")
	if !ok || !saved.OwnerPrivate || !saved.AutoSyncEnabled {
		t.Fatal("private project lost settings on edit")
	}
	w = client.call(owner, "PUT", "/api/projects", origin, `{"id":"secret-test","name":"Edited","autoSyncEnabled":false}`)
	saved, ok = s.Project("secret-test")
	if w.Code != 200 || !ok || !saved.OwnerPrivate || saved.AutoSyncEnabled {
		t.Fatal("changing sync settings must preserve private visibility")
	}
}
