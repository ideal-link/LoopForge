package repo

// ProjectProgress contains only fields already visible in the project's issue
// list. Never use chat transcripts, personal memory or unsubmitted drafts.
type ProjectProgress struct {
	Number int    `json:"number"`
	Title  string `json:"title"`
	Status string `json:"status"`
}

func (r *IssuesRepo) RecentProjectProgress(projectID string) []ProjectProgress {
	if projectID == "" {
		return nil
	}
	var rows []ProjectProgress
	err := r.DB.Model(&issueRow{}).Select("number", "title", "status").Where("project_id = ?", projectID).Order("updated_at DESC, id DESC").Limit(6).Scan(&rows).Error
	if err != nil {
		return nil
	}
	return rows
}
