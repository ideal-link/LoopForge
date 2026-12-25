package httpapi

import (
	"agentflow/internal/domain"
	"agentflow/internal/engine"
	"context"
	"encoding/json"
	"errors"
	"github.com/gin-gonic/gin"
	"strings"
)

const monoSubmitTool = "workbench_monorepo_submit"

func monoSubmitDescriptor() agentToolDescriptor {
	return agentToolDescriptor{Name: monoSubmitTool, Kind: "mono-submit", Description: "仅当用户要求交付时，校验当前工作区所有受限仓库的修改范围，提交到项目独立分支并推送。openPR=true 时同时发起 GitHub PR，不合并。模块模式按实际变更返回影响范围、负责人和回归检查，发起 PR 同时邀请审核人。", InputSchema: json.RawMessage(`{"type":"object","properties":{"message":{"type":"string","minLength":1,"maxLength":240},"openPR":{"type":"boolean"}},"required":["message"],"additionalProperties":false}`)}
}
func scopedToolRun(h *agentToolGateway, s *AgentToolSession) bool {
	r, ok := h.repo.RunState(s.workspaceRun())
	return ok && len(r.ScopedRepositories()) > 0
}
func (h *agentToolGateway) submitMonorepo(ctx context.Context, s *AgentToolSession, args map[string]any) (string, error) {
	if s.ExecMode.ReadOnly || s.UserID <= 0 || s.UserID != s.User.ID || s.RuntimeMode != domain.AssistantModeWorkspace || s.workspaceTurn == nil || !h.nativeToolTurnActive(ctx, s) {
		return "", errAgentToolForbidden
	}
	release := s.workspaceTurn.lockOperation()
	defer release()
	run, ok := h.repo.RunState(s.workspaceRun())
	if !ok || engine.ConversationWorkspaceToken(s.workspaceTurn.withLease(ctx, run.ID), run.ID) == "" || len(run.ScopedRepositories()) == 0 || run.ExecutionContext.ProjectID != s.ProjectID || !h.mayUseWorkspace(s, run) || s.workspaceTurn.usable() != nil {
		return "", errAgentToolForbidden
	}
	msg, _ := args["message"].(string)
	open, _ := args["openPR"].(bool)
	if strings.TrimSpace(msg) == "" || len([]rune(msg)) > 240 {
		return "", errors.New("请填写简短的提交说明")
	}
	heads, err := h.engine.PushConversationWorkspace(ctx, run.ID, s.UserID, s.User.LoginName, "", msg, "")
	if err != nil {
		return "", err
	}
	if len(heads) == 0 {
		return "", errors.New("当前工作分支没有模块变更")
	}
	links := []string{}
	if open {
		api := &releaseHandlers{deps: h.deps}
		for _, head := range heads {
			r, ok := h.repo.Repository(head.RepositoryID)
			if !ok || r.ProjectID != s.ProjectID || r.Monorepo == nil || !strings.HasPrefix(head.WorkBranch, r.Monorepo.Prefix) || h.repo.CheckRunScope(run) != nil {
				return "", errAgentToolForbidden
			}
			if head.Impact != nil {
				link, err := api.modulePR(ctx, s.UserID, r, head, strings.Split(msg, "\n")[0])
				if err != nil {
					return "", err
				}
				links = append(links, link)
			} else {
				var pr struct {
					URL string `json:"html_url"`
				}
				err := api.githubJSON(ctx, s.UserID, githubSlug(r), "/pulls", gin.H{"head": head.WorkBranch, "base": r.DefaultBranch, "title": strings.Split(msg, "\n")[0]}, &pr)
				if err != nil {
					return "", errors.New("已推送工作分支，创建 PR 失败，请核对已有 PR、分支差异和 GitHub 权限")
				}
				links = append(links, pr.URL)
			}
			s.mu.Lock()
			if s.gitHosts == nil {
				s.gitHosts = map[string]string{}
			}
			s.gitHosts["github.com"] = "github"
			s.mu.Unlock()
		}
	}
	return jsonObject(gin.H{"branches": heads, "pullRequests": links}), nil
}
