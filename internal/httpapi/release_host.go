package httpapi

import (
	"agentflow/internal/domain"
	"agentflow/internal/repo"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"
)

type siteInfo struct {
	Host   string `json:"host"`
	Active string `json:"active"`
}

func siteSlot(p, r, env string) string {
	return fmt.Sprintf("lf-%x", sha256.Sum256([]byte(p+"\x00"+r+"\x00"+env)))[:23]
}

var siteClient = &http.Client{Transport: &http.Transport{DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
	return (&net.Dialer{Timeout: time.Second}).DialContext(ctx, "unix", "/run/loopforge-checkpoints/sites.sock")
}}, Timeout: 12 * time.Minute}

func getSite(ctx context.Context, slot string) (siteInfo, error) {
	var info siteInfo
	ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	req, _ := http.NewRequestWithContext(ctx, "GET", "http://sites/info?slot="+slot, nil)
	resp, err := siteClient.Do(req)
	if err != nil {
		return info, err
	}
	defer resp.Body.Close()
	err = json.NewDecoder(resp.Body).Decode(&info)
	if info.Host == "" {
		return info, errors.New("托管服务不可用")
	}
	return info, err
}
func (h *releaseHandlers) process(ctx context.Context) {
	ticker := time.NewTicker(6 * time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
		scopes, err := h.repo.PendingReleaseScopes()
		if err != nil {
			continue
		}
		for _, pair := range scopes {
			if ctx.Err() != nil {
				return
			}
			h.processRelease(ctx, pair[0], pair[1])
		}
	}
}
func (h *releaseHandlers) processRelease(ctx context.Context, pid, rid string) {
	defer func() {
		if recover() != nil {
			log.Print("release worker interrupted")
		}
	}()
	p, ok := h.repo.Project(pid)
	if !ok || p.ArchivedAt != nil {
		return
	}
	r, ok := h.repo.Repository(rid)
	if !ok || r.ProjectID != pid {
		return
	}
	b, err := h.repo.ReleaseBook(pid, rid)
	if err != nil {
		return
	}
	for k, e := range b.Environments {
		if !e.Hosted {
			continue
		}
		var op *domain.ReleaseOperation
		for i := range b.Operations {
			if b.Operations[i].Environment == k && b.Operations[i].Active() {
				op = &b.Operations[i]
				break
			}
		}
		if op != nil && op.State == "starting" {
			info, err := getSite(ctx, siteSlot(pid, rid, k))
			if err != nil {
				continue
			}
			if info.Active == op.ID || op.Stop && info.Active == "" {
				h.finish(p, r, *op, nil)
				return
			}
			if time.Since(op.Events[len(op.Events)-1].At) > 15*time.Minute {
				h.finish(p, r, *op, errors.New("构建中断，未切换站点"))
				return
			}
			continue
		}
		if e.Close || e.NextSHA != "" {
			if op == nil || op.Requester == 0 {
				h.enqueue(p, r, k, b.Revision)
				return
			}
		}
		if op == nil || op.State != "approved" {
			continue
		}
		err = h.repo.EditReleaseBook(pid, rid, p.OwnerID, b.Revision, func(locked domain.Project, rep domain.Repository, book *domain.ReleaseBook) error {
			o := book.Operation(op.ID)
			if locked.OwnerID != e.Owner || githubSlug(rep) != e.Slug || op.Binding != e.Slug || o.Requester != 0 && !locked.HasWritableMember(o.Requester) || o.Reviewer != 0 && !e.Approver(locked, o.Reviewer) {
				o.Transition("failed", 0, "项目权限或仓库绑定已变更")
				return nil
			}
			o.Transition("starting", 0, "准备源码和容器")
			op = o
			return nil
		})
		if err != nil || op.State != "starting" {
			return
		}
		err = h.runSite(ctx, p, r, *e, *op, *b.Version(op.Tag))
		if err != nil {
			info, readErr := getSite(ctx, siteSlot(pid, rid, k))
			if readErr != nil {
				return
			}
			if info.Active == op.ID || op.Stop && info.Active == "" {
				err = nil
			}
		}
		h.finish(p, r, *op, err)
		return
	}
}

