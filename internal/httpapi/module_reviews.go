package httpapi

import (
	"agentflow/internal/domain"
	"agentflow/internal/repo"
	"context"
	"errors"
	"fmt"
	"github.com/gin-gonic/gin"
	"hash/fnv"
	"net/url"
	"slices"
	"strings"
	"sync"
	"time"
)

const moduleStatus = "LoopForge/modules"

var errNoModulePull = errors.New("未找到对应 PR")

type modulePull struct {
	Number int
	State  string
	User   struct{ Login string }
	Head   struct {
		Ref, SHA string
		Repo     webhookRepo
	}
	Base struct {
		Ref  string
		Repo webhookRepo
	}
	Files int `json:"changed_files"`
}

func (p modulePull) matches(r domain.Repository, branch, sha string) bool {
	slug := githubSlug(r)
	return slug != "" && p.User.Login != "" && p.Number > 0 && p.State == "open" && strings.EqualFold(p.Head.Repo.Full, slug) && strings.EqualFold(p.Base.Repo.Full, slug) && p.Base.Ref == r.DefaultBranch && p.Head.Ref == branch && p.Head.SHA == sha && commitSHA.MatchString(sha)
}

func (h *releaseHandlers) openModulePull(ctx context.Context, actor int64, r domain.Repository, branch string) (modulePull, error) {
	slug := githubSlug(r)
	q := url.Values{"head": {strings.Split(slug, "/")[0] + ":" + branch}, "base": {r.DefaultBranch}, "state": {"open"}}
	var prs []modulePull
	if err := h.githubJSON(ctx, actor, slug, "/pulls?"+q.Encode(), nil, &prs); err != nil {
		return modulePull{}, err
	}
	if len(prs) == 0 {
		return modulePull{}, errNoModulePull
	}
	if len(prs) != 1 {
		return modulePull{}, errors.New("没有唯一匹配的开放 PR")
	}
	return prs[0], nil
}

// A retry after a partial delivery reuses the same PR, including after a
// failed reviewer request. Never ask the PR author to approve their own work.
func (h *releaseHandlers) modulePR(ctx context.Context, actor int64, r domain.Repository, head domain.RunnerWorkBranchHead, title string) (string, error) {
	slug := githubSlug(r)
	pr, err := h.openModulePull(ctx, actor, r, head.WorkBranch)
	if err != nil && !errors.Is(err, errNoModulePull) {
		return "", fmt.Errorf("已推送工作分支，查询 PR 失败：%w", err)
	}
	if err != nil {
		body := "变更模块：" + strings.Join(head.Impact.Changed, "、") + "\n\n影响范围：" + strings.Join(head.Impact.Affected, "、")
		if len(head.Impact.Checks) > 0 {
			body += "\n\n回归检查：" + strings.Join(head.Impact.Checks, "、")
		}
		if err = h.githubJSON(ctx, actor, slug, "/pulls", gin.H{"head": head.WorkBranch, "base": r.DefaultBranch, "title": title, "body": body}, &pr); err != nil {
			return "", errors.New("分支已推送，无法创建或查询 PR，请核对 GitHub 权限和分支差异")
		}
	}
	if !pr.matches(r, head.WorkBranch, head.Head) {
		return "", errors.New("PR 的仓库、分支或提交与本次推送不匹配")
	}
	link := fmt.Sprintf("https://github.com/%s/pull/%d", slug, pr.Number)
	err = h.repo.EditReleaseBook(r.ProjectID, r.ID, actor, -1, func(_ domain.Project, current domain.Repository, b *domain.ReleaseBook) error {
		for i, x := range b.Changes {
			if x.Branch == head.WorkBranch && x.SHA == head.Head && x.Policy == current.ModuleRevision() {
				b.Changes[i].PR = pr.Number
				if x.Detail == "等待关联 GitHub PR" {
					b.Changes[i].Detail = "等待 GitHub 回调或手动核验"
				}
				return nil
			}
		}
		return repo.ErrReleaseStale
	})
	if err != nil {
		return "", fmt.Errorf("%s 已创建，关联失败，请在发布中心重新核验", link)
	}
	if b, e := h.repo.ReleaseBook(r.ProjectID, r.ID); e == nil && b.ModuleGate == r.ModuleRevision() && b.Hook != "" {
		if p, ok := h.repo.Project(r.ProjectID); ok && p.OwnerID == b.HookOwner && p.ArchivedAt == nil {
			h.scheduleModuleCheck(p, r, head.Head, b.Hook)
		}
	}
	var users []string
	for _, group := range head.Impact.Reviews {
		found := false
		for _, owner := range group.Owners {
			if !strings.EqualFold(pr.User.Login, owner) {
				found = true
				if !slices.Contains(users, owner) {
					users = append(users, owner)
				}
			}
		}
		if !found {
			return "", fmt.Errorf("%s 的模块 %s 缺少作者以外的审核人", link, group.Module)
		}
	}
	if len(users) > 0 {
		var result struct{ Number int }
		if err := h.githubJSON(ctx, actor, slug, fmt.Sprintf("/pulls/%d/requested_reviewers", pr.Number), gin.H{"reviewers": users}, &result); err != nil || result.Number != pr.Number {
			return "", fmt.Errorf("%s 已关联，邀请模块负责人失败，请检查 GitHub 仓库协作者及凭据权限", link)
		}
	}
	return link, nil
}

