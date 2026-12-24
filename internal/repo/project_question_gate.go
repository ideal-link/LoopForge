package repo

import (
	"errors"
	"time"

	"agentflow/internal/domain"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// A missing policy leaves existing projects unchanged. Zero follows ownership.
type QuestionPolicy struct {
	ProjectID  string `gorm:"primaryKey;size:64" json:"projectId"`
	Enabled    bool   `json:"enabled"`
	ReviewerID int64  `json:"reviewerId"`
}

type QuestionReview struct {
	ID            string     `gorm:"primaryKey;size:64" json:"id"`
	ProjectID     string     `gorm:"size:64;index:idx_question_session,priority:1;index:idx_question_pending,priority:2" json:"projectId"`
	SessionID     string     `gorm:"size:64;index:idx_question_session,priority:2" json:"sessionId"`
	ActorID       int64      `json:"actorId"`
	ActorName     string     `gorm:"size:255" json:"actorName"`
	TextHash      string     `gorm:"size:64" json:"-"`
	Digest        string     `gorm:"size:64" json:"-"`
	Question      string     `gorm:"type:text" json:"question"`
	Risk          string     `gorm:"size:16" json:"risk"`
	Reason        string     `gorm:"type:text" json:"reason"`
	Status        string     `gorm:"size:16;index:idx_question_session,priority:3;index:idx_question_pending,priority:1" json:"status"`
	CreatedAt     time.Time  `json:"createdAt"`
	DecidedAt     *time.Time `json:"decidedAt,omitempty"`
	DecidedBy     int64      `json:"decidedBy,omitempty"`
	FalsePositive bool       `gorm:"not null;default:false" json:"falsePositive,omitempty"`
	Note          string     `gorm:"type:text" json:"note"`
}

// Automatic passes are counted without retaining messages, identities or attachments.
type QuestionPassDay struct {
	ProjectID   string `gorm:"primaryKey;size:64"`
	Day         string `gorm:"primaryKey;size:10"`
	LowCount    int64
	MediumCount int64
}

type QuestionGateStats struct {
	Low     int64 `json:"low"`
	Medium  int64 `json:"medium"`
	Manual  int64 `json:"manual"`
	Flagged int64 `json:"flagged"`
}

func (r *ProjectsRepo) QuestionStats(project string) (QuestionGateStats, error) {
	var stats QuestionGateStats
	since := time.Now().UTC().Truncate(24*time.Hour).AddDate(0, 0, -29)
	if err := r.DB.Model(&QuestionPassDay{}).Select("COALESCE(SUM(low_count),0) AS low, COALESCE(SUM(medium_count),0) AS medium").Where("project_id = ? AND day >= ?", project, since.Format(time.DateOnly)).Scan(&stats).Error; err != nil {
		return stats, err
	}
	var manual struct{ Manual, Flagged int64 }
	err := r.DB.Model(&QuestionReview{}).Select("COUNT(*) AS manual, COALESCE(SUM(CASE WHEN false_positive THEN 1 ELSE 0 END),0) AS flagged").Where("project_id = ? AND created_at >= ?", project, since).Scan(&manual).Error
	stats.Manual, stats.Flagged = manual.Manual, manual.Flagged
	return stats, err
}

func recordQuestionPass(tx *gorm.DB, item QuestionReview) error {
	day := QuestionPassDay{ProjectID: item.ProjectID, Day: time.Now().UTC().Format(time.DateOnly)}
	column := "low_count"
	if item.Risk == "medium" {
		day.MediumCount = 1
		column = "medium_count"
	} else {
		day.LowCount = 1
	}
	return tx.Clauses(clause.OnConflict{
		Columns:   []clause.Column{{Name: "project_id"}, {Name: "day"}},
		DoUpdates: clause.Assignments(map[string]any{column: gorm.Expr(column + " + 1")}),
	}).Create(&day).Error
}

var ErrQuestionAccess = errors.New("仅当前指定负责人可以审批，不能审批自己的问题")
var ErrQuestionStale = errors.New("审批状态已变化，请刷新")

func (r *ProjectsRepo) QuestionPolicyFor(project string) (QuestionPolicy, error) {
	p := QuestionPolicy{ProjectID: project}
	err := r.DB.Where("project_id = ?", project).Take(&p).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		err = nil
	}
	return p, err
}

func (p QuestionPolicy) Reviewer(project domain.Project) int64 {
	if project.HasWritableMember(p.ReviewerID) {
		return p.ReviewerID
	}
	return project.OwnerID
}

func (r *ProjectsRepo) SaveQuestionPolicy(actor int64, policy QuestionPolicy) error {
	return r.DB.Transaction(func(tx *gorm.DB) error {
		if err := r.lockProjectInTx(tx, policy.ProjectID); err != nil {
			return err
		}
		project, err := r.projectWithMembersInTx(tx, policy.ProjectID)
		if err != nil {
			return err
		}
		if actor <= 0 || actor != project.OwnerID || project.ArchivedAt != nil || project.OwnerPrivate {
			return ErrQuestionAccess
		}
		if policy.ReviewerID != 0 && !project.HasWritableMember(policy.ReviewerID) {
			return ErrQuestionAccess
		}
		var old QuestionPolicy
		if err := tx.Where("project_id=?", project.ID).Take(&old).Error; err == nil && old == policy {
			return nil
		} else if err != nil && !errors.Is(err, gorm.ErrRecordNotFound) {
			return err
		}
		if err := tx.Clauses(clause.OnConflict{UpdateAll: true}).Create(&policy).Error; err != nil {
			return err
		}
		q := tx.Model(&QuestionReview{}).Where("project_id = ? AND status IN ?", project.ID, []string{"pending", "approved"})
		if policy.Enabled {
			// Never transfer a pending question to its own author.
			var count int64
			if err := tx.Model(&QuestionReview{}).Where("project_id=? AND status=? AND actor_id=?", project.ID, "pending", policy.Reviewer(project)).Count(&count).Error; err != nil {
				return err
			}
			if count > 0 {
				return ErrQuestionAccess
			}
			q = q.Where("status = ?", "approved")
		}
		return q.Update("status", "cancelled").Error
	})
}

