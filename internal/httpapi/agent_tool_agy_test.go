package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"agentflow/internal/domain"
	"agentflow/internal/engine"
	"agentflow/internal/runtime"
	"agentflow/internal/tracker"
)

func agyChatForTest(t *testing.T, u domain.User, text string) *AgentToolSession {
	t.Helper()
	s := &AgentToolSession{Mode: AgentToolAssistant, RuntimeMode: domain.AssistantModePlatform, ChatSessionID: "agy-chat", ChatOwnerID: u.ID, UserID: u.ID, User: u, ProjectID: "workbench", agy: true, ExecMode: assistantExecMode{AutoWrite: true}, ctx: context.Background(), ExpiresAt: time.Now().Add(time.Minute), turnMessages: []assistantMessage{{Role: "user", Content: text}}}
	if err := agentToolSessions.create(s); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(s.Close)
	return s
}

func TestAGYToolSelection(t *testing.T) {
	h, u := workbenchFixture(t)
	g := &agentToolGateway{deps: h.deps}
	ctx := context.Background()
	names := func(s *AgentToolSession) map[string]bool {
		tools := g.toolList(ctx, s)
		indexes := map[string]bool{}
		for _, item := range tools {
			key := item["name"].(string)
			if indexes[key] {
				t.Fatal("duplicate", key)
			}
			indexes[key] = true
		}
		data, _ := json.Marshal(tools)
		t.Logf("tools=%d bytes=%d", len(tools), len(data))
		if s.agy && (len(tools) < 2 || tools[0]["name"] != agyOpenTool || tools[1]["name"] != sessionSchemaName) {
			t.Fatal("workspace unavailable")
		}
		return indexes
	}
	dev := agyChatForTest(t, u, "同步上传git")
	list := names(dev)
	if !list["agentflow__repositories_list"] || list["agentflow__workflows_save"] || !list[agyExpandTool] || len(list) > 16 {
		t.Fatal(list)
	}
	text, bad := schemaRPC(t, g, dev, sessionSchemaName, "workflows_save")
	if bad || !strings.Contains(text, agyExpandTool) {
		t.Fatal("no way to activate a deferred tool")
	}
	result, err := g.callTool(ctx, dev, json.RawMessage(`{"name":"workbench_load_platform_tools","arguments":{}}`))
	if err != nil || result["isError"] == true || dev.requestedMode() != domain.AssistantModePlatform {
		t.Fatal("could not expand", err, result)
	}
	if err := dev.rotateMode(domain.AssistantModePlatform); err != nil {
		t.Fatal(err)
	}
	if all := names(dev); !all["agentflow__workflows_save"] || all[agyExpandTool] || len(all) <= len(list) {
		t.Fatal("catalog did not expand")
	}
	library := names(agyChatForTest(t, u, "将这条约定写入项目记忆"))
	if !library[projectLibraryTool] || library["agentflow__workflows_save"] || !library[agyExpandTool] {
		t.Fatal("wrong library scope")
	}
	admin := names(agyChatForTest(t, u, "更新 Git 仓库配置和审批工作流"))
	if !admin["agentflow__workflows_save"] || admin[agyExpandTool] {
		t.Fatal("mixed request lost platform tools")
	}
	codex := agyChatForTest(t, u, "同步上传git")
	codex.agy = false
	if tools := names(codex); tools[agyExpandTool] || !tools["agentflow__workflows_save"] {
		t.Fatal("other CLI changed")
	}
}

// Replay the shape of an AGY step rejected locally, followed by successful reads.
// The stream has a tool start, but no corresponding gateway workspace call.
func missingAGYOpen(t *testing.T) *agyOpenAttempt {
	t.Helper()
	a := new(agyOpenAttempt)
	translate := runtime.NewAgentCLITranslator(runtime.AgentCLIAntigravity)
	for _, line := range translate(`{"event":"step_update","step_update":{"conversation_id":"replay","step_type":"tool","step_index":45,"state":"ERROR","tool_info":{"name":"mcp_agentflow_session_workbench_workspace_open","parameters":{},"error":"unknown tool"}}}`) {
		for _, ev := range assistantStreamEvents(line) {
			a.observe(ev)
		}
	}
	for _, name := range []string{sessionSchemaName, "agentflow__repositories_list", "agentflow__issues_list", "agentflow__workflows_list"} {
		a.observe(assistantStreamEvent{Kind: "tool", Tool: "mcp_agentflow_session_" + name})
	}
	if !a.attempted.Load() || a.unsafe.Load() {
		t.Fatal("did not detect lost workspace RPC")
	}
	return a
}

