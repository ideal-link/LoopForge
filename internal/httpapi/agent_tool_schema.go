package httpapi

import (
	"encoding/json"
	"fmt"
	"strings"

	"agentflow/internal/domain"
)

const sessionSchemaName = "workbench_tool_schema"

func sessionSchemaTool() agentToolDescriptor {
	return agentToolDescriptor{
		Name:        sessionSchemaName,
		Kind:        "workbench",
		Description: "查询本轮可见工具的准确名称、用途和参数，name 可填工具列表里的完整名称或平台操作短名。查询只返回说明。提交平台写入草稿前先核对参数。",
		InputSchema: json.RawMessage(`{"type":"object","properties":{"name":{"type":"string","minLength":1}},"required":["name"],"additionalProperties":false}`),
	}
}

// Listing and lookup must show the same localized, provider-compatible schema.
// Operate on a copy so cached descriptors stay independent of the CLI.
func advertisedTool(s *AgentToolSession, tool agentToolDescriptor) agentToolDescriptor {
	tool = localizeSessionTool(s, tool)
	tool.InputSchema = defaultToolSchema(tool.InputSchema)
	if s.agy {
		tool.InputSchema = agySchema(tool.InputSchema)
		if tool.Name == agyOpenTool && tool.Kind == "workspace" {
			tool.Description = sessionLanguage(s).Text("进入当前会话工作区，读取仓库、编辑文件或执行 Git 前直接传 {}。仅指定其他环境或接管已有运行时填写相应 ID。handoff=true 时只回复「好的。」并结束本阶段。子 Agent 不可用。", "Open the current workspace with {} before accessing code, files or Git. Supply an ID only to change environment or attach a run. End this phase on handoff=true. Main agent only.")
		}
	}
	return tool
}

// Draft operations intentionally have no executable descriptor in confirmation
// mode. Restrict this exception to writes the current surface can propose.
func draftSchemaTool(s *AgentToolSession, name string) (agentToolDescriptor, bool) {
	op, ok := assistantPublicOperations[name]
	if !ok || op.ReadOnly || agentflowNoisyTool(name) || s.ExecMode.ReadOnly || s.RuntimeMode == domain.AssistantModeWorkspace {
		return agentToolDescriptor{}, false
	}
	if s.sopDesigner() {
		if name != "workflows_save" && name != "agents_save" {
			return agentToolDescriptor{}, false
		}
	} else if assistantPlatformToolAllowed(s.ExecMode, name) {
		return agentToolDescriptor{}, false
	}
	schema, _ := json.Marshal(platformToolInputSchema(op))
	return agentToolDescriptor{Name: name, Description: op.Description, InputSchema: schema}, true
}

func sessionToolSchema(s *AgentToolSession, catalog []agentToolDescriptor, raw json.RawMessage) (map[string]any, error) {
	var input struct {
		Name string `json:"name"`
	}
	if len(raw) > 0 {
		if err := json.Unmarshal(raw, &input); err != nil {
			return nil, err
		}
	}
	lang := sessionLanguage(s)
	name := stripAgentToolServerPrefix(input.Name)
	short := strings.TrimPrefix(name, "agentflow__")
	tool, ok := lookupAgentTool(catalog, name)
	if !ok && !strings.Contains(name, "__") {
		tool, ok = lookupAgentTool(catalog, namespaceAgentTool("agentflow", name))
	}
	draft := false
	if !ok {
		tool, ok = draftSchemaTool(s, short)
		draft = ok
	}
	if !ok {
		msg := schemaLookupHint(s, catalog, name)
		if s.RuntimeMode == domain.AssistantModeWorkspace && assistantPublicOperations[short].Name != "" {
			return nil, fmt.Errorf("%w: %s", errAgentToolForbidden, msg)
		}
		return mcpToolTextResult(msg, true), nil
	}
	tool = advertisedTool(s, tool)
	result := map[string]any{"name": tool.Name, "description": tool.Description, "inputSchema": tool.InputSchema}
	if tool.Kind == "agentflow" && tool.UpstreamName != "" {
		// Preserve the bare name consumed by draft clients.
		result["name"] = tool.UpstreamName
		result["callName"] = tool.Name
	}
	if draft {
		result["draftOnly"] = true
		result["usage"] = lang.Text("仅供草稿使用。通过 submit_assistant_reply 的 drafts 提交，等待用户确认。", "Draft only. Submit through drafts in submit_assistant_reply for confirmation.")
	}
	if !draft && agyExpandable(s) {
		if _, listed := lookupAgentTool(agyToolList(s, catalog), tool.Name); !listed {
			result["usage"] = lang.Text("此工具未加载。先调用 workbench_load_platform_tools，传 {}，续接后再使用。", "Call workbench_load_platform_tools with {} and resume before using this tool.")
		}
	}
	if tool.Name == "workbench_workspace_open" && !s.ExecMode.ReadOnly {
		result["usage"] = workspaceEntryHint(s)
	}
	body, err := json.Marshal(result)
	if err != nil {
		return nil, err
	}
	return mcpToolTextResult(string(body), false), nil
}

func workspaceEntryHint(s *AgentToolSession) string {
	return sessionLanguage(s).Text("读取仓库、操作项目文件或运行命令前，请直接调用 workbench_workspace_open，使用默认环境时传 {}。返回 handoff=true 后结束本阶段，续接后再用原生工具。", "For repository access, project files or commands, call workbench_workspace_open directly with {} for the default environment. End this phase on handoff=true and use native tools after resuming.")
}

func schemaLookupHint(s *AgentToolSession, catalog []agentToolDescriptor, name string) string {
	lang := sessionLanguage(s)
	msg := lang.Text("当前工具列表中没有匹配名称。请按 tools/list 中的准确名称查询，例如 ", "No matching tool in this mode. Use an exact name from tools/list, for example ")
	// Never echo raw input or suggest tools outside this turn's catalog.
	best, bestScore := "", -1
	parts := strings.FieldsFunc(strings.ToLower(truncateRunes(name, 160)), func(r rune) bool { return r == '_' || r == '-' || r == '.' })
	for _, t := range catalog {
		if t.Name == sessionSchemaName {
			continue
		}
		score := 0
		for _, part := range parts {
			if len(part) >= 3 && strings.Contains(t.Name, part) {
				score++
			}
		}
		if score > bestScore {
			best, bestScore = t.Name, score
		}
	}
	if best == "" {
		return lang.Text("本轮没有其他可查询的工具。", "There are no other tools to inspect in this turn.")
	}
	_, canOpen := lookupAgentTool(catalog, "workbench_workspace_open")
	canOpen = canOpen && !s.ExecMode.ReadOnly
	if canOpen && (bestScore == 0 || strings.Contains(name, "workspace") || name == "run_command" || name == "read_file") {
		best = "workbench_workspace_open"
	}
	example, _ := json.Marshal(map[string]string{"name": best})
	msg += string(example)
	if canOpen && best == "workbench_workspace_open" {
		msg += " " + workspaceEntryHint(s)
	} else if _, ok := lookupAgentTool(catalog, "workbench_platform_mode"); ok {
		msg += " " + lang.Text("已在工作区，可直接使用原生文件和命令工具。需要平台管理工具时调用 workbench_platform_mode，传 {}。", "Already in workspace mode. Use native file and command tools here. Call workbench_platform_mode with {} for platform operations.")
	}
	return msg
}
