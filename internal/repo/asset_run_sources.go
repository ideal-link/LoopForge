package repo

import (
	"agentflow/internal/domain"
	"time"
)

func (r *RunsRepo) AssetRunOutputs(since time.Time, visit func(domain.Artifact)) error {
	last := ""
	stamp := since
	for {
		var rows []runArtifactRow
		err := r.DB.Omit("Content").Where("(created_at>? OR (created_at=? AND id>?))", stamp, stamp, last).Order("created_at,id").Limit(200).Find(&rows).Error
		if err != nil {
			return err
		}
		for _, row := range rows {
			last = row.ID
			stamp = *row.Created
			visit(artifactFromRow(row, false))
		}
		if len(rows) < 200 {
			return nil
		}
	}
}
