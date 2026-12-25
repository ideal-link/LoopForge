package httpapi

import (
	"agentflow/internal/domain"
	"context"
	"net/url"
	"slices"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
)

type monoTree struct {
	Truncated bool `json:"truncated"`
	Tree      []struct {
		Path string `json:"path"`
		Type string `json:"type"`
		Mode string `json:"mode"`
	} `json:"tree"`
}

// The picker never returns file contents, object URLs or credential material.
// Only show directories and regular manifests present on the chosen branch.
func (t monoTree) choices() ([]string, []string) {
	dirs, files := []string{}, []string{}
	for _, entry := range t.Tree {
		switch {
		case entry.Type == "tree" && domain.ValidMonoPath(entry.Path):
			dirs = append(dirs, entry.Path)
		case entry.Type == "blob" && (entry.Mode == "100644" || entry.Mode == "100755") && domain.ValidMonoRootFile(entry.Path):
			files = append(files, entry.Path)
		}
	}
	slices.Sort(dirs)
	slices.Sort(files)
	return slices.Compact(dirs), slices.Compact(files)
}

// The repository can be a new binding. Use only the caller's own GitHub
// credentials and the GitHub API endpoint, as in the repository selector.
func (h *releaseHandlers) monorepoPaths(c *gin.Context) {
	c.Header("Cache-Control", "private, no-store")
	user, ok := h.requestUser(c.Request, true)
	if !ok || user == nil || user.ID <= 0 {
		releaseFailure(c, 401, "请先登录")
		return
	}
	p, ok := h.repo.Project(c.Param("id"))
	if !ok || p.ArchivedAt != nil || !h.projectReadAllowed(c.Request, p) || (user.ID != p.OwnerID && !h.isPlatformAdmin(c.Request)) {
		releaseFailure(c, 403, "需要项目仓库管理权限")
		return
	}
	raw, branch := c.Query("repo"), strings.TrimSpace(c.Query("branch"))
	slug := githubSlug(domain.Repository{CloneURL: raw})
	if slug == "" || !strings.HasPrefix(raw, "https://github.com/") || len(branch) > 255 || branch == "" || branch == "." || branch == ".." {
		releaseFailure(c, 400, "请先填写 GitHub HTTPS 仓库和默认分支")
		return
	}
	ctx, cancel := context.WithTimeout(c.Request.Context(), 15*time.Second)
	defer cancel()
	var data monoTree
	if err := h.githubJSON(ctx, user.ID, slug, "/git/trees/"+url.PathEscape(branch)+"?recursive=1", nil, &data); err != nil || data.Tree == nil {
		releaseFailure(c, 502, "无法读取仓库目录，请检查当前账号的 GitHub 凭据、仓库和分支，或手动填写路径")
		return
	}
	dirs, files := data.choices()
	c.JSON(200, gin.H{"directories": dirs, "files": files, "truncated": data.Truncated})
}
