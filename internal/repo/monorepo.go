package repo

import (
	"agentflow/internal/domain"
	"encoding/json"
	"errors"
	"gorm.io/gorm"
	"sort"
)

func (r *CatalogRepo) ScopedRepositories(project string) ([]domain.Repository, error) {
	return scopedRepositories(r.DB, project)
}
func scopedRepositories(tx *gorm.DB, project string) ([]domain.Repository, error) {
	if project == "" {
		return nil, nil
	}
	var rows []repositoryRow
	if err := tx.Select("id", "payload").Where("project_id=?", project).Find(&rows).Error; err != nil {
		return nil, err
	}
	var scoped []domain.Repository
	for _, row := range rows {
		var v domain.Repository
		if err := json.Unmarshal(row.Payload, &v); err != nil {
			return nil, err
		}
		if v.Monorepo != nil {
			v.ID = row.ID
			v.ProjectID = project
			scoped = append(scoped, v)
		}
	}
	sort.Slice(scoped, func(i, j int) bool { return scoped[i].ID < scoped[j].ID })
	return scoped, nil
}

var ErrScopeChanged = errors.New("仓库目录权限已变更，请新建会话或任务以加载最新限制")

func (r *CatalogRepo) CheckRunScope(run domain.Run) error {
	return checkRunScope(r.DB, run)
}
func checkRunScope(tx *gorm.DB, run domain.Run) error {
	live, err := scopedRepositories(tx, run.ExecutionContext.ProjectID)
	if err != nil {
		return err
	}
	if len(live) == 0 && len(run.ScopedRepositories()) == 0 {
		return nil
	}
	if len(run.RepositoryContexts()) == 0 {
		return ErrScopeChanged
	}
	for _, rc := range run.RepositoryContexts() {
		valid := false
		for _, v := range live {
			if v.ID == rc.RepositoryID && v.Monorepo.Same(rc.Monorepo) && v.CloneURL == rc.CloneURL && v.DefaultBranch == rc.DefaultBranch {
				valid = true
				break
			}
		}
		if !valid {
			return ErrScopeChanged
		}
	}
	return nil
}
