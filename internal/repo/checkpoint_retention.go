package repo

import (
	"agentflow/internal/domain"
	"errors"
	"time"

	"gorm.io/gorm"
)

// A delivered issue keeps its workspace run for attribution after the chat
// disappears. Retire only its checkpoint once the checkout itself is gone.
// Lock in the same order as checkout admission and snapshot publication.
func (r *RunsRepo) RetireDeletedChatCheckpoint(id string, now time.Time) (bool, error) {
	removed := false
	err := r.DB.Transaction(func(tx *gorm.DB) error {
		row, err := r.takeRunForUpdate(tx, id)
		if err != nil {
			return err
		}
		run := runFromRow(row)
		ec := run.ExecutionContext
		if !run.IsWorkspace() || !domain.TerminalRunStatus(run.Status) || run.PauseRequested || run.WorkspaceCleanedAt.IsZero() || ec.ProjectID == "" || ec.IssueID == "" || run.WorkspaceEditorID != 0 {
			return nil
		}
		var cp WorkspaceCheckpoint
		err = r.locking(tx.Omit("archive", "diff_preview").Where("run_id = ?", id)).Take(&cp).Error
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil
		}
		if err != nil {
			return err
		}
		if cp.SavedAt == nil || cp.RestoreStatus == "restoring" || cp.LeaseUntil != nil && cp.LeaseUntil.After(now) || cp.LeaseHandoffID != "" || cp.SaveRetryAt != nil || cp.Error != "" {
			return nil
		}
		var issue issueRow
		err = tx.Where("id = ? AND project_id = ?", ec.IssueID, ec.ProjectID).Take(&issue).Error
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil
		}
		if err != nil {
			return err
		}
		var record domain.Issue
		if err = jsonUnmarshal(issue.Payload, &record); err != nil {
			return err
		}
		if record.ConversationSessionID == "" {
			return nil
		}
		if inUse, err := workspaceSOPRunExists(r.workspaceSOPRuns(tx, id, nil)); err != nil || inUse {
			return err
		}
		if busy, err := conversationWorkspaceBusy(tx, id, "", now); err != nil || busy {
			return err
		}
		var n int64
		if err = tx.Table("assistant_sessions").Where("id = ?", record.ConversationSessionID).Count(&n).Error; err != nil || n > 0 {
			return err
		}
		if err = tx.Table("run_nodes").Where("run_id = ?", id).Count(&n).Error; err != nil || n > 0 {
			return err
		}
		if err = tx.Where("run_id = ?", id).Delete(&workspaceCheckpointChunk{}).Error; err != nil {
			return err
		}
		res := tx.Where("run_id = ?", id).Delete(&WorkspaceCheckpoint{})
		removed = res.RowsAffected == 1
		return res.Error
	})
	return removed && err == nil, err
}
