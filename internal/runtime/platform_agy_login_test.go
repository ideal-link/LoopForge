package runtime

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestPlatformAgyNoLoginCopies(t *testing.T) {
	home, root := t.TempDir(), t.TempDir()
	t.Setenv("LOOPFORGE_PLATFORM_AGY_HOME", home)
	login, _ := runnerLoginSpec(AgentCLIAntigravity)
	dir := filepath.Join(root, "home", login.dir)
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	names := []string{login.file, antigravityUnifiedTokenFile, antigravityUnifiedTokenFile + "-session"}
	for _, name := range names {
		if err := os.WriteFile(filepath.Join(dir, name), []byte("stale"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	if _, _, err := prepareConversationRunnerLogin(root, login, true); err == nil {
		t.Fatal("unsafe fallback")
	}
	for _, name := range names {
		if _, err := os.Stat(filepath.Join(dir, name)); !os.IsNotExist(err) {
			t.Fatal("retained stale login")
		}
	}
	if !hostedAgy("agy", true) || hostedAgy("codex", true) || hostedAgy("agy", false) {
		t.Fatal("wrong login selection")
	}
}

type agyFake struct {
	Sandbox
	calls int
}

func (*agyFake) Driver() string { return "docker" }
func (f *agyFake) Exec(ctx context.Context, c CommandSpec, s EventSink) (string, error) {
	f.calls++
	if c.Argv[0] != "/guard/agy-shell" || c.Argv[2] != "pwd" || len(c.environment) != 0 {
		return "", errors.New("invalid command")
	}
	return "/workspace", nil
}
func TestPlatformAgyWorkspace(t *testing.T) {
	t.Setenv("LOOPFORGE_AGY_DOCKER_GUARD", "/guard/agy")
	f := &agyFake{}
	ctx := context.Background()
	b := agyBridge{ctx: ctx, sandbox: f, readOnly: true}
	if _, err := b.exec(ctx, "pwd"); err == nil {
		t.Fatal("read only")
	}
	b.readOnly = false
	b.forward = func(context.Context, string, json.RawMessage) (json.RawMessage, error) {
		return nil, errors.New("offline")
	}
	if _, err := b.exec(ctx, "pwd"); err == nil {
		t.Fatal("offline")
	}
	if f.calls != 0 {
		t.Fatal("executed without approval")
	}
	b.forward = func(_ context.Context, _ string, raw json.RawMessage) (json.RawMessage, error) {
		if !strings.Contains(string(raw), "agentflow/nativeApproval") {
			t.Fatal("missing approval")
		}
		return json.RawMessage(`{"result":{"allow":true}}`), nil
	}
	out, err := b.exec(ctx, "pwd")
	if err != nil || out != "/workspace" || f.calls != 1 {
		t.Fatal(out, err)
	}
}
func TestPlatformAgyFrame(t *testing.T) {
	c := AgentCLICommand("agy", AgentCLICommandOptions{Prompt: "hello", RunnerLogin: true, Model: "gemini-4-neon-high"})
	r, err := agyFrame(c, nil, "")
	if err != nil {
		t.Fatal(err)
	}
	raw, _ := io.ReadAll(r)
	if strings.Contains(string(raw), "skip-permissions") || !strings.Contains(string(raw), agyExec) {
		t.Fatal("invalid frame")
	}
	c.Argv = []string{"agy", "--settings", "{}", "-p", "ok"}
	if _, err := agyFrame(c, nil, ""); err == nil {
		t.Fatal("untrusted settings")
	}
}