type moduleReview struct {
	State  string
	User   struct{ Login string }
	Commit string `json:"commit_id"`
}
type moduleCheck struct {
	Name, Status, Conclusion string
	SHA                      string `json:"head_sha"`
	App                      struct{ Slug string }
}

func assessModules(x domain.ModuleChange, author string, reviews []moduleReview, checks []moduleCheck) (string, string) {
	latest := map[string]string{}
	for _, rv := range reviews {
		if rv.Commit != x.SHA || strings.EqualFold(rv.User.Login, author) {
			continue
		}
		switch rv.State {
		case "APPROVED", "DISMISSED", "CHANGES_REQUESTED":
			latest[strings.ToLower(rv.User.Login)] = rv.State
		}
	}
	var pending []string
	for _, g := range x.Reviews {
		approved := false
		for _, owner := range g.Owners {
			if latest[owner] == "CHANGES_REQUESTED" {
				return "failure", g.Module + " 负责人要求修改"
			}
			if latest[owner] == "APPROVED" {
				approved = true
			}
		}
		if !approved {
			pending = append(pending, g.Module+" 审核")
		}
	}
	for _, name := range x.Checks {
		count := 0
		for _, c := range checks {
			if c.App.Slug != "github-actions" || c.SHA != x.SHA || c.Name != name {
				continue
			}
			if c.Status != "completed" {
				pending = append(pending, name)
				continue
			}
			if c.Conclusion != "success" {
				return "failure", name + " 未通过"
			}
			count++
		}
		if count > 1 {
			return "failure", name + " 检查名称重复"
		}
		if count == 0 && !slices.Contains(pending, name) {
			pending = append(pending, name)
		}
	}
	if len(pending) > 0 {
		return "pending", "等待 " + strings.Join(pending, "、")
	}
	return "success", "当前提交符合模块审核和回归规则"
}

