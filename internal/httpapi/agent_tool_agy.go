package httpapi

import (
	"context"
	"encoding/json"
	"regexp"
	"strings"
	"sync/atomic"
	"time"

	"agentflow/internal/domain"
)

const (
	agyOpenTool   = "workbench_workspace_open"
	agyExpandTool = "workbench_load_platform_tools"
)

// These flags belong to one user turn. The gateway observes actual requests
// independently of the CLI, which can reject a tool before sending any RPC.
type agyTurnTools struct {
	expanded   atomic.Bool
	recovering atomic.Bool
	reached    atomic.Bool
}

func agyPlatformTurn(s *AgentToolSession) bool {
	return s != nil && s.agy && s.Mode == AgentToolAssistant && s.RuntimeMode != domain.AssistantModeWorkspace &&
		!s.sopDesigner() && s.ChatSessionID != "" && !s.terminalToolsOnly()
}

// Bound English keywords but preserve mixed Chinese commands such as 上传git.
var gitTaskWord = regexp.MustCompile(`(^|[^a-z0-9])(git|github|gitee|gitlab|checkout|pull request|merge request|code review|run tests|workspace)([^a-z0-9]|$)`)

func agyDevelopmentTurn(s *AgentToolSession) bool {
	text := strings.ToLower(lastAssistantUserContent(s.turnMessages))
	// Leave mixed platform operations, including repository configuration, intact.
	for _, word := range []string{"mcp", "workflow", "工作流", "定时", "审批", "凭据", "权限", "配置仓库", "仓库配置", "添加仓库", "绑定仓库", "执行机器", "创建项目", "创建需求", "成员", "sop", "创建loop", "配置loop", "知识库", "项目记忆", "project memory", "knowledge base"} {
		if strings.Contains(text, word) {
			return false
		}
	}
	for _, word := range []string{"拉取代码", "提交到仓库", "同步仓库", "上传仓库", "推送到仓库", "修改文件", "运行脚本", "拉代码", "克隆仓库", "提交代码", "推送代码", "合并分支", "切换分支", "源码", "代码", "修复bug", "修复 bug", "编译", "运行测试", "单元测试", "跑测试", "改造前端", "改造后端", "工作区"} {
		if strings.Contains(text, word) {
			return true
		}
	}
	return gitTaskWord.MatchString(text)
}

func agyExpandDescriptor(s *AgentToolSession) agentToolDescriptor {
	return agentToolDescriptor{Name: agyExpandTool, Kind: "agy-catalog",
		Description: sessionLanguage(s).Text("需要当前清单以外的平台管理或集成工具时，传 {} 加载常规工具并续接。本操作不执行目标工具。", "Use {} to load the regular platform and integration tools and resume. This does not execute the requested operation."),
		InputSchema: json.RawMessage(`{"type":"object","properties":{},"additionalProperties":false}`)}
}

// Trim only what the CLI advertises. Calls still pass through the normal
// session catalog, schema lookup, approval and dispatch checks.
func agyToolList(s *AgentToolSession, catalog []agentToolDescriptor) []agentToolDescriptor {
	if !agyPlatformTurn(s) {
		return catalog
	}
	recovering := s.agyTools.recovering.Load()
	development := !s.agyTools.expanded.Load() && agyDevelopmentTurn(s)
	library := focusLibraryCatalog(s)
	out := make([]agentToolDescriptor, 0, len(catalog))
	for _, name := range []string{agyOpenTool, sessionSchemaName} {
		if tool, ok := lookupAgentTool(catalog, name); ok {
			out = append(out, tool)
		}
	}
	if recovering {
		return out
	}
	for _, t := range catalog {
		if t.Name == agyOpenTool || t.Name == sessionSchemaName {
			continue
		}
		if development || library {
			switch {
			case t.ServerID != "":
				if !s.SelectedMCPIDs[t.ServerID] && t.Kind != "knowledge" {
					continue
				}
			case t.Kind == "agentflow":
				if library {
					if !strings.HasPrefix(t.UpstreamName, "knowledge_") && t.UpstreamName != "projects_get" && t.UpstreamName != "runs_get" {
						continue
					}
					break
				}
				switch t.UpstreamName {
				case "projects_get", "repositories_list", "repositories_get", "issues_list", "issues_get", "runs_get":
				default:
					continue
				}
			case t.Kind == "browser":
				continue
			}
		}
		out = append(out, t)
	}
	return out
}

func agyExpandable(s *AgentToolSession) bool {
	return agyPlatformTurn(s) && !s.agyTools.expanded.Load() && !s.agyTools.recovering.Load() && (agyDevelopmentTurn(s) || focusLibraryCatalog(s))
}

func (h *agentToolGateway) expandAGYTools(ctx context.Context, s *AgentToolSession, args map[string]any) (string, error) {
	if len(args) != 0 || !agyExpandable(s) || s.dispatchRunning() || !h.nativeToolTurnActive(ctx, s) || !s.agyTools.expanded.CompareAndSwap(false, true) {
		return "", errAgentToolForbidden
	}
	s.requestMode(domain.AssistantModePlatform)
	return jsonObject(map[string]any{"handoff": true, "notice": handoffNotice(sessionLanguage(s))}), nil
}

// Only these reads can precede a recovery. In particular an actual open
// request, even one refused by the gateway, is never retried automatically.
func agySafeLookup(name string) bool {
	if name == sessionSchemaName {
		return true
	}
	if short, ok := strings.CutPrefix(name, "agentflow__"); ok {
		op, known := assistantPublicOperations[short]
		return known && op.ReadOnly
	}
	return false
}

type agyOpenAttempt struct {
	attempted atomic.Bool
	unsafe    atomic.Bool
}

func (a *agyOpenAttempt) observe(ev assistantStreamEvent) {
	if ev.Kind != "tool" {
		return
	}
	name := stripAgentToolServerPrefix(ev.Tool)
	if ev.Parent != "" || ev.Subagent != "" {
		a.unsafe.Store(true)
		return
	}
	if name == agyOpenTool {
		a.attempted.Store(true)
	} else if !agySafeLookup(name) {
		a.unsafe.Store(true)
	}
}

func (a *agyOpenAttempt) missing(s *AgentToolSession) bool {
	return a.attempted.Load() && !a.unsafe.Load() && !s.agyTools.reached.Load()
}

// A client-side rejection may be followed by a normal answer, or the
// CLI may terminate with an explicit unknown-tool error.
func (a *agyOpenAttempt) canResume(s *AgentToolSession, err error) bool {
	if !a.missing(s) {
		return false
	}
	if err == nil {
		return true
	}
	msg := strings.ToLower(err.Error())
	return strings.Contains(msg, "unknown tool") && strings.Contains(msg, agyOpenTool)
}

// A tool call present only in the client trace did not get to the gateway.
// Resume the same journal once, with only the entry point and schema helper.
// Do not replay the prompt or infer arguments from the client's response.
func (a *agyOpenAttempt) recover(ctx context.Context, s *AgentToolSession) bool {
	if !a.missing(s) || ctx.Err() != nil || !agyPlatformTurn(s) || s.ExecMode.ReadOnly || s.workspaceStartFailed.Load() ||
		s.requestedMode() != "" || s.dispatchRunning() || s.finished() || s.closed.Load() || s.expired(time.Now()) || len(mainBotWorkspaceTools(s)) == 0 {
		return false
	}
	return s.agyTools.recovering.CompareAndSwap(false, true)
}
