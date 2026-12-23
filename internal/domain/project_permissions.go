package domain

// ProjectPermissions is optional. Existing projects retain the legacy defaults.
type ProjectPermissions struct {
	Maintainer ProjectGrants `json:"maintainer"`
	Member     ProjectGrants `json:"member"`
	Revision   int64         `json:"revision"`
}
type ProjectGrants struct {
	AddRepo       bool `json:"addRepo"`
	EditRepo      bool `json:"editRepo"`
	DeleteRepo    bool `json:"deleteRepo"`
	ManageMembers bool `json:"manageMembers"`
	EditWorkflow  bool `json:"editWorkflow"`
}

func (p Project) Grants(uid int64) ProjectGrants {
	if uid <= 0 || p.ArchivedAt != nil {
		return ProjectGrants{}
	}
	if uid == p.OwnerID {
		return ProjectGrants{AddRepo: true, EditRepo: true, DeleteRepo: true, ManageMembers: true, EditWorkflow: true}
	}
	role := ProjectMemberRole(p, uid)
	if role != ProjectRoleMember && role != ProjectRoleMaintainer {
		return ProjectGrants{}
	}
	if p.Permissions == nil {
		return ProjectGrants{EditWorkflow: true, ManageMembers: role == ProjectRoleMaintainer}
	}
	if role == ProjectRoleMaintainer {
		return p.Permissions.Maintainer
	}
	return p.Permissions.Member
}
