package httpapi

import (
	"agentflow/internal/domain"
	"agentflow/internal/engine"
	"encoding/json"
	"os"
	"path/filepath"
	"strconv"
	"testing"
)

func TestPlatformCodexGrant(t *testing.T) {
	owner := cvBNewHTTPFixture(t)
	member := owner
	member.user = domain.User{ID: 91, LoginName: "platform-member"}
	if err := owner.s.PutUser(member.user); err != nil {
		t.Fatal(err)
	}
	t.Setenv("LOOPFORGE_PLATFORM_CODEX_OWNER", strconv.FormatInt(owner.user.ID, 10))
	home := t.TempDir()
	t.Setenv("CODEX_HOME", home)
	h := &assistantHandlers{deps: &deps{repo: owner.s}}
	cloud := &domain.AssistantExecutionTarget{Pool: domain.ExecutionModeCloud}
	if h.assistantUsesRunnerLogin(owner.user.ID, cloud, "codex", "") {
		t.Fatal("missing login")
	}
	if err := os.WriteFile(filepath.Join(home, "auth.json"), []byte(`{"tokens":{"access_token":"test","refresh_token":"fixture"}}`), 0600); err != nil {
		t.Fatal(err)
	}
	if !h.assistantUsesRunnerLogin(owner.user.ID, cloud, "codex", "") {
		t.Fatal("owner")
	}
	for id, role := range map[string]string{"shared": "member", "readonly": "viewer", "other": "member"} {
		if err := owner.s.PutProject(domain.Project{ID: id, Name: id, OwnerID: owner.user.ID, Members: []domain.ProjectMember{{UserID: member.user.ID, Role: role}}}); err != nil {
			t.Fatal(err)
		}
	}
	grant := func(f cvBHTTPFixture, id string, on bool, want int) {
		rec := cvBRequest(t, f, "PUT", "/api/runners/platform/codex-sharing", map[string]any{"projectId": id, "enabled": on}, true)
		if rec.Code != want {
			t.Fatal(rec.Code, rec.Body.String())
		}
	}
	if err := owner.s.SetUserPlatformRole(member.user.ID, domain.PlatformRoleAdmin); err != nil {
		t.Fatal(err)
	}
	if !h.assistantUsesRunnerLogin(member.user.ID, cloud, "codex", "") || !engine.ExecutorCredentials(owner.s, member.user.ID, "")("codex") {
		t.Fatal("personal admin access missing")
	}
	rec := cvBRequest(t, member, "GET", "/api/runners/default?conversation=1", nil, true)
	var personal struct {
		Platform domain.PlatformRunnerStatus `json:"platformRunner"`
	}
	if json.Unmarshal(rec.Body.Bytes(), &personal) != nil || personal.Platform.CodexAccount == nil || personal.Platform.CanShareCodex {
		t.Fatal("admin catalog or sharing scope", rec.Code)
	}
	if h.assistantUsesRunnerLogin(member.user.ID, cloud, "codex", "other") || h.assistantUsesRunnerLogin(member.user.ID, cloud, "agy", "") {
		t.Fatal("personal grant leaked")
	}
	grant(member, "shared", true, 403)
	if err := owner.s.SetUserPlatformRole(member.user.ID, ""); err != nil {
		t.Fatal(err)
	}
	if h.assistantUsesRunnerLogin(member.user.ID, cloud, "codex", "") {
		t.Fatal("admin revocation failed")
	}
	t.Setenv("AGENTFLOW_PLATFORM_ADMINS", member.user.LoginName)
	if !h.assistantUsesRunnerLogin(member.user.ID, cloud, "codex", "") {
		t.Fatal("allowlisted administrator")
	}
	t.Setenv("AGENTFLOW_PLATFORM_ADMINS", "")
	grant(member, "shared", true, 403)
	grant(owner, "shared", true, 200)
	grant(owner, "readonly", true, 200)
	for _, id := range []string{"shared", "other", "readonly", ""} {
		want := id == "shared"
		if h.assistantUsesRunnerLogin(member.user.ID, cloud, "codex", id) != want || h.assistantUsesRunnerLogin(member.user.ID, cloud, "agy", id) {
			t.Fatal("access", id)
		}
		if engine.ExecutorCredentials(owner.s, member.user.ID, id)("codex") != want {
			t.Fatal("LOOP", id)
		}
		rec := cvBRequest(t, member, "GET", "/api/runners/default?conversation=1&projectId="+id, nil, true)
		var result struct {
			Platform domain.PlatformRunnerStatus `json:"platformRunner"`
		}
		if json.Unmarshal(rec.Body.Bytes(), &result) != nil || (result.Platform.CodexAccount != nil) != want || result.Platform.CanShareCodex {
			t.Fatal("catalog", id, rec.Code)
		}
	}
	grant(owner, "shared", false, 200)
	if h.assistantUsesRunnerLogin(member.user.ID, cloud, "codex", "shared") {
		t.Fatal("revoked grant")
	}
}
