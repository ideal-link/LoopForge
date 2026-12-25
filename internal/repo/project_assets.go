package repo

import (
	"gorm.io/gorm"
	"time"
)

// ProjectAsset is a separately owned copy. A source ID never grants access
// to the source session. Each revision is immutable except for its review
// state and storage location.
type ProjectAsset struct {
	ID        string     `gorm:"primaryKey;size:32" json:"id"`
	ProjectID string     `gorm:"size:64;index:idx_project_assets" json:"projectId"`
	OwnerID   int64      `json:"ownerId"`
	Source    string     `gorm:"size:16" json:"source"`
	SourceID  string     `gorm:"size:64" json:"sourceId"`
	IssueID   string     `gorm:"size:64" json:"issueId"`
	NodeID    string     `gorm:"size:64" json:"nodeId"`
	Model     string     `gorm:"size:191" json:"model"`
	Author    string     `gorm:"size:191" json:"author"`
	Name      string     `gorm:"size:255" json:"name"`
	Family    string     `gorm:"size:32;uniqueIndex:idx_asset_revision" json:"family"`
	Revision  int        `gorm:"uniqueIndex:idx_asset_revision" json:"revision"`
	Status    string     `gorm:"size:16" json:"status"`
	Size      int64      `json:"size"`
	Digest    string     `gorm:"size:64" json:"digest"`
	Cloud     bool       `json:"cloud"`
	CreatedAt time.Time  `json:"createdAt"`
	ExpiresAt *time.Time `gorm:"index" json:"expiresAt,omitempty"`
	Reviewer  string     `gorm:"size:191" json:"reviewer,omitempty"`
}

func (r *ProjectsRepo) ProjectAsset(project, id string) (ProjectAsset, error) {
	var a ProjectAsset
	err := r.DB.Where("project_id=? AND id=?", project, id).Take(&a).Error
	return a, err
}

func (r *ProjectsRepo) ProjectAssets(project string, uid int64) ([]ProjectAsset, error) {
	var rows []ProjectAsset
	err := r.DB.Where("project_id=? AND (status IN ? OR owner_id=?) AND status<>? AND (expires_at IS NULL OR expires_at>?)", project, []string{"review", "published", "loop"}, uid, "expired", time.Now().UTC()).Order("created_at DESC,id DESC").Find(&rows).Error
	return rows, err
}

func (r *ProjectsRepo) AddProjectAsset(a *ProjectAsset) error {
	return r.DB.Transaction(func(tx *gorm.DB) error {
		var rev int
		if err := tx.Model(&ProjectAsset{}).Where("family=?", a.Family).Select("COALESCE(MAX(revision),0)").Scan(&rev).Error; err != nil {
			return err
		}
		a.Revision = rev + 1
		return tx.Create(a).Error
	})
}

func (r *ProjectsRepo) ChangeAssetStatus(a ProjectAsset, status, reviewer string) bool {
	now := time.Now().UTC()
	var expiry *time.Time
	if status != "published" {
		t := now.Add(30 * 24 * time.Hour)
		expiry = &t
	}
	res := r.DB.Model(&ProjectAsset{}).Where("id=? AND project_id=? AND status=? AND (expires_at IS NULL OR expires_at>?)", a.ID, a.ProjectID, a.Status, now).Updates(map[string]any{"status": status, "reviewer": reviewer, "expires_at": expiry})
	return res.Error == nil && res.RowsAffected == 1
}

// Expiration claims a row before any I/O so simultaneous publication cannot
// succeed after collection starts. Keep a retry marker until both stores agree.
func (r *ProjectsRepo) AssetsForMaintenance(now time.Time, threshold int64) ([]ProjectAsset, error) {
	var out []ProjectAsset
	if err := r.DB.Model(&ProjectAsset{}).Where("expires_at <= ? AND status NOT IN ?", now, []string{"expired", "published"}).Update("status", "expired").Error; err != nil {
		return nil, err
	}
	err := r.DB.Where("status=? OR (cloud=? AND size>=?)", "expired", false, threshold).Order("created_at").Find(&out).Error
	return out, err
}
func (r *ProjectsRepo) FinishAssetMaintenance(a ProjectAsset) bool {
	db := r.DB.Where("id=? AND status=?", a.ID, a.Status)
	if a.Status == "expired" {
		return db.Delete(&ProjectAsset{}).RowsAffected == 1
	}
	return r.DB.Model(&ProjectAsset{}).Where("id=? AND digest=? AND status<>?", a.ID, a.Digest, "expired").Update("cloud", true).RowsAffected == 1
}
