package httpapi

import (
	"agentflow/internal/domain"
	"agentflow/internal/repo"
	"crypto/rand"
	"errors"

	"net/http"
	"strings"

	"github.com/gin-gonic/gin"
)

type releaseHandlers struct {
	*deps
	assistant *assistantHandlers
}
type releaseInput struct {
	Action      string                    `json:"action"`
	Revision    int64                     `json:"revision"`
	Environment string                    `json:"environment"`
	Settings    domain.ReleaseEnvironment `json:"settings"`
	Tag         string                    `json:"tag"`
	SHA         string                    `json:"sha"`
	Issues      []string                  `json:"issues"`
	Notes       string                    `json:"notes"`
	Artifact    string                    `json:"artifact"`
	Digest      string                    `json:"digest"`
	ID          string                    `json:"id"`
}

func releaseFailure(c *gin.Context, status int, msg string) { c.JSON(status, gin.H{"error": msg}) }
func (h *releaseHandlers) access(c *gin.Context) (domain.Project, domain.Repository, int64, bool) {
	c.Header("Cache-Control", "private, no-store")
	u, ok := h.requestUser(c.Request, false)
	if !ok || u.ID <= 0 {
		releaseFailure(c, 401, "请先登录")
		return domain.Project{}, domain.Repository{}, 0, false
	}
	p, ok := h.repo.Project(c.Param("id"))
	if !ok || p.ArchivedAt != nil || !h.projectReadAllowed(c.Request, p) {
		releaseFailure(c, 404, "项目不可用")
		return domain.Project{}, domain.Repository{}, 0, false
	}
	r, ok := h.repo.Repository(c.Query("repository"))
	if !ok || r.ProjectID != p.ID {
		releaseFailure(c, 404, "仓库不属于当前项目")
		return domain.Project{}, domain.Repository{}, 0, false
	}
	if c.Request.Method != "GET" && !p.HasWritableMember(u.ID) {
		releaseFailure(c, 403, "仅项目可写成员可操作")
		return domain.Project{}, domain.Repository{}, 0, false
	}
	return p, r, u.ID, true
}
func (h *releaseHandlers) inbox(c *gin.Context) {
	c.Header("Cache-Control", "private, no-store")
	user, ok := h.requestUser(c.Request, false)
	if !ok || user.ID <= 0 {
		releaseFailure(c, 401, "请先登录")
		return
	}
	rows := []gin.H{}
	scopes, err := h.repo.PendingReleaseScopes()
	if err != nil {
		releaseFailure(c, 500, "读取待审批发布单失败")
		return
	}
	for _, pair := range scopes {
		p, ok := h.repo.Project(pair[0])
		if !ok || p.ArchivedAt != nil || !h.projectReadAllowed(c.Request, p) || !p.HasWritableMember(user.ID) {
			continue
		}
		rep, ok := h.repo.Repository(pair[1])
		if !ok || rep.ProjectID != p.ID {
			continue
		}
		b, err := h.repo.ReleaseBook(p.ID, rep.ID)
		if err != nil {
			continue
		}
		for _, op := range b.Operations {
			if op.State == "pending" && op.Requester != user.ID && b.Environments[op.Environment].Approver(p, user.ID) {
				rows = append(rows, gin.H{"project": p.Name, "projectId": p.ID, "repositoryId": rep.ID, "repository": rep.Name, "environment": b.Environments[op.Environment].Name, "tag": op.Tag, "stop": op.Stop, "rollback": op.Rollback, "id": op.ID, "actor": op.Requester})
			}
		}
	}
	c.JSON(200, rows)
}
func (h *releaseHandlers) releases(c *gin.Context) {
	p, r, actor, ok := h.access(c)
	if !ok {
		return
	}
	book, err := h.repo.ReleaseBook(p.ID, r.ID)
	if err != nil {
		releaseFailure(c, 500, "无法读取发布记录")
		return
	}
	slug := githubSlug(r)
	issues, err := h.repo.ReleaseIssues(p.ID, r.ID)
	if err != nil {
		releaseFailure(c, 500, "无法读取需求")
		return
	}
	if c.Request.Method == "GET" {
		permissions := map[string]bool{}
		sites := map[string]siteInfo{}
		hasHook := book.Hook != "" && book.HookOwner == p.OwnerID && book.HookSlug == slug
		book.Hook = ""
		for k, e := range book.Environments {
			permissions[k] = e.Approver(p, actor)
			sites[k], _ = getSite(c.Request.Context(), siteSlot(p.ID, r.ID, k))
		}
		for i := range book.Operations {
			book.Operations[i].Binding = ""
		}
		c.JSON(200, gin.H{"book": book, "issues": issues, "canApprove": permissions, "sites": sites, "moduleGate": hasHook && book.ModuleGate != "" && book.ModuleGate == r.ModuleRevision(), "hook": hasHook, "slug": slug, "owner": actor == p.OwnerID, "manager": domain.ReleaseManager(p, actor), "writer": p.HasWritableMember(actor)})
		return
	}
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 128<<10)
	var in releaseInput
	if !decode(c, &in) {
		return
	}
	if in.Revision < 0 || book.Revision != in.Revision {
		releaseFailure(c, 409, repo.ErrReleaseStale.Error())
		return
	}
	if in.Action == "recheck" {
		if actor != p.OwnerID || r.Monorepo == nil || len(r.Monorepo.Modules) == 0 {
			releaseFailure(c, 403, "仅项目所有者可核验")
			return
		}
		hook := ""
		if book.ModuleGate == r.ModuleRevision() && book.HookOwner == actor && book.HookSlug == slug {
			hook = book.Hook
		}
		if err := h.refreshModules(c.Request.Context(), p, r, actor, in.ID, hook); err != nil {
			releaseFailure(c, 409, err.Error())
			return
		}
		c.JSON(200, gin.H{"ok": true})
		return
	}
	in.Notes = redactSecretValues(strings.TrimSpace(in.Notes))
	if in.Action == "inspect" || in.Action == "ai" || in.Action == "tag" {
		h.sourceAction(c, p, r, actor, in, book, issues)
		return
	}
	var secret, sealed string
	if in.Action == "rotate" {
		if actor != p.OwnerID || slug == "" {
			releaseFailure(c, 403, "仅所有者可生成 GitHub Webhook 密钥")
			return
		}
		secret = rand.Text() + rand.Text()
		sealed, err = h.repo.SealHook(p.ID, r.ID, secret)
		if err != nil {
			releaseFailure(c, 503, "平台凭证密钥不可用")
			return
		}
	}
	if in.Action == "configure" && in.Settings.Hosted {
		if slug == "" {
			releaseFailure(c, 400, "需要 GitHub 仓库")
			return
		}
		if _, err := getSite(c.Request.Context(), siteSlot(p.ID, r.ID, in.Environment)); err != nil {
			releaseFailure(c, 503, "托管服务不可用")
			return
		}
		if r.Monorepo != nil {
			in.Settings.Root = r.Monorepo.Root
		}
		in.Settings.Slug = slug
		in.Settings.URL = ""
	}
	err = h.repo.EditReleaseBook(p.ID, r.ID, actor, in.Revision, func(locked domain.Project, current domain.Repository, b *domain.ReleaseBook) error {
		if current.CloneURL != r.CloneURL {
			return repo.ErrReleaseStale
		}
		switch in.Action {
		case "module-on", "module-off":
			if locked.OwnerID != actor {
				return repo.ErrReleaseAccess
			}
			b.ModuleGate = ""
			if in.Action == "module-on" {
				if b.Hook == "" || b.HookOwner != actor || b.HookSlug != slug || current.Monorepo == nil || len(current.Monorepo.Modules) == 0 || !current.Monorepo.Same(r.Monorepo) {
					return errors.New("请先配置模块及当前所有者的 Webhook 密钥")
				}
				b.ModuleGate = current.ModuleRevision()
			}
			return nil
		case "rotate":
			if locked.OwnerID != actor {
				return repo.ErrReleaseAccess
			}
			b.Hook = sealed
			b.HookOwner = actor
			b.HookSlug = slug
			return nil
		case "configure":
			if in.Settings.Auto && (b.Hook == "" || b.HookOwner != locked.OwnerID || b.HookSlug != slug) {
				return errors.New("请先生成 Webhook 密钥")
			}
			if in.Environment == "dev" && !in.Settings.Preview {
				for k, e := range b.Environments {
					if strings.HasPrefix(k, "pr-") {
						e.Close = true
						e.NextSHA = ""
					}
				}
			}
			return b.Configure(in.Environment, in.Settings, locked, actor)
		case "create":
			if strings.HasPrefix(strings.ToLower(strings.TrimSpace(in.Tag)), "git-") {
				return errors.New("该前缀保留给自动部署")
			}
			selected, err := releaseSelection(issues, in.Issues)
			if err != nil {
				return err
			}
			v := domain.ReleaseVersion{Tag: strings.TrimSpace(in.Tag), SHA: strings.ToLower(strings.TrimSpace(in.SHA)), Notes: in.Notes, Issues: selected, Artifact: strings.TrimSpace(in.Artifact), Digest: strings.ToLower(strings.TrimSpace(in.Digest))}
			return b.AddVersion(v, actor)
		case "deploy", "rollback", "stop":
			e := b.Environments[in.Environment]
			if e == nil || strings.HasPrefix(in.Environment, "pr-") && in.Action != "stop" {
				return repo.ErrReleaseAccess
			}
			if e.Hosted && (e.Owner != locked.OwnerID || e.Slug != slug || !domain.ReleaseManager(locked, actor) && !e.Protected) {
				return errors.New("请由项目管理者核对托管配置并发起部署")
			}
			return b.Request(in.Environment, in.Tag, in.Notes, slug, in.Action == "rollback", in.Action == "stop", locked, actor)
		case "approved", "rejected", "cancelled", "failed", "succeeded":
			return b.Decide(locked, actor, in.ID, in.Action, in.Notes)
		}
		return errors.New("不支持的操作")
	})
	if err != nil {
		releaseWriteError(c, err)
		return
	}
	c.JSON(200, gin.H{"ok": true, "secret": secret})
}
func releaseSelection(issues []domain.ReleaseIssue, ids []string) ([]domain.ReleaseIssue, error) {
	selected := []domain.ReleaseIssue{}
	wanted := map[string]bool{}
	for _, id := range ids {
		wanted[id] = true
	}
	for _, item := range issues {
		if wanted[item.ID] {
			selected = append(selected, item)
		}
	}
	if len(selected) != len(ids) {
		return nil, errors.New("请选择本仓库已完成且不重复的需求")
	}
	return selected, nil
}
func releaseWriteError(c *gin.Context, err error) {
	if errors.Is(err, repo.ErrReleaseAccess) {
		releaseFailure(c, 403, err.Error())
		return
	}
	if errors.Is(err, repo.ErrReleaseStale) {
		releaseFailure(c, 409, err.Error())
		return
	}
	var input *repo.ReleaseInputError
	if errors.As(err, &input) {
		releaseFailure(c, 400, err.Error())
		return
	}
	releaseFailure(c, 500, "保存发布记录失败")
}
