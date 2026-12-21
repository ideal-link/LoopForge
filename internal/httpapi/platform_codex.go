package httpapi

import (
	"agentflow/internal/repo"
	"github.com/gin-gonic/gin"
	"strings"
)

func (h *runnersHandlers) platformCodexSharing(c *gin.Context) {
	user, ok := h.requestUser(c.Request, true)
	if !ok {
		c.JSON(401, gin.H{"error": "请先登录"})
		return
	}
	var input struct {
		Project string `json:"projectId"`
		Enabled *bool  `json:"enabled"`
	}
	if !decode(c, &input) {
		return
	}
	if input.Enabled == nil || strings.TrimSpace(input.Project) == "" {
		c.JSON(400, gin.H{"error": "请选择项目和授权状态"})
		return
	}
	if !allowPrivateProjects(c, input.Project) {
		return
	}
	if user.ID != repo.PlatformCodexOwner() {
		c.JSON(403, gin.H{"error": "只有账号所有者可以管理共享"})
		return
	}
	if err := h.repo.SetPlatformCodexGrant(user.ID, input.Project, *input.Enabled); err != nil {
		runnerPreferenceError(c, err)
		return
	}
	c.JSON(200, gin.H{"enabled": *input.Enabled})
}
