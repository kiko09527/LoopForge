package httpapi

import (
	"agentflow/internal/repo"
	"github.com/gin-gonic/gin"
)

type sharedModelHandlers struct{ *deps }

func (h *sharedModelHandlers) settings(c *gin.Context) {
	if c.Param("id") == "" {
		c.AbortWithStatus(404)
		return
	}
	h.serve(c, c.Param("id"))
}
func (h *sharedModelHandlers) platform(c *gin.Context) {
	if !h.isPlatformAdmin(c.Request) {
		c.AbortWithStatusJSON(403, gin.H{"error": "仅平台管理员可维护默认模型"})
		return
	}
	h.serve(c, "")
}
func (h *sharedModelHandlers) serve(c *gin.Context, project string) {
	user, ok := h.requestUser(c.Request, false)
	if !ok {
		c.AbortWithStatus(401)
		return
	}
	c.Header("Cache-Control", "private, no-store")
	relay := h.repo.FlashRelay
	if relay == nil {
		c.JSON(200, gin.H{"configured": false})
		return
	}

	relay = relay.ForSettings(project, user.ID)
	if relay == nil {
		c.AbortWithStatusJSON(403, gin.H{"error": "请在有访问权限的项目中维护共享模型"})
		return
	}
	edit := relay.CanEdit(project, user.ID)
	if c.Request.Method != "GET" {
		if !edit || !botBindingSameOrigin(c) {
			c.AbortWithStatusJSON(403, gin.H{"error": "无维护权限或请求来源无效"})
			return
		}
		var next struct {
			repo.SharedModelSettings
			Reset       bool   `json:"reset"`
			Replacement string `json:"replacement"`
		}
		if c.ShouldBindJSON(&next) != nil || (!next.Reset && (!assistantValidEngineModel(next.Model) || next.Model == "default")) {
			c.JSON(400, gin.H{"error": "请输入有效模型 ID"})
			return
		}
		if next.Reset {
			if c.Request.Method != "PUT" || relay.Reset(project, user.ID, next.Revision) != nil {
				c.JSON(409, gin.H{"error": "无法恢复默认，请刷新后重试"})
				return
			}
		} else if c.Request.Method == "POST" {
			if !relay.Probe(c.Request.Context(), next.SharedModelSettings, next.Replacement) {
				c.JSON(400, gin.H{"error": "测试失败，请核对模型 ID、授权和网关状态"})
				return
			}
			c.JSON(200, gin.H{"ok": true})
			return
		} else if err := relay.Save(project, user.ID, next.SharedModelSettings, next.Replacement); err != nil {
			c.JSON(409, gin.H{"error": "无法保存，请刷新并确认模型 ID 和权限"})
			return
		}
	}
	pub := ""
	if edit {
		pub = relay.PublicKey()
	}
	settings, hasKey, usesPlatformKey := relay.EditorState()
	c.JSON(200, gin.H{"publicKey": pub, "configured": hasKey, "usesPlatformKey": usesPlatformKey, "editable": edit, "projectId": relay.ProjectID, "baseUrl": settings.BaseURL, "settings": settings})
}
