package httpapi

import (
	"context"
	"github.com/gin-gonic/gin"
	"net/http"
	"os"
	"strconv"
	"strings"
)

func platformOwnerID() int64 {
	id, err := strconv.ParseInt(strings.TrimSpace(os.Getenv("LOOPFORGE_PLATFORM_OWNER_ID")), 10, 64)
	if err != nil || id <= 0 {
		return 0
	}
	return id
}

func (d deps) isPlatformOwner(r *http.Request) bool {
	id := platformOwnerID()
	if id == 0 {
		return false
	}
	u, ok := d.requestUser(r, true)
	return ok && u.ID == id && d.isPlatformAdmin(r)
}

type hiddenProjectsKey struct{}

func hiddenProjects(r *http.Request) map[string]int64 {
	ids, _ := r.Context().Value(hiddenProjectsKey{}).(map[string]int64)
	return ids
}
func hiddenProject(r *http.Request, id string) bool {
	_, hidden := hiddenProjects(r)[strings.ToLower(strings.TrimSpace(id))]
	return hidden
}
func allowPrivateProjects(c *gin.Context, ids ...string) bool {
	for _, id := range ids {
		if hiddenProject(c.Request, id) {
			c.AbortWithStatusJSON(404, gin.H{"error": "资源不存在"})
			return false
		}
	}
	return true
}
func withoutPrivate[T any](r *http.Request, items []T, project func(T) string) []T {
	if len(hiddenProjects(r)) == 0 {
		return items
	}
	out := make([]T, 0, len(items))
	for _, v := range items {
		if !hiddenProject(r, project(v)) {
			out = append(out, v)
		}
	}
	return out
}

// Resolve resource IDs before handlers that allow administrators to bypass membership.
func (d deps) resourceProject(kind, id string) string {
	id = strings.TrimSpace(id)
	if id == "" {
		return ""
	}
	switch kind {
	case "mcp-servers":
		v, _ := d.repo.MCPServer(id)
		return v.ProjectID
	case "projects":
		return id
	case "agents":
		v, _ := d.repo.Agent(id)
		return v.ProjectID
	case "workflows":
		v, _ := d.repo.Workflow(id)
		return v.ProjectID
	case "repositories":
		v, _ := d.repo.Repository(id)
		return v.ProjectID
	case "issues":
		v, _ := d.repo.Issue(id)
		return v.ProjectID
	case "tasks":
		v, _ := d.repo.Task(id)
		return d.resourceProject("issues", v.IssueID)
	case "rooms", "spaces":
		v, _ := d.repo.Room(id)
		return v.ProjectID
	default:
		p, _, _ := d.assetOwner(kind, id)
		return p
	}
}

func (d deps) privateProjectGuard() gin.HandlerFunc {
	return func(c *gin.Context) {
		path := c.FullPath()
		if !strings.HasPrefix(path, "/api/") || strings.HasPrefix(path, "/api/auth/") || path == "/api/health" {
			return
		}
		ids, err := d.repo.PrivateProjectOwners()
		if err != nil {
			c.AbortWithStatusJSON(503, gin.H{"error": "无法核验项目权限"})
			return
		}
		if len(ids) == 0 {
			return
		}
		kind, _, _ := strings.Cut(strings.TrimPrefix(path, "/api/"), "/")
		// A shared asset would be discoverable outside the project.
		if path == "/api/"+kind && c.Request.Method == "PUT" {
			switch kind {
			case "agents", "workflows", "rules", "skills", "sandboxes":
				var asset struct {
					ID        string `json:"id"`
					ProjectID string `json:"projectId"`
					Shared    bool   `json:"shared"`
				}
				if !peekJSON(c, &asset) {
					c.Abort()
					return
				}
				if asset.Shared {
					for _, key := range []string{asset.ProjectID, d.resourceProject(kind, asset.ID)} {
						if _, private := ids[strings.ToLower(strings.TrimSpace(key))]; private {
							c.AbortWithStatusJSON(403, gin.H{"error": "不能共享私密项目资源"})
							return
						}
					}
				}
			}
		}
		if path == "/api/schedule-jobs/:id/publish" {
			if _, private := ids[strings.ToLower(d.resourceProject(kind, c.Param("id")))]; private {
				c.AbortWithStatusJSON(403, gin.H{"error": "不能发布私密项目任务"})
				return
			}
		}
		if d.isPlatformOwner(c.Request) {
			for id, owner := range ids {
				if owner == platformOwnerID() {
					delete(ids, id)
				}
			}
		}
		if len(ids) == 0 {
			return
		}
		c.Request = c.Request.WithContext(context.WithValue(c.Request.Context(), hiddenProjectsKey{}, ids))
		id := c.Param("id")
		if id == "" {
			id = c.Query("id")
		}
		if !allowPrivateProjects(c, c.Query("projectId"), c.Param("projectId"), strings.TrimPrefix(c.Param("scope"), "p:"), d.resourceProject(kind, id)) {
			return
		}
		if path == "/api/"+kind && (c.Request.Method == "PUT" || c.Request.Method == "POST") {
			switch kind {
			case "agents", "workflows", "issues", "repositories", "runs", "rooms":
				var body struct {
					ID         string `json:"id"`
					ProjectID  string `json:"projectId"`
					IssueID    string `json:"issueId"`
					WorkflowID string `json:"workflowId"`
				}
				if !peekJSON(c, &body) {
					c.Abort()
					return
				}
				allowPrivateProjects(c, body.ProjectID, d.resourceProject(kind, body.ID), d.resourceProject("issues", body.IssueID), d.resourceProject("workflows", body.WorkflowID))
			}
		}
	}
}
