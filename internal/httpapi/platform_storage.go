package httpapi

import (
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"time"

	"github.com/gin-gonic/gin"
)

// The host timer samples the data mount, not the container overlay.
func (h *platformSettingsHandlers) storageStatus(c *gin.Context) {
	if !h.isPlatformAdmin(c.Request) {
		c.Status(http.StatusForbidden)
		return
	}
	c.Header("Cache-Control", "no-store")
	base := os.Getenv("LOOPFORGE_RUN_OUTPUT_DIR")
	if !filepath.IsAbs(base) {
		c.Status(204)
		return
	}
	var status struct {
		Used int   `json:"used"`
		Free int64 `json:"free"`
		At   int64 `json:"at"`
	}
	raw, err := os.ReadFile(filepath.Join(base, ".disk-status.json"))
	if err != nil || json.Unmarshal(raw, &status) != nil || status.At < time.Now().Add(-15*time.Minute).Unix() || status.Used < 0 || status.Used > 100 || status.Free < 0 {
		c.Status(204)
		return
	}
	c.JSON(200, status)
}