func TestAGYRecoveryBoundaries(t *testing.T) {
	h, u := workbenchFixture(t)
	g := &agentToolGateway{deps: h.deps}
	ctx := context.Background()
	for name, mutate := range map[string]func(*AgentToolSession, *agyOpenAttempt){
		"received": func(s *AgentToolSession, _ *agyOpenAttempt) {
			_, _ = g.callTool(ctx, s, json.RawMessage(`{"name":"workbench_workspace_open","arguments":{"unexpected":true}}`))
		},
		"denied": func(s *AgentToolSession, _ *agyOpenAttempt) {
			g.handleRPC(ctx, s, agentToolRPCRequest{Method: "agentflow/nativeApproval", Params: json.RawMessage(`{"name":"mcp_agentflow_session_workbench_workspace_open","subagent":true}`)})
		},
		"write": func(s *AgentToolSession, a *agyOpenAttempt) {
			a.observe(assistantStreamEvent{Kind: "tool", Tool: "agentflow__issues_save"})
		},
		"child": func(s *AgentToolSession, a *agyOpenAttempt) {
			a.observe(assistantStreamEvent{Kind: "tool", Parent: "child", Tool: agyOpenTool})
		},
		"readonly":           func(s *AgentToolSession, _ *agyOpenAttempt) { s.ExecMode.ReadOnly = true },
		"already handed off": func(s *AgentToolSession, _ *agyOpenAttempt) { s.requestMode(domain.AssistantModeWorkspace) },
		"closed":             func(s *AgentToolSession, _ *agyOpenAttempt) { s.Close() },
		"other CLI":          func(s *AgentToolSession, _ *agyOpenAttempt) { s.agy = false },
		"startup failed":     func(s *AgentToolSession, _ *agyOpenAttempt) { s.workspaceStartFailed.Store(true) },
	} {
		t.Run(name, func(t *testing.T) {
			s := agyChatForTest(t, u, "同步上传git")
			a := missingAGYOpen(t)
			mutate(s, a)
			if a.recover(ctx, s) {
				t.Fatal("unsafe retry")
			}
		})
	}
	s := agyChatForTest(t, u, "同步上传git")
	a := missingAGYOpen(t)
	if !a.canResume(s, errors.New("unknown tool: mcp_agentflow_session_workbench_workspace_open")) || a.canResume(s, errors.New("provider timeout")) {
		t.Fatal("unexpected error retry policy")
	}
	cancelled, cancel := context.WithCancel(ctx)
	cancel()
	if a.recover(cancelled, s) || !a.recover(ctx, s) || a.recover(ctx, s) {
		t.Fatal("recovery should run exactly once")
	}
	if _, err := g.callTool(ctx, s, json.RawMessage(`{"name":"agentflow__issues_save","arguments":{}}`)); !errors.Is(err, errAgentToolForbidden) {
		t.Fatal("recovery exposed write")
	}
	if tools := g.toolList(ctx, s); len(tools) != 2 || tools[0]["name"] != agyOpenTool || tools[1]["name"] != sessionSchemaName {
		t.Fatal("recovery not focused")
	}
}

func TestAGYRecoveryDockerHandoff(t *testing.T) {
	hostConversationWorkspace(t)
	h, u := workbenchFixture(t)
	configureConversationSandbox(t, h)
	en := engine.New(h.repo, runtime.NewManager(t.TempDir()))
	h.engine = en
	g := &agentToolGateway{deps: h.deps}
	g.api = New(h.repo, en, tracker.NewService(), "", "")
	s := agyChatForTest(t, u, "同步上传git")
	if err := h.repo.PutAssistantSession(u.ID, domain.AssistantSession{ID: s.ChatSessionID, ProjectID: s.ProjectID, Messages: []domain.AssistantMessage{{Role: "user", Content: "同步上传git"}}}); err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	root := t.TempDir()
	old := s.Token
	if !missingAGYOpen(t).recover(ctx, s) {
		t.Fatal("no recovery")
	}
	files, err := h.switchConversationProcessMode(s, root, domain.AssistantModePlatform)
	if err != nil {
		t.Fatal(err)
	}
	defer files.Cleanup()
	open := json.RawMessage(`{"name":"mcp_agentflow_session_workbench_workspace_open","arguments":{}}`)
	if _, err = g.callTool(withAgentToolToken(ctx, old), s, open); err == nil {
		t.Fatal("stale token accepted")
	}
	if tools := g.toolList(ctx, s); len(tools) != 2 {
		t.Fatal(len(tools))
	}
	res, err := g.callTool(withAgentToolToken(ctx, s.Token), s, open)
	if err != nil || res["isError"] == true || s.requestedMode() != domain.AssistantModeWorkspace || s.workspaceRun() == "" {
		t.Fatal(err, res)
	}
	defer en.ReleaseWorkspace(s.workspaceRun())
	files2, err := h.switchConversationProcessMode(s, root, domain.AssistantModeWorkspace)
	if err != nil {
		t.Fatal(err)
	}
	defer files2.Cleanup()
	tools, _ := json.Marshal(g.toolList(ctx, s))
	if !strings.Contains(string(tools), "workbench_platform_mode") || s.agyTools.recovering.Load() {
		t.Fatal("workspace tools not restored")
	}
}