func (h *releaseHandlers) evaluateModules(ctx context.Context, actor int64, r domain.Repository, x *domain.ModuleChange) error {
	slug := githubSlug(r)
	if x.Policy != r.ModuleRevision() || r.Monorepo == nil {
		return errors.New("模块规则已变化，请新建任务")
	}
	if x.PR == 0 {
		pr, err := h.openModulePull(ctx, actor, r, x.Branch)
		if err != nil || !pr.matches(r, x.Branch, x.SHA) {
			return errors.New("请先为本次提交创建 PR")
		}
		x.PR = pr.Number
	}
	path := fmt.Sprintf("/pulls/%d", x.PR)
	var pr modulePull
	if h.githubJSON(ctx, actor, slug, path, nil, &pr) != nil || !pr.matches(r, x.Branch, x.SHA) || pr.Number != x.PR || pr.User.Login == "" {
		return errors.New("请核对 PR 状态、来源仓库、分支和提交")
	}

	if pr.Files <= 0 || pr.Files > 3000 {
		return errors.New("PR 文件列表为空或超出可核验范围")
	}
	// Re-evaluate both sides of moves against the actual GitHub diff. Never
	// silently drop a locally required review when the base branch advances.
	var names []string
	for n := 0; n < pr.Files; n += 100 {
		var page []comparisonFile
		if h.githubJSON(ctx, actor, slug, fmt.Sprintf("%s/files?per_page=100&page=%d", path, n/100+1), nil, &page) != nil || len(page) != min(100, pr.Files-n) {
			return errors.New("GitHub PR 文件清单不完整")
		}
		for _, f := range page {
			names = append(names, f.Filename)
			if f.Previous != "" {
				names = append(names, f.Previous)
			}
		}
	}
	impact, err := r.Monorepo.Impact(names)
	if err != nil || !slices.Equal(impact.Changed, x.Changed) {
		return errors.New("PR 变更模块与平台核验结果不符，请重新提交")
	}
	var reviews []moduleReview
	if len(x.Reviews) > 0 {
		for page := 1; page <= 10; page++ {
			var list []moduleReview
			if h.githubJSON(ctx, actor, slug, fmt.Sprintf("%s/reviews?per_page=100&page=%d", path, page), nil, &list) != nil {
				return errors.New("读取 GitHub 审核失败")
			}
			reviews = append(reviews, list...)
			if len(list) < 100 {
				break
			}
			if page == 10 {
				return errors.New("审核记录过多，请拆分 PR")
			}
		}
	}
	var result struct {
		Total int           `json:"total_count"`
		Runs  []moduleCheck `json:"check_runs"`
	}
	if len(x.Checks) > 0 {
		if h.githubJSON(ctx, actor, slug, "/commits/"+x.SHA+"/check-runs?filter=latest&per_page=100", nil, &result) != nil || result.Total != len(result.Runs) {
			return errors.New("GitHub 回归检查读取失败或不完整")
		}
	}
	x.State, x.Detail = assessModules(*x, pr.User.Login, reviews, result.Runs)
	return nil
}

// Serialize overlapping review and CI callbacks on the same platform instance.
var moduleLocks [32]sync.Mutex
var moduleWakeups sync.Map

// Many check runs can finish together. Batch callbacks for the same commit
// and always read the final review state from GitHub.
func (h *releaseHandlers) scheduleModuleCheck(p domain.Project, r domain.Repository, sha, hook string) {
	key := r.ID + "/" + sha
	if _, pending := moduleWakeups.LoadOrStore(key, true); pending {
		return
	}
	time.AfterFunc(1200*time.Millisecond, func() {
		moduleWakeups.Delete(key)
		fresh, err := h.repo.ReleaseBook(p.ID, r.ID)
		if err != nil || fresh.Hook == "" || fresh.Hook != hook || fresh.HookOwner != p.OwnerID || fresh.HookSlug != githubSlug(r) || fresh.ModuleGate != r.ModuleRevision() {
			return
		}
		_ = h.refreshModules(context.Background(), p, r, p.OwnerID, sha, hook)
	})
}

