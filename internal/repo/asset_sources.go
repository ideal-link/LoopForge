package repo

import (
	"agentflow/internal/domain"
	"time"
)

// Only scan recently changed sessions, without serializing activities.
func (r *AssistantRepo) AssetConversations(since time.Time, visit func(domain.AssistantSession)) error {
	last := ""
	for {
		var rows []assistantSessionRow
		err := r.DB.Where("project_id<>'' AND updated_at>=? AND id>?", since, last).Order("id").Limit(8).Find(&rows).Error
		if err != nil {
			return err
		}
		for _, row := range rows {
			last = row.ID
			visit(decodeAssistantSession(row))
		}
		if len(rows) < 8 {
			return nil
		}
	}
}
