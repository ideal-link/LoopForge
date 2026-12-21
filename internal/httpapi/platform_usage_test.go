package httpapi

import (
	"agentflow/internal/domain"
	"agentflow/internal/engine"
	"fmt"
	"os"
	"path/filepath"
	"testing"
)

func TestPlatformOwnerQuota(t *testing.T) {
	s, c, owner, other := platformSettingsFixture(t)
	u, _ := s.UserByLoginName("owner")
	t.Setenv("LOOPFORGE_PLATFORM_OWNER_ID", fmt.Sprint(u.ID))
	t.Setenv("LOOPFORGE_PLATFORM_CODEX_OWNER", "")
	t.Setenv("LOOPFORGE_PLATFORM_AGY_HOME", "")
	for _, admin := range []bool{false, true} {
		if admin {
			if _, err := s.GrantPlatformAdmin("member"); err != nil {
				t.Fatal(err)
			}
		}
		if w := c.call(other, "GET", "/api/platform/usage", "", ""); w.Code != 403 {
			t.Fatal(w.Code)
		}
	}
	if w := c.call(owner, "GET", "/api/platform/usage", "", ""); w.Code != 200 || w.Header().Get("Cache-Control") != "private, no-store" {
		t.Fatal(w.Code)
	}
	q := parseCodexQuota([]byte(`{"rateLimits":{"primary":{"usedPercent":0,"windowDurationMins":10080,"resetsAt":123},"secondary":null}}`))
	if len(q) != 1 || q[0].Remaining != 100 || q[0].Window != "weekly" || q[0].Reset != 123 {
		t.Fatal(q)
	}
	q = parseAgyQuota([]byte(`{"command":{"data":{"groups":[{"name":"Gemini","buckets":[{"window":"5h","remaining_fraction":0.625,"reset_time":"2026-12-21T07:13:57Z"},{"window":"weekly"}]}]}}}`))
	if len(q) != 1 || q[0].Remaining != 62.5 || q[0].Reset == 0 {
		t.Fatal(q)
	}
}
func TestPlatformAgyAccess(t *testing.T) {
	f := cvBNewHTTPFixture(t)
	dir := t.TempDir()
	t.Setenv("LOOPFORGE_PLATFORM_CODEX_OWNER", fmt.Sprint(f.user.ID))
	t.Setenv("CODEX_HOME", dir)
	t.Setenv("LOOPFORGE_PLATFORM_AGY_HOME", dir)
	t.Setenv("LOOPFORGE_AGY_RUNTIME_IMAGE", "test")
	t.Setenv("LOOPFORGE_AGY_RUNTIME_VOLUME", "test")
	t.Setenv("PATH", dir)
	if err := os.MkdirAll(filepath.Join(dir, ".gemini/antigravity-cli"), 0700); err != nil {
		t.Fatal(err)
	}
	for file, data := range map[string]string{"agy": "#!/bin/sh\nexit 0", "models.json": `[{"id":"gemini-4-neon-high","name":"Neon"}]`, ".gemini/antigravity-cli/antigravity-oauth-token": `{"token":{"refresh_token":"test"}}`} {
		if err := os.WriteFile(filepath.Join(dir, file), []byte(data), 0700); err != nil {
			t.Fatal(err)
		}
	}
	h := &assistantHandlers{deps: &deps{repo: f.s}}
	cloud := &domain.AssistantExecutionTarget{Pool: domain.ExecutionModeCloud}
	if h.assistantUsesRunnerLogin(f.user.ID, cloud, "codex", "") || !h.assistantUsesRunnerLogin(f.user.ID, cloud, "agy", "") {
		t.Fatal("independent logins")
	}
	if err := f.s.PutUser(domain.User{ID: 91, LoginName: "guest91"}); err != nil {
		t.Fatal(err)
	}
	if err := f.s.PutProject(domain.Project{ID: "demo-agy", Name: "demo", OwnerID: f.user.ID, Members: []domain.ProjectMember{{UserID: 91, Role: "member"}}}); err != nil {
		t.Fatal(err)
	}
	for _, enabled := range []bool{false, true, false} {
		if err := f.s.SetPlatformCodexGrant(f.user.ID, "demo-agy", enabled); err != nil {
			t.Fatal(err)
		}
		if h.assistantUsesRunnerLogin(91, cloud, "agy", "demo-agy") != enabled || engine.ExecutorCredentials(f.s, 91, "demo-agy")("agy") != enabled {
			t.Fatal("project authorization", enabled)
		}
	}
	if h.assistantUsesRunnerLogin(91, cloud, "agy", "") {
		t.Fatal("project sharing granted personal access")
	}
	if err := f.s.SetUserPlatformRole(91, domain.PlatformRoleAdmin); err != nil {
		t.Fatal(err)
	}
	if !h.assistantUsesRunnerLogin(91, cloud, "agy", "") || !engine.ExecutorCredentials(f.s, 91, "")("agy") {
		t.Fatal("administrator missing personal AGY access")
	}
	if h.assistantUsesRunnerLogin(91, cloud, "agy", "demo-agy") {
		t.Fatal("administrator bypassed project revocation")
	}
}
