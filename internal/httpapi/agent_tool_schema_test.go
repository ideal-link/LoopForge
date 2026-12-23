package httpapi

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"agentflow/internal/domain"
	"agentflow/internal/locale"
)

func schemaRPC(t *testing.T, g *agentToolGateway, s *AgentToolSession, alias, target string) (string, bool) {
	t.Helper()
	params, _ := json.Marshal(map[string]any{"name": alias, "arguments": map[string]string{"name": target}})
	response := g.handleRPC(withAgentToolToken(context.Background(), s.Token), s, agentToolRPCRequest{JSONRPC: "2.0", ID: 1, Method: "tools/call", Params: params})
	if response.Error != nil {
		return response.Error.Message, true
	}
	result := response.Result.(map[string]any)
	return result["content"].([]map[string]any)[0]["text"].(string), result["isError"] == true
}

func TestSessionSchemaToolRealCatalog(t *testing.T) {
	h, a, _, _, conv := sharedWorkbenchFixture(t)
	g := &agentToolGateway{deps: h.deps}
	s := &AgentToolSession{Mode: AgentToolAssistant, RuntimeMode: domain.AssistantModePlatform, ChatSessionID: conv.ID, ChatOwnerID: a.ID, ProjectID: conv.ProjectID, UserID: a.ID, User: a, agy: true, ExecMode: assistantExecMode{AutoWrite: true}, ExpiresAt: time.Now().Add(time.Minute), ctx: context.Background()}
	if err := agentToolSessions.create(s); err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	check := func() {
		t.Helper()
		listed := g.toolList(context.Background(), s)
		t.Log(s.RuntimeMode, len(listed))
		for _, item := range listed {
			name := item["name"].(string)
			text, bad := schemaRPC(t, g, s, "mcp_agentflow_session_workbench_tool_schema", "mcp_agentflow_session_"+name)
			var data struct {
				Name, CallName, Description string
				InputSchema                 json.RawMessage
			}
			if bad || json.Unmarshal([]byte(text), &data) != nil {
				t.Fatalf("lookup %s: %s", name, text)
			}
			if (data.Name != name && data.CallName != name) || data.Description != item["description"] || !bytes.Equal(data.InputSchema, item["inputSchema"].(json.RawMessage)) {
				t.Fatalf("lookup and listing disagree on %s", name)
			}
			if name == "agentflow__mcp_servers_save" && strings.Contains(string(data.InputSchema), `"enum":[""`) {
				t.Fatal("empty AGY enum")
			}
		}
	}
	check()
	for _, prefix := range []string{"", "mcp__agentflow_session__", "agentflow_session__", "agentflow_session_", "mcp_agentflow_session_"} {
		text, bad := schemaRPC(t, g, s, sessionSchemaName, prefix+"workbench_workspace_open")
		if bad || !strings.Contains(text, "sandboxProfileId") || !strings.Contains(text, "{}") {
			t.Fatal(prefix, text)
		}
	}
	for _, target := range []string{"workbench_workspace_exec", "run_command", "read_file", ""} {
		text, bad := schemaRPC(t, g, s, sessionSchemaName, target)
		if !bad || !strings.Contains(text, `{"name":"workbench_workspace_open"}`) || !strings.Contains(text, "handoff=true") {
			t.Fatal(target, text)
		}
	}
	for _, child := range []bool{false, true} {
		raw, _ := json.Marshal(map[string]any{"name": "mcp_agentflow_session_workbench_workspace_open", "subagent": child})
		result := g.approveNativeTool(context.Background(), s, raw)
		if result.Allow == child {
			t.Fatalf("workspace entry permission for child=%v: %+v", child, result)
		}
	}
	denied := g.approveNativeTool(context.Background(), s, json.RawMessage(`{"name":"run_command","input":{"command":"git status"}}`))
	if denied.Allow || !strings.Contains(denied.Reason, "workbench_workspace_open") {
		t.Fatal(denied)
	}
	if !strings.Contains(agentToolSessionInstructions(s), "workbench_workspace_open") {
		t.Fatal("missing platform guidance")
	}
	if s.requestedMode() != "" || s.workspaceRun() != "" {
		t.Fatal("schema lookup executed a handoff")
	}
	old := s.Token
	if err := s.rotateMode(domain.AssistantModeWorkspace); err != nil {
		t.Fatal(err)
	}
	check()
	if _, err := g.callTool(withAgentToolToken(context.Background(), old), s, json.RawMessage(`{"name":"workbench_tool_schema","arguments":{"name":"workbench_platform_mode"}}`)); !errors.Is(err, errAgentToolInvalidSession) {
		t.Fatalf("stale token: %v", err)
	}
	for _, target := range []string{"issues_list", "agents_save", "workbench_workspace_open"} {
		msg, bad := schemaRPC(t, g, s, sessionSchemaName, target)
		if !bad || strings.Contains(msg, "inputSchema") || !strings.Contains(msg, "workbench_platform_mode") {
			t.Fatalf("workspace exposed %s: %s", target, msg)
		}
	}
}

func TestSessionSchemaDraftAndScope(t *testing.T) {
	g := &agentToolGateway{}
	for _, tc := range []struct {
		target                        string
		designer, readOnly, wantDraft bool
	}{
		{"issues_dispatch", false, false, true}, {"agentflow__issues_dispatch", false, true, false},
		{"agents_save", true, false, true}, {"workflows_save", true, false, true}, {"mcp_servers_save", true, false, false},
	} {
		s := &AgentToolSession{Mode: AgentToolAssistant, ExecMode: assistantExecMode{ReadOnly: tc.readOnly}, ExpiresAt: time.Now().Add(time.Minute)}
		if tc.designer {
			s.Surface = assistantSurfaceSOPDesigner
		}
		text, bad := schemaRPC(t, g, s, sessionSchemaName, tc.target)
		if bad == tc.wantDraft || strings.Contains(text, `"draftOnly":true`) != tc.wantDraft || strings.Contains(text, "inputSchema") != tc.wantDraft {
			t.Fatal(tc, text)
		}
	}
}

func TestSessionSchemaRestrictedAndUpstream(t *testing.T) {
	g := &agentToolGateway{}
	s := &AgentToolSession{Mode: AgentToolAssistant, ExecMode: assistantExecMode{AutoWrite: true}, ExpiresAt: time.Now().Add(time.Minute), ctx: locale.WithContext(context.Background(), locale.English), catalog: []agentToolDescriptor{sessionSchemaTool(), {Name: "notes__get", ServerID: "notes", Description: "Read a note", InputSchema: json.RawMessage(`{"type":"object","properties":{"id":{"type":"string"}}}`)}}}
	text, bad := schemaRPC(t, g, s, sessionSchemaName, "mcp__agentflow_session__notes__get")
	if bad || !strings.Contains(text, "Read a note") || !strings.Contains(text, `"id"`) {
		t.Fatal(text)
	}
	for _, target := range []string{"mcp_servers_save", "private_arg__get", "workbench_workspace_open"} {
		msg, bad := schemaRPC(t, g, s, sessionSchemaName, target)
		if !bad || strings.Contains(msg, target) || strings.Contains(msg, "inputSchema") || !strings.Contains(msg, "notes__get") || !strings.Contains(msg, "No matching tool") {
			t.Fatal(msg)
		}
	}
}
