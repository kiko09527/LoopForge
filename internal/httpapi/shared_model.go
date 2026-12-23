package httpapi

import (
	"agentflow/internal/repo"
	"github.com/gin-gonic/gin"
)

type sharedModelHandlers struct{ *deps }

func (h *sharedModelHandlers) settings(c *gin.Context) {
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
	project := c.Param("id")
	edit := relay.CanEdit(project, user.ID)
	if c.Request.Method != "GET" {
		if !edit || !botBindingSameOrigin(c) {
			c.AbortWithStatusJSON(403, gin.H{"error": "仅共享项目创建者可维护"})
			return
		}
		var next struct {
			repo.SharedModelSettings
			Replacement string `json:"replacement"`
		}
		if c.ShouldBindJSON(&next) != nil || !assistantValidEngineModel(next.Model) || next.Model == "default" {
			c.JSON(400, gin.H{"error": "请输入有效模型 ID"})
			return
		}
		if c.Request.Method == "POST" {
			if !relay.Probe(c.Request.Context(), next.SharedModelSettings, next.Replacement) {
				c.JSON(400, gin.H{"error": "测试失败，请核对模型 ID、授权和网关状态"})
				return
			}
			c.JSON(200, gin.H{"ok": true})
			return
		}
		if err := relay.Save(project, user.ID, next.SharedModelSettings, next.Replacement); err != nil {
			c.JSON(409, gin.H{"error": "无法保存，请刷新并确认模型 ID 和权限"})
			return
		}
	}
	pub := ""
	if edit {
		pub = relay.PublicKey()
	}
	settings := relay.Settings()
	c.JSON(200, gin.H{"publicKey": pub, "configured": true, "editable": edit, "projectId": relay.ProjectID, "baseUrl": settings.BaseURL, "settings": settings})
}
