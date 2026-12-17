package runtime

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestPlatformLiveLogin(t *testing.T) {
	if os.Getenv("LF_LIVE_SMOKE") != "1" {
		t.Skip()
	}
	root := t.TempDir()
	ctx, cancel := context.WithTimeout(context.Background(), 65*time.Second)
	defer cancel()
	pool := &ConversationProcessPool{}
	if !PlatformCodexReady() {
		t.Fatal("auth source not ready")
	}
	c := &ConversationCommand{Provider: "codex", RunnerLogin: true, Bindings: []CredentialBinding{BindCodex}, Argv: []string{"codex", "exec", "--skip-git-repo-check", "--ephemeral", "--sandbox", "read-only", "-m", "gpt-6.3-astra", "Reply with only the result of 137 plus 249. Do not use tools."}}
	res, err := pool.Handle(ctx, root, "", nil, ConversationProcessRequest{Operation: "start", SourceRoot: root, Command: c}, nil)
	if err != nil {
		t.Fatal(err)
	}
	var result string
	var after int64
	for {
		r, err := pool.Handle(ctx, root, "", nil, ConversationProcessRequest{Operation: "poll", ID: res.ID, After: after}, nil)
		if err != nil {
			t.Fatal(err)
		}
		for _, ev := range r.Events {
			result += ev.Message + "\n"
		}
		after = r.Sequence
		if r.Done {
			if r.Error != "" {
				t.Fatal(r.Error, result)
			}
			break
		}
	}
	if !strings.Contains(result, "386") {
		t.Fatal("response did not contain expected result")
	}
	if _, err = os.Stat(filepath.Join(root, "home", ".codex", "auth.json")); !os.IsNotExist(err) {
		t.Fatal("lease not removed")
	}
}
