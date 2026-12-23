package repo

import (
	"agentflow/internal/apperr"
	"agentflow/internal/domain"
	"gorm.io/gorm"
	"time"
)

func (r *ProjectsRepo) SetProjectPermissions(id string, uid int64, policy domain.ProjectPermissions) error {
	return r.DB.Transaction(func(tx *gorm.DB) error {
		var row projectRow
		if err := r.locking(tx).Where("id = ?", id).Take(&row).Error; err != nil {
			return err
		}
		var p domain.Project
		if err := jsonUnmarshal(row.Payload, &p); err != nil {
			return err
		}
		if uid <= 0 || p.ArchivedAt != nil || row.OwnerUserID == nil || *row.OwnerUserID != uid {
			return apperr.New(apperr.Forbidden, "仅项目 Owner 可修改角色权限")
		}
		var revision int64
		if p.Permissions != nil {
			revision = p.Permissions.Revision
		}
		if policy.Revision != revision {
			return apperr.New(apperr.Conflict, "权限已经更新，请刷新后重试")
		}
		policy.Revision++
		p.Permissions = &policy
		return tx.Model(&row).Where("id = ?", id).Updates(map[string]any{"payload": mustJSON(p), "updated_at": time.Now().UTC()}).Error
	})
}

// Delegated managers can update ordinary members and viewers only.
// Lock the project before verifying both the actor and the membership snapshot.
func (r *ProjectsRepo) SetDelegatedMembers(id string, uid int64, version string, members []domain.ProjectMember) error {
	return r.DB.Transaction(func(tx *gorm.DB) error {
		if err := r.lockProjectInTx(tx, id); err != nil {
			return err
		}
		p, err := r.projectWithMembersInTx(tx, id)
		if err != nil {
			return err
		}
		denied := apperr.New(apperr.Forbidden, "无权修改此成员或授予该角色")
		if !p.Grants(uid).ManageMembers {
			return denied
		}
		if version == "" || version != p.MembersVersion {
			return apperr.New(apperr.Conflict, "成员已变化，请刷新后重试")
		}
		old := map[int64]string{}
		for _, m := range p.Members {
			old[m.UserID] = m.Role
		}
		seen := map[int64]bool{}
		for _, m := range members {
			role, ok := domain.NormalizeProjectMemberRole(m.Role)
			if !ok || m.UserID <= 0 || m.UserID == p.OwnerID || seen[m.UserID] {
				return denied
			}
			seen[m.UserID] = true
			if old[m.UserID] == role {
				continue
			}
			if m.UserID == uid || role == domain.ProjectRoleMaintainer || old[m.UserID] == domain.ProjectRoleMaintainer {
				return denied
			}
			var user userRow
			if tx.Select("id").Where("id = ?", m.UserID).Take(&user).Error != nil {
				return denied
			}
			if old[m.UserID] == "" {
				if err := tx.Create(&projectMemberRow{ProjectID: id, UserID: m.UserID, Role: role, Created: timePtr(time.Now().UTC())}).Error; err != nil {
					return err
				}
			} else if err := tx.Model(&projectMemberRow{}).Where("project_id = ? AND user_id = ?", id, m.UserID).Update("role", role).Error; err != nil {
				return err
			}
		}
		for member, role := range old {
			if seen[member] {
				continue
			}
			if member == uid || role == domain.ProjectRoleMaintainer {
				return denied
			}
			if err := tx.Where("project_id = ? AND user_id = ?", id, member).Delete(&projectMemberRow{}).Error; err != nil {
				return err
			}
		}
		return tx.Model(&projectRow{}).Where("id = ?", id).Update("updated_at", time.Now().UTC()).Error
	})
}

// InsertRepository must not overwrite a repository created after authorization.
func (r *CatalogRepo) InsertRepository(v domain.Repository) error {
	now := time.Now().UTC()
	v.CreatedAt = now
	v.UpdatedAt = now
	return r.DB.Create(&repositoryRow{ID: v.ID, ProjectID: v.ProjectID, Name: v.Name, Payload: mustJSON(v), Created: &now, Updated: &now}).Error
}
