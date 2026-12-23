package httpapi

import (
	"agentflow/internal/domain"
	"github.com/gin-gonic/gin"
)

type projectPermissionHandlers struct{ *deps }

func (h *projectPermissionHandlers) save(c *gin.Context) {
	u, ok := h.requestUser(c.Request, false)
	if !ok || !botBindingSameOrigin(c) {
		c.AbortWithStatusJSON(403, gin.H{"error": "请在工作台登录后操作"})
		return
	}
	id := c.Param("id")
	var err error
	if c.FullPath() == "/api/projects/:id/permissions" {
		var policy domain.ProjectPermissions
		if !decode(c, &policy) {
			return
		}
		err = h.repo.SetProjectPermissions(id, u.ID, policy)
	} else {
		var input struct {
			Members []domain.ProjectMember `json:"members"`
			Version string                 `json:"membersVersion"`
		}
		if !decode(c, &input) {
			return
		}
		if input.Members == nil {
			c.JSON(400, gin.H{"error": "请提交成员列表"})
			return
		}
		err = h.repo.SetDelegatedMembers(id, u.ID, input.Version, input.Members)
	}
	if err != nil {
		respond(c, err)
		return
	}
	p, ok := h.repo.Project(id)
	if !ok {
		c.AbortWithStatus(404)
		return
	}
	c.JSON(200, domain.PublicProject(p))
}

func (d deps) requireWorkflowWriter(c *gin.Context, ids ...string) bool {
	if !d.requireProjectWriter(c, ids...) {
		return false
	}
	if !authRequired() || d.isPlatformAdmin(c.Request) {
		return true
	}
	u, ok := d.requestUser(c.Request, true)
	if !ok {
		return true
	}
	for _, id := range ids {
		if id == "" {
			continue
		}
		if p, ok := d.repo.Project(id); ok && p.Permissions != nil && !p.Grants(u.ID).EditWorkflow {
			c.JSON(403, gin.H{"error": "当前项目角色无权修改 LOOP"})
			return false
		}
	}
	return true
}
