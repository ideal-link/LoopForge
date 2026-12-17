package repo

import (
	"gorm.io/gorm/clause"
	"os"
	"strconv"
)

type platformCodexGrant struct {
	OwnerID   int64  `gorm:"primaryKey;autoIncrement:false"`
	ProjectID string `gorm:"primaryKey;size:191"`
}

func (platformCodexGrant) TableName() string { return "platform_codex_grants" }
func PlatformCodexOwner() int64 {
	id, _ := strconv.ParseInt(os.Getenv("LOOPFORGE_PLATFORM_CODEX_OWNER"), 10, 64)
	return id
}
func (r *RunnersRepo) PlatformCodexShared(project string) bool {
	owner := PlatformCodexOwner()
	if owner <= 0 || project == "" {
		return false
	}
	var n int64
	return r.DB.Model(&platformCodexGrant{}).Where("owner_id=? AND project_id=?", owner, project).Count(&n).Error == nil && n == 1
}
func (r *RunnersRepo) CanUsePlatformCodex(actor int64, project string) bool {
	owner := PlatformCodexOwner()
	if owner <= 0 || actor <= 0 {
		return false
	}
	if project == "" {
		return actor == owner || (r.users != nil && r.users.activePlatformAdmin(actor))
	}
	p, allowed := r.writableRunnerProject(project, actor)
	return allowed && (actor == owner || (p.HasWritableMember(owner) && r.PlatformCodexShared(project)))
}
func (r *RunnersRepo) SetPlatformCodexGrant(actor int64, project string, enabled bool) error {
	if actor <= 0 || actor != PlatformCodexOwner() || project == "" {
		return ErrRunnerShareForbidden
	}
	row := platformCodexGrant{actor, project}
	if !enabled {
		return r.DB.Delete(&row).Error
	}
	if _, ok := r.writableRunnerProject(project, actor); !ok {
		return ErrRunnerProjectDenied
	}
	return r.DB.Clauses(clause.OnConflict{DoNothing: true}).Create(&row).Error
}
