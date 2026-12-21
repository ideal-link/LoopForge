package httpapi

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestPlatformModelRefresh(t *testing.T) {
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
	for file, data := range map[string]string{"agy": "#!/bin/sh\nprintf 'gemini-4-neon-high\\tNeon\\n'", "models.json": `[{"id":"old-model"}]`, ".gemini/antigravity-cli/antigravity-oauth-token": `{"token":{"access_token":"access","refresh_token":"test","expiry":"2099-01-01T00:00:00Z","token_type":"Bearer"}}`} {
		if err := os.WriteFile(filepath.Join(dir, file), []byte(data), 0700); err != nil {
			t.Fatal(err)
		}
	}
	read := func(query string) executorModelCatalog {
		w := cvBRequest(t, f, "GET", "/api/executor-models"+query, nil, true)
		var data map[string]executorModelCatalog
		if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &data) != nil {
			t.Fatal(w.Code)
		}
		return data["agy"]
	}
	if cat := read(""); cat.Source != "platform" || len(cat.Models) != 1 || cat.Models[0].ID != "old-model" {
		t.Fatalf("before %+v", cat)
	}
	if cat := read("?refresh=agy"); cat.Stale || cat.UpdatedAt == 0 || len(cat.Models) != 1 || cat.Models[0].ID == "old-model" {
		t.Fatalf("after %+v", cat)
	}
	if err := os.WriteFile(filepath.Join(dir, "agy"), []byte("#!/bin/sh\nexit 1"), 0700); err != nil {
		t.Fatal(err)
	}
	var sync platformCatalogSync
	sync.refresh(t.Context(), "agy")
	if at, failed := sync.status("agy"); !failed || at == 0 || at > time.Now().Unix() {
		t.Fatal("missing stale flag")
	}
	if cat := read(""); len(cat.Models) != 1 || cat.Models[0].ID == "old-model" {
		t.Fatal("lost cached list")
	}
}
