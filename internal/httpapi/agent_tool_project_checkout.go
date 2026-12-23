package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"agentflow/internal/domain"
	"agentflow/internal/engine"
	"agentflow/internal/gitwork"
	"agentflow/internal/runtime"
)

const projectCheckoutTool = "workbench_project_checkout"

func projectCheckoutDescriptor() agentToolDescriptor {
	return agentToolDescriptor{Name: projectCheckoutTool, Kind: "project-checkout",
		Description: "项目代码首次检出。按本轮发言人权限从远端更新项目缓存，将指定分支最新版本浅克隆到当前工作区独立目录。只支持本项目登记的 GitHub、GitLab.com、Gitee 公共服务 HTTPS 地址（含私有库）。先检查已有目录，不覆盖、不推送。",
		InputSchema: json.RawMessage(`{"type":"object","properties":{"repositoryId":{"type":"string"},"branch":{"type":"string","maxLength":255},"directory":{"type":"string","maxLength":128}},"required":["repositoryId"],"additionalProperties":false}`)}
}

func canOfferProjectCheckout(s *AgentToolSession) bool {
	return projectCheckoutSupported && runtime.RepositoryCacheRoot() != "" &&
		s.Mode == AgentToolAssistant && !s.ExecMode.ReadOnly && s.RuntimeMode == domain.AssistantModeWorkspace &&
		s.ExecutionRunnerID == "" && s.ProjectID != "" && s.UserID > 0 && s.User.ID == s.UserID &&
		s.canOpenConversationWorkspace() && s.workspaceRun() != "" && s.workspaceTurn != nil
}

var checkoutDirectory = regexp.MustCompile(`^[a-zA-Z0-9_][a-zA-Z0-9._-]{0,127}$`)

func checkoutSource(r domain.Repository, args map[string]any) (remote, host, branch, name string, err error) {
	for k, v := range args {
		if _, ok := v.(string); !ok || (k != "repositoryId" && k != "directory" && k != "branch") {
			err = errAgentToolForbidden
			return
		}
	}
	remote, name, err = gitwork.GitHTTPRepositoryURL(r.CloneURL)
	host, _ = gitwork.HTTPSRemoteHost(remote)
	if err != nil || (host != "github.com" && host != "gitlab.com" && host != "gitee.com") {
		err = errors.New("该地址不支持项目缓存，未连接远端，请在工作区按原地址使用 git clone")
		return
	}
	if dir, _ := args["directory"].(string); dir != "" {
		name = dir
	}
	if !checkoutDirectory.MatchString(name) || strings.HasSuffix(name, ".") {
		err = errors.New("请指定工作区根目录下的单个新目录名，只用字母、数字、点、下划线和连字符")
		return
	}
	branch, _ = args["branch"].(string)
	if branch == "" {
		branch = strings.TrimSpace(r.DefaultBranch)
	}
	if branch == "" {
		err = errors.New("请指定要检出的分支")
	}
	return
}

func (h *agentToolGateway) checkoutProject(ctx context.Context, s *AgentToolSession, args map[string]any) (string, error) {
	if !canOfferProjectCheckout(s) || h.deps == nil || h.engine == nil || h.repo == nil {
		return "", errAgentToolForbidden
	}
	release := s.workspaceTurn.lockOperation()
	defer release()
	runID := s.workspaceRun()
	id, _ := args["repositoryId"].(string)
	if id == "" || engine.ConversationWorkspaceToken(s.workspaceTurn.withLease(ctx, runID), runID) == "" {
		return "", errAgentToolForbidden
	}
	// Limit host-side work to the ordinary chat's leased local workspace.
	// Recheck access and target after network I/O before publishing anything.
	resolve := func() (domain.Repository, string, bool) {
		if !h.nativeToolTurnActive(ctx, s) || s.workspaceTurn.usable() != nil || s.workspaceRun() != runID {
			return domain.Repository{}, "", false
		}
		project, ok := h.repo.Project(s.ProjectID)
		if !ok || project.ArchivedAt != nil || !project.HasMember(s.UserID) {
			return domain.Repository{}, "", false
		}
		r, ok := h.repo.Repository(id)
		if !ok || r.ProjectID != s.ProjectID {
			return domain.Repository{}, "", false
		}
		run, ok := h.repo.RunState(runID)
		if !ok || !run.IsWorkspace() || !h.mayUseWorkspace(s, run) {
			return domain.Repository{}, "", false
		}
		root, why := h.engine.LocalRunWorkspace(run)
		return r, root, root != "" && why == ""
	}
	r, root, ok := resolve()
	if !ok {
		return "", errAgentToolForbidden
	}
	remote, host, branch, name, err := checkoutSource(r, args)
	if err != nil {
		return "", err
	}
	dest := filepath.Join(root, name)
	if _, err := os.Lstat(dest); !os.IsNotExist(err) {
		return "", errors.New("目标已存在或不可访问，未修改任何文件，请检查已有检出")
	}
	guard := ""
	if s.agy {
		path := os.Getenv("LOOPFORGE_AGY_DOCKER_GUARD")
		if path == "" {
			return "", errors.New("无可用的 AGY 缓存网络保护，未连接远端，请在工作区使用 git clone")
		}
		guard = path + "-shell"
	}
	stage, err := os.MkdirTemp(filepath.Dir(root), ".project-checkout-")
	if err != nil {
		return "", errors.New("无法创建独立检出目录")
	}
	defer os.RemoveAll(stage)
	params, _ := json.Marshal(map[string]string{"host": host, "protocol": "https", "caller": "git"})
	cred := h.gitCredential(ctx, s, params)
	if cred.Password != "" {
		ctx = gitwork.WithHTTPCredentials(ctx, map[string]gitwork.HTTPCredential{host: {Username: cred.Username, Token: cred.Password}})
	}
	if err := gitwork.CloneProjectBranch(ctx, runtime.RepositoryCacheRoot(), s.ProjectID, id, remote, branch, stage, guard); err != nil {
		return "", projectCloneError(err)
	}
	current, workspace, ok := resolve()
	if !ok || current.CloneURL != r.CloneURL || workspace != root {
		return "", errAgentToolForbidden
	}
	if err := publishProjectCheckout(stage, dest); err != nil {
		return "", errors.New("无法放入工作区，已有文件未覆盖，请检查目标目录")
	}
	return jsonObject(map[string]any{"directory": name, "repositoryId": id, "branch": branch, "shallow": true, "origin": remote}), nil
}

// Only surface fixed messages. Git errors can contain remote-controlled text.
func projectCloneError(err error) error {
	text := strings.ToLower(err.Error())
	reason := "请检查远端连接与分支"
	switch {
	case strings.Contains(text, "invalid project branch"), strings.Contains(text, "couldn't find remote ref"):
		reason = "请检查分支名称"
	case strings.Contains(text, "authenticat"), strings.Contains(text, "username"), strings.Contains(text, "403"), strings.Contains(text, "not found"):
		reason = "请检查仓库地址及本轮发言人的 Git 凭据和读取权限"
	case strings.Contains(text, "no space left"):
		reason = "磁盘空间不足"
	case strings.Contains(text, "timeout"), strings.Contains(text, "deadline"):
		reason = "等待远端超时"
	}
	return fmt.Errorf("项目仓库同步失败，%s。未使用旧缓存，本轮不要重试该主机", reason)
}
