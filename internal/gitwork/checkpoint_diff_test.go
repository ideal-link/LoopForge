package gitwork

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestCheckpointPreview(t *testing.T) {
	root := t.TempDir()
	dir := filepath.Join(root, "src")
	if err := os.Mkdir(dir, 0700); err != nil {
		t.Fatal(err)
	}
	git := func(args ...string) {
		cmd := exec.Command("git", args...)
		cmd.Dir = dir
		cmd.Env = append(os.Environ(), "GIT_CONFIG_GLOBAL="+os.DevNull, "GIT_CONFIG_NOSYSTEM=1")
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatal(err, string(out))
		}
	}
	put := func(name, text string) {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(text+"\n"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	git("init", "-q")
	put("tracked", "before")
	put(".env", "old-secret")
	git("add", "-f", "tracked", ".env")
	git("-c", "user.email=a@example.invalid", "-c", "user.name=test", "commit", "-qm", "initial")
	put("tracked", "after")
	put("新增.txt", "hello")
	put(".env", "new-secret")
	put(".env.local", "private-value")
	git("config", "core.fsmonitor", "false")
	index := filepath.Join(dir, ".git", "index")
	before, _ := os.ReadFile(index)
	patch := PreviewCheckpoint(context.Background(), root)
	if patch == nil || patch.Partial || !strings.Contains(patch.Diff, "a/src/新增.txt") || !strings.Contains(patch.Diff, "+after") || !strings.Contains(patch.Diff, "-before") || strings.Contains(patch.Diff, "secret") || strings.Contains(patch.Diff, "private-value") {
		t.Fatalf("preview %+v", patch)
	}
	after, _ := os.ReadFile(index)
	if string(before) != string(after) {
		t.Fatal("mutated workspace index")
	}
}
