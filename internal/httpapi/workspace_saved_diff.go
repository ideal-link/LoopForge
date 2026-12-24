package httpapi

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"net/http"
	"os"
	"time"

	"agentflow/internal/domain"
	"agentflow/internal/gitwork"
	"agentflow/internal/repo"
	"agentflow/internal/runtime"
	"github.com/gin-gonic/gin"
)

// Never fetch a cloud archive, acquire an execution lease, or touch the idle
// clock for a preview. Only an explicit restore may materialize the workspace.
var savedDiffSlots = make(chan struct{}, 2)

func (h *runsHandlers) savedWorkspaceDiff(c *gin.Context, run domain.Run) {
	c.Header("Cache-Control", "no-store")
	if _, status, reason := h.workspaceOwnerAccess(c.Request, run); status != 0 {
		c.JSON(status, gin.H{"error": reason})
		return
	}
	meta, ok := h.repo.WorkspaceCheckpoint(run.ID)
	saved, err := time.Parse(time.RFC3339Nano, c.Query("checkpoint"))
	if !ok || run.WorkspaceCleanedAt.IsZero() || meta.SavedAt == nil || meta.SHA256 == "" || err != nil || !saved.Equal(*meta.SavedAt) {
		c.JSON(http.StatusConflict, gin.H{"error": "快照已变化，请刷新改动。"})
		return
	}
	data, err := h.repo.WorkspaceCheckpointPreview(run.ID, meta.SHA256)
	if err != nil {
		c.JSON(409, gin.H{"error": "读取快照信息失败，请刷新改动。"})
		return
	}
	if len(data) == 0 {
		select {
		case savedDiffSlots <- struct{}{}:
			defer func() { <-savedDiffSlots }()
		default:
			c.JSON(503, gin.H{"error": "其他快照正在生成预览，请稍后再试。"})
			return
		}
		ctx, cancel := context.WithTimeout(c.Request.Context(), 20*time.Second)
		defer cancel()
		patch := h.previewLocalCheckpoint(ctx, meta)
		if patch == nil {
			c.JSON(409, gin.H{"error": "该快照没有可用的 Git 预览，请恢复工作区后查看。"})
			return
		}
		data, _ = json.Marshal(patch)
		_ = h.repo.CacheWorkspaceCheckpointPreview(run.ID, meta.SHA256, data)
	}
	c.Data(http.StatusOK, "application/json; charset=utf-8", data)
}

func (h *runsHandlers) previewLocalCheckpoint(ctx context.Context, meta repo.WorkspaceCheckpoint) *gitwork.CheckpointDiff {
	if meta.ArchiveBytes > runtime.CheckpointPreviewArchiveLimit || (meta.ArchiveID != "" && meta.ArchiveChunks == 0) {
		return nil
	}
	source, err := h.repo.OpenLocalCheckpointPreview(ctx, meta.RunID, meta.SHA256)
	if err != nil {
		return nil
	}
	defer source.Close()
	root, err := os.MkdirTemp("", "loopforge-preview-")
	if err != nil {
		return nil
	}
	defer os.RemoveAll(root)
	digest := sha256.New()
	if err = runtime.UnpackCheckpointPreview(root, io.TeeReader(source, digest)); err != nil || hex.EncodeToString(digest.Sum(nil)) != meta.SHA256 {
		return nil
	}
	return gitwork.PreviewCheckpoint(ctx, root)
}
