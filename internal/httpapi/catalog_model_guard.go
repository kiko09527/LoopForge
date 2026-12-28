package httpapi

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"

	"agentflow/internal/domain"
	"github.com/gin-gonic/gin"
)

// Resolve once per target for each write. Never reuse a browser catalog or a
// previous turn's credentials when a draft is approved.
type modelCheck struct {
	h        *catalogHandlers
	req      *http.Request
	err      error
	project  string
	byRunner map[string]map[string]executorModelCatalog
	visited  map[string]bool
}

func (m *modelCheck) check(role domain.AgentDefinition, node domain.WorkflowNode) bool {
	id := strings.TrimSpace(role.ExecutorID)
	if id == "" {
		id = strings.TrimSpace(node.ExecutorID)
	}
	model := strings.TrimSpace(role.Model)
	if id == "" && (model == "" || model == "default") {
		return true
	}
	if id == "" {
		id = "codebuddy"
	}
	runner := strings.TrimSpace(node.ExecutionRunnerID)
	if runner == "" {
		runner = role.ExecutionRunnerID
	}
	if m.byRunner == nil {
		m.byRunner = make(map[string]map[string]executorModelCatalog)
	}
	if _, ok := m.byRunner[runner]; !ok {
		m.byRunner[runner] = m.h.availableExecutorModels(m.req, m.project, runner)
	}
	cat := m.byRunner[runner][id]
	source, _ := catalogEditSource(m.req.Context())
	// Manual custom endpoints can still accept an unlisted ID. AI writes and
	// shared credentials must always be backed by the effective catalog.
	if source != domain.EvoVersionChatbot && cat.Source != "shared" {
		return true
	}
	label := role.Name
	if label == "" {
		label = role.ID
	}
	if node.ID != "" {
		label = node.ID + " / " + label
	}
	if !cat.Configured || cat.RunnerDisabled {
		m.err = fmt.Errorf("角色「%s」在当前执行环境不可用，请配置 %s 或选择已配置的执行器", label, id)
		return false
	}
	if (model == "" || model == "default") && cat.Source != "shared" {
		return true
	}
	var options []string
	for _, item := range cat.Models {
		if item.ID == model && model != "" {
			return true
		}
		if len(options) < 8 {
			options = append(options, item.ID)
		}
	}
	hint := "未获取到可用模型，请检查执行器配置并刷新模型列表"
	if len(options) > 0 {
		hint = "请从当前可用模型中选择，例如 " + strings.Join(options, "、")
	}
	m.err = fmt.Errorf("角色「%s」的 %s 模型「%s」不可用，%s", label, id, model, hint)
	return false
}

func (h *catalogHandlers) validateRoleModel(c *gin.Context, role domain.AgentDefinition) bool {
	check := modelCheck{h: h, req: c.Request, project: role.ProjectID}
	if check.check(role, domain.WorkflowNode{}) {
		return true
	}
	c.JSON(400, gin.H{"error": check.err.Error()})
	return false
}

func (h *catalogHandlers) validateLoopModels(c *gin.Context, wf domain.WorkflowDefinition) bool {
	source, _ := catalogEditSource(c.Request.Context())
	if source != domain.EvoVersionChatbot {
		return true
	}
	check := modelCheck{h: h, req: c.Request, project: wf.ProjectID}
	if check.workflow(wf) {
		return true
	}
	c.JSON(400, gin.H{"error": check.err.Error()})
	return false
}

func (m *modelCheck) workflow(wf domain.WorkflowDefinition) bool {
	h := m.h
	if m.visited == nil {
		m.visited = map[string]bool{}
	}
	if wf.ID != "" {
		m.visited[wf.ID] = true
	}
	for _, node := range wf.Nodes {
		if node.Type == "sop" && node.SOPWorkflowID != "" && !m.visited[node.SOPWorkflowID] {
			child, ok := h.repo.Workflow(node.SOPWorkflowID)
			if !ok || !workflowVisibleToProject(child, m.project) {
				m.err = fmt.Errorf("节点 %s 未找到可用子流程", node.ID)
				return false
			}
			if !m.workflow(child) {
				return false
			}
		}
		id := node.AgentID
		if node.Deployment != nil && node.Deployment.AnalyzeFailure && node.Deployment.AgentID != "" {
			id = node.Deployment.AgentID
		}
		if id == "" && node.ExecutorID == "" {
			continue
		}
		role, ok := h.repo.Agent(id)
		if wf.Generic {
			if template, found := h.repo.GenericTemplateByWorkflow(wf.ID); found {
				for _, a := range template.Agents {
					if a.ID == id {
						role, ok = a, true
						break
					}
				}
			}
		}
		if domain.IsPreviewBuildAgent(id) {
			role, ok = domain.PreviewBuildAgent(wf.Preview), true
		}
		if id != "" && (!ok || (!wf.Generic && !domain.IsPreviewBuildAgent(id) && !workflowCanUseRole(role, m.project))) {
			m.err = fmt.Errorf("节点 %s 未找到可用角色 %s", node.ID, id)
			return false
		}
		if !m.check(role, node) {
			return false
		}
	}
	return true
}

// Canvas drafts can be placed without invoking the ordinary write tools.
func (h *catalogHandlers) checkDesignerModels(session *AgentToolSession, drafts []assistantDraft) error {
	ctx := session.ctx
	if ctx == nil {
		ctx = context.Background()
	}
	ctx = context.WithValue(ctx, requestUserContextKey{}, domainUserToAuth(session.User))
	ctx = context.WithValue(ctx, assistantEditSourceContextKey{}, domain.EvoVersionChatbot)
	m := modelCheck{h: h, req: (&http.Request{}).WithContext(ctx), project: session.ProjectID}
	for _, d := range drafts {
		switch strings.TrimSpace(d.Tool) {
		case "agents_save":
			var role domain.AgentDefinition
			if err := json.Unmarshal(d.Body, &role); err != nil {
				return err
			}
			if !m.check(role, domain.WorkflowNode{}) {
				return m.err
			}
		case "workflows_save":
			var wf domain.WorkflowDefinition
			if err := json.Unmarshal(d.Body, &wf); err != nil {
				return err
			}
			wf.Generic = false
			if !m.workflow(wf) {
				return m.err
			}
		}
	}
	return nil
}