func (r *ProjectsRepo) QuestionInbox(project string, actor int64, reviewer bool) ([]QuestionReview, error) {
	rows := []QuestionReview{}
	q := r.DB.Where("project_id = ?", project)
	if !reviewer {
		q = q.Where("actor_id = ?", actor)
	}
	err := q.Order("CASE WHEN status = 'pending' THEN 0 ELSE 1 END, created_at DESC").Limit(100).Find(&rows).Error
	return rows, err
}

func (r *ProjectsRepo) DecideQuestion(projectID, id string, actor int64, decision, note string, falsePositive bool) error {
	if decision != "approved" && (decision != "rejected" || falsePositive) {
		return ErrQuestionStale
	}
	return r.DB.Transaction(func(tx *gorm.DB) error {
		if err := r.lockProjectInTx(tx, projectID); err != nil {
			return err
		}
		project, err := r.projectWithMembersInTx(tx, projectID)
		if err != nil {
			return err
		}
		var policy QuestionPolicy
		if err := tx.Where("project_id = ?", projectID).Take(&policy).Error; err != nil {
			return err
		}
		if !policy.Enabled || actor <= 0 || policy.Reviewer(project) != actor || project.ArchivedAt != nil {
			return ErrQuestionAccess
		}
		res := tx.Model(&QuestionReview{}).Where("project_id=? AND id=? AND actor_id<>? AND status=?", projectID, id, actor, "pending").Updates(map[string]any{"status": decision, "decided_by": actor, "decided_at": time.Now().UTC(), "note": note, "false_positive": falsePositive})
		if res.Error != nil {
			return res.Error
		}
		if res.RowsAffected != 1 {
			return ErrQuestionStale
		}
		return nil
	})
}

// Serialize only the admission decision, never a model call. Check again after
// inference so a concurrent question cannot pass a newly created session lock.
func (r *ProjectsRepo) AdmitQuestion(item QuestionReview, assessed bool) (string, error) {
	result := "allow"
	err := r.DB.Transaction(func(tx *gorm.DB) error {
		if err := r.lockProjectInTx(tx, item.ProjectID); err != nil {
			return err
		}
		var policy QuestionPolicy
		if err := tx.Where("project_id=?", item.ProjectID).Take(&policy).Error; err != nil {
			return err
		}
		if !policy.Enabled {
			return nil
		}
		var active QuestionReview
		err := tx.Where("project_id=? AND session_id=? AND status=?", item.ProjectID, item.SessionID, "pending").Take(&active).Error
		if err == nil {
			result = "pending"
			return nil
		}
		if !errors.Is(err, gorm.ErrRecordNotFound) {
			return err
		}
		var prior QuestionReview
		err = tx.Where("project_id=? AND session_id=? AND ((text_hash=? AND status=?) OR (digest=? AND actor_id=? AND status=?))", item.ProjectID, item.SessionID, item.TextHash, "rejected", item.Digest, item.ActorID, "approved").Order("status DESC, created_at DESC").Take(&prior).Error
		if err == nil {
			if prior.Status == "rejected" {
				result = "rejected"
				return nil
			}
			if prior.ActorID == item.ActorID && prior.DecidedAt != nil && time.Since(*prior.DecidedAt) < 30*time.Minute {
				res := tx.Model(&QuestionReview{}).Where("id=? AND status=?", prior.ID, "approved").Update("status", "used")
				if res.Error != nil {
					return res.Error
				}
				if res.RowsAffected != 1 {
					return ErrQuestionStale
				}
				return nil
			}
		} else if !errors.Is(err, gorm.ErrRecordNotFound) {
			return err
		}
		project, err := r.projectWithMembersInTx(tx, item.ProjectID)
		if err != nil {
			return err
		}
		if policy.Reviewer(project) == item.ActorID {
			return nil
		}
		if !assessed {
			result = "assess"
			return nil
		}
		if item.Risk == "low" || item.Risk == "medium" {
			return recordQuestionPass(tx, item)
		}
		item.Status = "pending"
		result = "created"
		return tx.Create(&item).Error
	})
	return result, err
}

// Fetch only the projects with pending requests. The handler checks current
// membership and assignment before reading any of the questions.
func (r *ProjectsRepo) PendingQuestionProjects() ([]string, error) {
	var ids []string
	err := r.DB.Model(&QuestionReview{}).Distinct("project_id").Where("status=?", "pending").Pluck("project_id", &ids).Error
	return ids, err
}

func (r *ProjectsRepo) QuestionStatus(project, session string, actor int64) (QuestionReview, error) {
	var row QuestionReview
	err := r.DB.Select("id", "actor_id", "status", "note", "decided_at").Where("project_id=? AND session_id=? AND (actor_id=? OR status=?)", project, session, actor, "pending").Order("CASE WHEN status='pending' THEN 0 ELSE 1 END, created_at DESC").Take(&row).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return QuestionReview{}, nil
	}
	return row, err
}
