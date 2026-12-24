package httpapi

import (
	"agentflow/internal/gitwork"
	"encoding/json"
	"errors"
	"os"
	"strings"

	"github.com/gin-gonic/gin"
)

type repositoryPreset struct {
	Name          string `json:"name"`
	Description   string `json:"description"`
	URL           string `json:"url"`
	DefaultBranch string `json:"defaultBranch"`
}

func repositoryCatalog() ([]repositoryPreset, error) {
	path := os.Getenv("LOOPFORGE_REPOSITORY_CATALOG_FILE")
	entries := []repositoryPreset{}
	if path == "" {
		return entries, nil
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	invalid := errors.New("invalid repository catalog")
	if json.Unmarshal(data, &entries) != nil || entries == nil || len(entries) > 20 {
		return nil, invalid
	}
	seen := map[string]bool{}
	for i := range entries {
		r := &entries[i]
		if r.DefaultBranch == "" {
			r.DefaultBranch = "master"
		}
		remote, _, err := gitwork.GitHTTPRepositoryURL(r.URL)
		key := strings.TrimSuffix(r.URL, ".git")
		if err != nil || remote != r.URL || strings.TrimSpace(r.Name) == "" || seen[key] || (r.DefaultBranch != "master" && r.DefaultBranch != "main") {
			return nil, invalid
		}
		seen[key] = true
	}
	return entries, nil
}

func (h *catalogHandlers) projectRepositoryCatalog(c *gin.Context) {
	c.Header("Cache-Control", "private, no-store")
	if os.Getenv("LOOPFORGE_REPOSITORY_CATALOG_FILE") != "" {
		if _, ok := h.requestUser(c.Request, false); !ok {
			c.JSON(401, gin.H{"error": "请先登录"})
			return
		}
	}
	entries, err := repositoryCatalog()
	if err != nil {
		c.JSON(500, gin.H{"error": "工程清单配置错误"})
		return
	}
	c.JSON(200, entries)
}
