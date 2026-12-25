package engine

import (
	"agentflow/internal/domain"
	"agentflow/internal/runtime"
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"strings"
)

func (e *Engine) scopeRepositories(ec domain.TelemetryContext, ctxs []domain.RepositoryContext) ([]domain.RepositoryContext, error) {
	live, err := e.repo.ScopedRepositories(ec.ProjectID)
	if err != nil {
		return nil, err
	}
	if len(live) == 0 {
		for i := range ctxs {
			if def, ok := e.repo.Repository(ctxs[i].RepositoryID); ok && def.Monorepo != nil {
				return nil, errors.New("受限仓库必须在绑定项目中使用")
			}
			ctxs[i].Monorepo = nil
		}
		return ctxs, nil
	}
	if ec.ExecutionRunnerID != "" || ec.ExecutionMode == domain.ExecutionModeRunner || ec.ExecutionPool == domain.ExecutionPoolProjectAuto {
		return nil, errors.New("目录限制需要平台本机 Docker 执行环境，请选择云端执行")
	}
	if len(ctxs) == 0 {
		for _, v := range live {
			ctxs = append(ctxs, domain.RepositoryContext{RepositoryID: v.ID})
		}
	}
	for i := range ctxs {
		rc := &ctxs[i]
		var v domain.Repository
		for _, def := range live {
			if def.ID == rc.RepositoryID {
				v = def
				break
			}
		}
		if v.Monorepo == nil {
			return nil, errors.New("该项目已开启目录限制，请为任务选用的仓库配置可写目录")
		}
		if rc.AlignOnly || rc.RequireExistingWorkBranch {
			return nil, errors.New("目录限制模式需要从默认分支创建独立工作分支")
		}
		if rc.BaseBranch != "" && rc.BaseBranch != v.DefaultBranch {
			return nil, fmt.Errorf("受限仓库只能从默认分支 %s 创建工作区", v.DefaultBranch)
		}
		rc.Name = v.Name
		rc.Provider = v.Provider
		rc.Monorepo = v.Monorepo
		rc.CloneURL = v.CloneURL
		rc.WebURL = v.WebURL
		rc.LocalPath = ""
		rc.GongfengProjectID = v.GongfengProjectID
		rc.DefaultBranch = v.DefaultBranch
		rc.BaseBranch = v.DefaultBranch
		rc.IntegrateBranch = ""
		if len(v.Monorepo.Modules) > 0 && len(v.Monorepo.Write) == 0 && len(v.Monorepo.Files) == 0 {
			rc.ReadOnly = true
		}
		if rc.ReadOnly {
			rc.WorkBranch = ""
		} else if ec.WorkspaceRunID == "" {
			rc.WorkBranch = v.Monorepo.Prefix + strings.ToLower(rand.Text()[:16])
			rc.CreateNewWorkBranch = true
		}
	}
	if ec.WorkspaceRunID == "" {
		domain.AssignRepositoryDirs(ctxs)
	} else {
		parent, ok := e.repo.RunState(ec.WorkspaceRunID)
		if !ok || parent.ExecutionContext.ProjectID != ec.ProjectID || e.repo.CheckRunScope(parent) != nil {
			return nil, errors.New("共享工作区的目录权限不匹配")
		}
		if len(ctxs) != len(parent.RepositoryContexts()) {
			return nil, errors.New("受限工作区只能共享完全相同的仓库集合")
		}
		for i, old := range parent.RepositoryContexts() {
			if old.RepositoryID != ctxs[i].RepositoryID || old.ReadOnly != ctxs[i].ReadOnly {
				return nil, errors.New("共享仓库权限不匹配")
			}
			ctxs[i] = old
		}
	}
	return ctxs, nil
}

// Host-only checkout credentials. Never attach these to commands in the sandbox.
func (e *Engine) checkoutCredentials(ctx context.Context, run domain.Run, creds runtime.RunCredentials) runtime.RunCredentials {
	if len(run.ScopedRepositories()) > 0 {
		creds.GitHTTPCredentials = e.repo.GitHTTPCredentialSecrets(ctx, run.ExecutionContext.ResponsibleUserID)
	}
	return creds
}