func (h *releaseHandlers) refreshModules(ctx context.Context, p domain.Project, r domain.Repository, actor int64, sha string, hook string) error {
	if actor != p.OwnerID || p.ID != r.ProjectID || r.Monorepo == nil || len(r.Monorepo.Modules) == 0 {
		return repo.ErrReleaseAccess
	}
	key := fnv.New32a()
	key.Write([]byte(sha))
	lock := &moduleLocks[key.Sum32()%32]
	lock.Lock()
	defer lock.Unlock()
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	b, err := h.repo.ReleaseBook(p.ID, r.ID)
	if err != nil {
		return err
	}
	for _, x := range b.Changes {
		if sha != x.SHA || !commitSHA.MatchString(sha) {
			continue
		}
		failure := h.evaluateModules(ctx, actor, r, &x)
		if failure != nil {
			x.State = "failure"
			x.Detail = failure.Error()
		}

		current, ok := h.repo.Repository(r.ID)
		live, exists := h.repo.Project(p.ID)
		if !ok || !exists || live.ArchivedAt != nil || live.OwnerID != actor || current.ProjectID != p.ID || current.ModuleRevision() != r.ModuleRevision() {
			return repo.ErrReleaseStale
		}
		// Only opt-in owners with an active signed integration publish commit statuses.
		if hook != "" && x.Policy == r.ModuleRevision() {
			fresh, e := h.repo.ReleaseBook(p.ID, r.ID)
			if e != nil || fresh.ModuleGate != r.ModuleRevision() || fresh.Hook != hook || fresh.HookOwner != actor || fresh.HookSlug != githubSlug(r) {
				return repo.ErrReleaseAccess
			}
			desc := map[string]string{"success": "Module checks passed", "pending": "Waiting for module owners or CI", "failure": "Module checks blocked"}[x.State]
			var result struct{ State string }
			if h.githubJSON(ctx, actor, githubSlug(r), "/statuses/"+sha, gin.H{"context": moduleStatus, "state": x.State, "description": desc}, &result) != nil || result.State != x.State {
				x.State = "failure"
				x.Detail = "无法回写 GitHub，请检查提交状态写入权限并重新核验"
				failure = errors.New(x.Detail)
			}
		}
		err = h.repo.EditReleaseBook(p.ID, r.ID, actor, -1, func(locked domain.Project, binding domain.Repository, book *domain.ReleaseBook) error {
			if locked.OwnerID != actor || binding.ModuleRevision() != r.ModuleRevision() {
				return repo.ErrReleaseStale
			}
			for i, old := range book.Changes {
				if old.SHA == sha && old.Branch == x.Branch {
					if old.PR != 0 && x.PR != old.PR {
						return repo.ErrReleaseStale
					}
					book.Changes[i] = x
					return nil
				}
			}
			return repo.ErrReleaseStale
		})
		if err != nil {
			return err
		}
		return failure
	}
	return repo.ErrReleaseStale
}

// A signed delivery only wakes evaluation. Trust the fresh GitHub responses,
// never approvals or CI conclusions supplied in the webhook body.
func (h *releaseHandlers) moduleHook(p domain.Project, r domain.Repository, b domain.ReleaseBook, kind string, ev releaseWebhook) {
	var sha string
	switch kind {
	case "pull_request", "pull_request_review":
		if ev.Action == "closed" || !strings.EqualFold(ev.PR.Head.Repo.Full, githubSlug(r)) || ev.PR.Base.Ref != r.DefaultBranch {
			return
		}
		sha = ev.PR.Head.SHA
	case "check_run":
		sha = ev.Check.SHA
	case "workflow_run":
		sha = ev.Workflow.SHA
	default:
		return
	}
	for _, x := range b.Changes {
		if x.SHA != sha || x.Policy != b.ModuleGate || !commitSHA.MatchString(sha) {
			continue
		}
		if (kind == "pull_request" || kind == "pull_request_review") && ev.PR.Head.Ref != x.Branch {
			continue
		}
		if (kind == "check_run" || kind == "workflow_run") && (x.PR == 0 || len(x.Checks) == 0) {
			return
		}
		h.scheduleModuleCheck(p, r, sha, b.Hook)
		return
	}
}