// Only one pending revision per environment. Coalesce bursts of push events,
// revoke stale automated approvals, and keep manual operations untouched.
func (h *releaseHandlers) enqueue(p domain.Project, r domain.Repository, k string, revision int64) {
	err := h.repo.EditReleaseBook(p.ID, r.ID, p.OwnerID, revision, func(p domain.Project, r domain.Repository, b *domain.ReleaseBook) error {
		e := b.Environments[k]
		for i := range b.Operations {
			o := &b.Operations[i]
			if o.Environment == k && o.Active() {
				o.Transition("cancelled", 0, "已收到更新的 GitHub 事件")
			}
		}
		sha := e.NextSHA
		e.NextSHA = ""
		if e.Close {
			e.Close = false
			if e.ActiveID == "" {
				delete(b.Environments, k)
				return nil
			}
			return b.Request(k, e.Current, "关闭 PR 预览", e.Slug, false, true, p, p.OwnerID)
		}
		tag := "git-" + sha
		if b.Version(tag) == nil {
			if err := b.AddVersion(domain.ReleaseVersion{Tag: tag, SHA: sha, Notes: "GitHub · " + e.Branch}, 0); err != nil {
				return err
			}
		}
		if b.Version(tag).SHA != sha || e.Current == tag {
			return nil
		}
		return b.Request(k, tag, "GitHub · "+e.Branch+" · HTTP "+e.Health, e.Slug, false, false, p, 0)
	})
	if err != nil && !errors.Is(err, repo.ErrReleaseStale) {
		log.Print("release queue write failed")
	}
}
func (h *releaseHandlers) finish(p domain.Project, r domain.Repository, op domain.ReleaseOperation, result error) {
	err := h.repo.EditReleaseBook(p.ID, r.ID, p.OwnerID, -1, func(_ domain.Project, _ domain.Repository, b *domain.ReleaseBook) error {
		o := b.Operation(op.ID)
		if o == nil || o.State != "starting" {
			return repo.ErrReleaseStale
		}
		e := b.Environments[op.Environment]
		if result != nil {
			o.Transition("failed", 0, result.Error())
			return nil
		}
		if op.Stop {
			e.Current = ""
			e.ActiveID = ""
			e.Auto = false
			e.NextSHA = ""
			e.Preview = false
			if strings.HasPrefix(op.Environment, "pr-") {
				delete(b.Environments, op.Environment)
			}
			o.Transition("succeeded", 0, "应用已停止，自动部署已关闭")
		} else {
			e.Current = op.Tag
			e.ActiveID = op.ID
			o.Transition("succeeded", 0, "健康检查通过，流量已切换")
		}
		return nil
	})
	if err != nil {
		log.Print("release result pending reconciliation")
	}
}
func (h *releaseHandlers) runSite(ctx context.Context, p domain.Project, r domain.Repository, e domain.ReleaseEnvironment, op domain.ReleaseOperation, v domain.ReleaseVersion) error {
	q := url.Values{"slot": {siteSlot(p.ID, r.ID, op.Environment)}, "id": {op.ID}, "health": {e.Health}, "output": {e.Output}, "root": {e.Root}, "previous": {e.ActiveID}}
	if !op.Stop && r.Monorepo != nil {
		if e.Root != r.Monorepo.Root {
			return errors.New("项目工作目录已更改，请重新保存环境后发布")
		}
		q.Set("mono", "1")
	}
	endpoint := "/stop"
	var body io.Reader
	if !op.Stop {
		endpoint = "/deploy"
		head, err := h.resolve(ctx, p.OwnerID, e.Slug, e.Branch)
		if err != nil {
			return err
		}
		if strings.HasPrefix(op.Environment, "pr-") {
			var pr struct {
				State string
				Head  struct {
					Repo webhookRepo
					SHA  string
				}
			}
			err = h.githubJSON(ctx, p.OwnerID, e.Slug, "/pulls/"+strings.TrimPrefix(op.Environment, "pr-"), nil, &pr)
			if err != nil || pr.State != "open" || pr.Head.SHA != v.SHA || !strings.EqualFold(pr.Head.Repo.Full, e.Slug) {
				return errors.New("预览请求已关闭或提交已更新")
			}
		}
		if op.Requester == 0 && head != v.SHA {
			return errors.New("分支已更新，旧推送未部署")
		}
		if !op.Rollback && !h.containsCommit(ctx, p.OwnerID, e.Slug, v.SHA, head) {
			return errors.New("提交不在配置的分支上")
		}
		resp, err := h.githubRequest(ctx, p.OwnerID, e.Slug, "/tarball/"+v.SHA, nil)
		if err != nil {
			return err
		}
		defer resp.Body.Close()
		body = resp.Body
	}
	req, _ := http.NewRequestWithContext(ctx, "POST", "http://sites"+endpoint+"?"+q.Encode(), body)
	resp, err := siteClient.Do(req)
	if err != nil {
		return errors.New("托管请求中断，请核对站点状态")
	}
	defer resp.Body.Close()
	if resp.StatusCode != 204 {
		msg, _ := io.ReadAll(io.LimitReader(resp.Body, 400))
		return fmt.Errorf("托管失败：%s", strings.TrimSpace(string(msg)))
	}
	return nil
}
