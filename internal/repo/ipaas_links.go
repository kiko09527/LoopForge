package repo

import (
	"agentflow/internal/domain"
	"errors"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
	"time"
)

// The empty repository key reserves one remote task per requirement.
// Non-empty keys reserve one branch per repository, independently.
type IPaaSLink struct {
	ProjectID    string    `gorm:"primaryKey;size:64" json:"projectId"`
	IssueID      string    `gorm:"primaryKey;size:64;index:idx_ipaas_issue" json:"issueId"`
	RepositoryID string    `gorm:"primaryKey;size:64" json:"repositoryId,omitempty"`
	TaskID       int64     `json:"taskId,omitempty"`
	BranchID     int64     `json:"branchId,omitempty"`
	Branch       string    `gorm:"size:255" json:"branch,omitempty"`
	Keyword      string    `gorm:"size:128" json:"keyword,omitempty"`
	Service      string    `gorm:"size:128" json:"service,omitempty"`
	State        string    `gorm:"size:16" json:"state"`
	CreatedAt    time.Time `json:"createdAt"`
	UpdatedAt    time.Time `json:"updatedAt"`
}

func (IPaaSLink) TableName() string { return "issue_ipaas_links" }

func (r *IssuesRepo) IPaaSLinks(issues []domain.Issue) (map[string][]IPaaSLink, error) {
	out := map[string][]IPaaSLink{}
	ids := []string{}
	for _, i := range issues {
		ids = append(ids, i.ID)
	}
	if len(ids) == 0 {
		return out, nil
	}
	var rows []IPaaSLink
	if err := r.DB.Where("issue_id IN ?", ids).Order("repository_id").Find(&rows).Error; err != nil {
		return nil, err
	}
	for _, row := range rows {
		out[row.IssueID] = append(out[row.IssueID], row)
	}
	return out, nil
}

// Commit the reservation before any POST. A crash after sending cannot safely
// be distinguished from a successful write without a response.
func (r *IssuesRepo) ClaimIPaaSLink(v IPaaSLink) (IPaaSLink, bool, error) {
	if v.RepositoryID == "" {
		return claimLink(r.DB, v)
	}
	// Serialize reservations for the shared iPaaS account before sending
	// any POST. The transaction never spans a network request.
	var link IPaaSLink
	var claimed bool
	err := r.DB.Transaction(func(tx *gorm.DB) error {
		var project projectRow
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).Select("id").Take(&project, "id = ?", v.ProjectID).Error; err != nil {
			return err
		}
		var conflicts int64
		if err := tx.Model(&IPaaSLink{}).Where("project_id=? AND issue_id<>? AND service=? AND keyword=? AND state<>?", v.ProjectID, v.IssueID, v.Service, v.Keyword, "rejected").Count(&conflicts).Error; err != nil {
			return err
		}
		if conflicts > 0 {
			return errors.New("该工程当日分支名已被其他需求占用，请核对需求，禁止重复创建")
		}
		var err error
		link, claimed, err = claimLink(tx, v)
		return err
	})
	return link, claimed && err == nil, err
}

func claimLink(db *gorm.DB, v IPaaSLink) (IPaaSLink, bool, error) {
	v.State = "pending"
	key := "project_id=? AND issue_id=? AND repository_id=?"
	args := []any{v.ProjectID, v.IssueID, v.RepositoryID}
	var prev IPaaSLink
	err := db.Where(key, args...).Take(&prev).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		err = db.Create(&v).Error
		if err == nil {
			return v, true, nil
		}
		if db.Where(key, args...).Take(&prev).Error != nil {
			return v, false, err
		}
	} else if err != nil {
		return v, false, err
	}
	if prev.Service != v.Service || (v.RepositoryID != "" && prev.TaskID != v.TaskID) {
		return prev, false, errors.New("原任务或工程与当前关联不一致，请核对")
	}
	if prev.State == "ready" {
		return prev, false, nil
	}
	if prev.State == "rejected" {
		x := db.Model(&prev).Where(key, args...).Where("state = ?", "rejected").Updates(map[string]any{"state": "pending", "keyword": v.Keyword})
		if x.Error != nil {
			return prev, false, x.Error
		}
		if x.RowsAffected == 1 {
			prev.State, prev.Keyword = "pending", v.Keyword
			return prev, true, nil
		}
	}
	return prev, false, errors.New("iPaaS 请求进行中或结果未确认，请核对平台记录，禁止重复创建")
}

func (r *IssuesRepo) FinishIPaaSLink(v IPaaSLink) error {
	x := r.DB.Model(&IPaaSLink{}).Where("project_id=? AND issue_id=? AND repository_id=? AND state=?", v.ProjectID, v.IssueID, v.RepositoryID, "pending").Updates(map[string]any{"state": v.State, "branch": v.Branch, "branch_id": v.BranchID, "task_id": v.TaskID})
	if x.Error != nil {
		return x.Error
	}
	if x.RowsAffected != 1 {
		return errors.New("iPaaS 关联状态已变化，请核对")
	}
	return nil
}
