package httpapi

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestStorageAdminOnly(t *testing.T) {
	_, client, owner, member := platformSettingsFixture(t)
	dir := t.TempDir()
	t.Setenv("LOOPFORGE_RUN_OUTPUT_DIR", dir)
	const route = "/api/platform/storage"
	write := func(at int64) {
		if err := os.WriteFile(filepath.Join(dir, ".disk-status.json"), []byte(fmt.Sprintf(`{"used":86,"free":100,"at":%d}`, at)), 0600); err != nil {
			t.Fatal(err)
		}
	}
	write(time.Now().Unix())
	if w := client.call(owner, "GET", route, "", ""); w.Code != 200 {
		t.Fatal(w.Code)
	}
	if w := client.call(member, "GET", route, "", ""); w.Code != 403 {
		t.Fatal(w.Code)
	}
	write(1)
	if w := client.call(owner, "GET", route, "", ""); w.Code != 204 {
		t.Fatal(w.Code)
	}
}
