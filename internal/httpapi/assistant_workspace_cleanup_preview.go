package httpapi

import (
	"context"
	"io/fs"
	"os"
	"slices"
	"strings"
	"time"

	"agentflow/internal/domain"
)

type conversationCleanupPreview struct {
	WorkspaceIDs   []string `json:"workspaceIds"`
	Protected      int      `json:"protected"`
	SessionBytes   int64    `json:"sessionBytes"`
	WorkspaceBytes int64    `json:"workspaceBytes"`
	Partial        bool     `json:"partial"`
}

// Both the preview and the actual cleanup use the persisted ownership list.
// The client may narrow it, but cannot supply an arbitrary path or run.
func (h *assistantHandlers) canDiscardWorkspace(conv domain.AssistantSession, run domain.Run) bool {
	ec := run.ExecutionContext
	if h.engine == nil || !run.IsWorkspace() || run.PauseRequested || ec.ProjectID != conv.ProjectID ||
		(ec.ResponsibleUserID != 0 && ec.ResponsibleUserID != conv.UserID) ||
		(run.Status != "waiting" && !domain.TerminalRunStatus(run.Status)) || run.HasActiveNode() {
		return false
	}
	for _, node := range run.Nodes {
		if node != nil && node.Status == "waiting_approval" {
			return false
		}
	}
	if h.engine.WorkspaceActive != nil && h.engine.WorkspaceActive(run) {
		return false
	}
	if busy, err := h.repo.HasWorkspaceSOPRuns(run.ID); err != nil || busy {
		return false
	}
	busy, err := h.repo.ConversationWorkspaceBusy(run.ID, conv.ID)
	return !busy && err == nil
}

func (h *assistantHandlers) cleanupPreview(ctx context.Context, conv domain.AssistantSession) conversationCleanupPreview {
	ctx, cancel := context.WithTimeout(ctx, 4*time.Second)
	defer cancel()
	out := conversationCleanupPreview{WorkspaceIDs: []string{}}
	measure := func(root string) int64 {
		if root == "" {
			out.Partial = true
			return 0
		}
		size, err := cleanupDirectoryBytes(ctx, root)
		if err != nil {
			out.Partial = true
		}
		return size
	}
	out.SessionBytes = measure(assistantConversationRoot(conv.UserID, conv.ID)) + measure(assistantSharedSessionRoot(conv.ID))
	for _, id := range ownWorkspaceRunIDs(conv) {
		if slices.Contains(out.WorkspaceIDs, id) {
			continue
		}
		run, ok := h.repo.RunState(id)
		if !ok || !h.canDiscardWorkspace(conv, run) {
			out.Protected++
			continue
		}
		if issueID := strings.TrimSpace(run.ExecutionContext.IssueID); issueID != "" {
			if issue, ok := h.repo.Issue(issueID); ok && conversationIssueDelivered(issue) {
				out.Protected++
				continue
			}
		}
		out.WorkspaceIDs = append(out.WorkspaceIDs, id)
		if run.ExecutionContext.ExecutionRunnerID != "" {
			out.Partial = true
			continue
		}
		out.WorkspaceBytes += measure(h.engine.RunWorkspace(id))
	}
	return out
}

// Never follow links or count files still linked into a retained output.
func cleanupDirectoryBytes(ctx context.Context, path string) (int64, error) {
	info, err := os.Lstat(path)
	if os.IsNotExist(err) {
		return 0, nil
	}
	if err != nil || !info.IsDir() {
		return 0, err
	}
	root, err := os.OpenRoot(path)
	if err != nil {
		return 0, err
	}
	defer root.Close()
	var size int64
	err = fs.WalkDir(root.FS(), ".", func(name string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		if d.IsDir() || !d.Type().IsRegular() {
			return nil
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		if info.Mode().IsRegular() {
			size += cleanupFileBytes(info)
		}
		return nil
	})
	return size, err
}
