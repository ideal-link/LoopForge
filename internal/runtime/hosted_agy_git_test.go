package runtime

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"testing"
)

type gitBridgeSandbox struct {
	Sandbox
	last CommandSpec
}

func (*gitBridgeSandbox) Driver() string { return "docker" }
func (s *gitBridgeSandbox) Exec(_ context.Context, c CommandSpec, _ EventSink) (string, error) {
	s.last = c
	return "ok", nil
}

func TestHostedAGYConversationGit(t *testing.T) {
	t.Setenv("LOOPFORGE_AGY_DOCKER_GUARD", "/guard/agy")
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	sb := &gitBridgeSandbox{}
	approved, grants := 0, 0
	b := agyBridge{ctx: ctx, sandbox: sb, token: "turn", workspaceGit: true, gitEnv: map[string]string{SessionGatewayEnv: "http://relay/git", "LF_AGY_MCP_RELAY": "relay"}}
	b.forward = func(_ context.Context, token string, data json.RawMessage) (json.RawMessage, error) {
		var req struct{ Method string }
		if token != "turn" || json.Unmarshal(data, &req) != nil {
			return nil, errors.New("invalid turn")
		}
		switch req.Method {
		case "agentflow/nativeApproval":
			approved++
			return json.RawMessage(`{"result":{"allow":true}}`), nil
		case gitCredentialMethod:
			grants++
			return json.RawMessage(`{"result":{"username":"speaker"}}`), nil
		}
		return nil, errors.New("unexpected RPC")
	}
	if _, err := b.exec(ctx, "git status"); err != nil {
		t.Fatal(err)
	}
	c := sb.last
	if approved != 1 || !slices.Contains(c.CredentialBindings, BindGitWorkspace) || slices.Contains(c.CredentialBindings, BindGit) || len(c.environment) != 2 || c.environment[SessionGatewayEnv] != "http://relay/git" || c.environment["LF_AGY_MCP_RELAY"] != "relay" {
		t.Fatal("missing guarded speaker binding")
	}
	req := json.RawMessage(`{"method":"agentflow/gitCredential","params":{"host":"github.com","protocol":"https"}}`)
	if _, err := b.gitCall(ctx, "scoped", req); err != nil {
		t.Fatal(err)
	}
	if _, err := b.gitCall(ctx, "scoped", json.RawMessage(`{"method":"agentflow/nativeApproval"}`)); err == nil {
		t.Fatal("git relay forwarded non-Git request")
	}
	if _, err := b.call(ctx, "cli", req); err == nil {
		t.Fatal("CLI bypassed git relay")
	}
	b.workspaceGit = false
	b.gitEnv = nil
	if _, err := b.exec(ctx, "git status"); err != nil || !slices.Contains(sb.last.CredentialBindings, BindGit) || len(sb.last.environment) != 0 {
		t.Fatal("LOOP binding changed")
	}
	b.workspaceGit = true
	cancel()
	if _, err := b.gitCall(context.Background(), "scoped", req); err == nil || grants != 1 {
		t.Fatal("expired turn relayed request")
	}
}
