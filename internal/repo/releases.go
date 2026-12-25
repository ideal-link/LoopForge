package repo

import (
	"agentflow/internal/domain"
	"encoding/json"
	"errors"
	"gorm.io/gorm"
	"time"
)

// A repository's release history, immutable manifests and environment pointers
// move together under the project lock. No outbound calls inside this lock.
type ReleasesRepo struct {
	*deps
	projects *ProjectsRepo
	users    *UsersRepo
}
type releaseLedger struct {
	ProjectID    string `gorm:"primaryKey;size:64"`
	RepositoryID string `gorm:"primaryKey;size:64"`
	Revision     int64
	Pending      bool   `gorm:"index"`
	Payload      []byte `gorm:"type:longblob"`
	UpdatedAt    time.Time
}

var ErrReleaseStale = errors.New("发布数据已变化，请刷新后重试")
var ErrReleaseAccess = errors.New("无权操作该项目或仓库")

func readReleaseBook(tx *gorm.DB, project, repository string) (domain.ReleaseBook, error) {
	b := domain.NewReleaseBook()
	var row releaseLedger
	err := tx.Where("project_id=? AND repository_id=?", project, repository).Take(&row).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return b, nil
	}
	if err != nil {
		return b, err
	}
	err = json.Unmarshal(row.Payload, &b)
	b.Revision = row.Revision
	return b, err
}
func (r *ReleasesRepo) ReleaseBook(project, repository string) (domain.ReleaseBook, error) {
	return readReleaseBook(r.DB, project, repository)
}
func (r *ReleasesRepo) PendingReleaseScopes() ([][2]string, error) {
	var rows []releaseLedger
	err := r.DB.Select("project_id", "repository_id").Where("pending=?", true).Find(&rows).Error
	scopes := make([][2]string, 0, len(rows))
	for _, row := range rows {
		scopes = append(scopes, [2]string{row.ProjectID, row.RepositoryID})
	}
	return scopes, err
}

func (r *ReleasesRepo) EditReleaseBook(project, repository string, actor, revision int64, fn func(domain.Project, domain.Repository, *domain.ReleaseBook) error) error {
	return r.DB.Transaction(func(tx *gorm.DB) error {
		if err := r.projects.lockProjectInTx(tx, project); err != nil {
			return err
		}
		p, err := r.projects.projectWithMembersInTx(tx, project)
		if err != nil {
			return err
		}
		if p.ArchivedAt != nil || !p.HasWritableMember(actor) {
			return ErrReleaseAccess
		}
		var rr repositoryRow
		if err = tx.Where("id=? AND project_id=?", repository, project).Take(&rr).Error; err != nil {
			return ErrReleaseAccess
		}
		var rep domain.Repository
		if err = json.Unmarshal(rr.Payload, &rep); err != nil {
			return err
		}
		rep.ID = rr.ID
		b, err := readReleaseBook(tx, project, repository)
		if err != nil {
			return err
		}
		if revision >= 0 && b.Revision != revision {
			return ErrReleaseStale
		}
		if err = fn(p, rep, &b); err != nil {
			return &ReleaseInputError{err}
		}
		b.Revision++
		raw, err := json.Marshal(b)
		if err != nil {
			return err
		}
		pending := false
		for _, e := range b.Environments {
			if e.NextSHA != "" || e.Close {
				pending = true
			}
		}
		for _, op := range b.Operations {
			if op.Active() {
				pending = true
				break
			}
		}
		return tx.Save(&releaseLedger{ProjectID: project, RepositoryID: repository, Revision: b.Revision, Pending: pending, Payload: raw}).Error
	})
}

// Do not send the issue body, prompts or execution configuration to the release panel.
func (r *ReleasesRepo) ReleaseIssues(project, repository string) ([]domain.ReleaseIssue, error) {
	var rows []issueRow
	if err := r.DB.Where("project_id=? AND status IN ?", project, []string{"done", "completed", "closed"}).Order("number DESC").Find(&rows).Error; err != nil {
		return nil, err
	}
	out := []domain.ReleaseIssue{}
	for _, row := range rows {
		var issue domain.Issue
		if err := json.Unmarshal(row.Payload, &issue); err != nil {
			return nil, err
		}
		issue.ID = row.ID
		if item, ok := domain.IssueForRelease(issue, repository); ok {
			out = append(out, item)
		}
	}
	return out, nil
}

type ReleaseInputError struct{ error }

func (e *ReleaseInputError) Unwrap() error { return e.error }
func (r *ReleasesRepo) SealHook(project, repository, secret string) (string, error) {
	k := r.users.credentialKeyring()
	if k == nil {
		return "", ErrCredentialKeyMissing
	}
	return k.Seal([]byte(secret), "release-hook|"+project+"|"+repository)
}
func (r *ReleasesRepo) OpenHook(project, repository, encoded string) ([]byte, error) {
	k := r.users.credentialKeyring()
	if k == nil {
		return nil, ErrCredentialKeyMissing
	}
	return k.Open(encoded, "release-hook|"+project+"|"+repository)
}
