package engine

import (
	"agentflow/internal/domain"
	"context"
	"encoding/json"
	"errors"
	"regexp"
	"strings"
)

var serviceName = regexp.MustCompile(`^[a-zA-Z0-9_][a-zA-Z0-9_.-]*$`)
var deploymentPath = regexp.MustCompile(`^deploy/([a-zA-Z0-9_-]+/)*[a-zA-Z0-9_-]+\.(json|md)$`)

func serviceIncluded(list, name string) bool {
	if list == "" {
		return true
	}
	for _, v := range strings.Split(list, ",") {
		if strings.TrimSpace(v) == name {
			return true
		}
	}
	return false
}

func deploymentConfig(n domain.WorkflowNode) (domain.DeploymentSettings, []domain.ArtifactContract, error) {
	c := domain.DeploymentSettings{IntervalSeconds: 20, TimeoutMinutes: 12}
	if n.Deployment != nil {
		c = *n.Deployment
	}
	if n.Type != "script" || strings.TrimSpace(n.Script) != deployScript || n.RejectTo != "" || (n.OnFailure != "" && n.OnFailure != "fail") {
		return c, nil, errors.New("部署节点必须使用内置部署服务，失败停止")
	}
	if c.IntervalSeconds < 5 || c.IntervalSeconds > 300 || c.TimeoutMinutes < 1 || c.TimeoutMinutes > 60 || c.IntervalSeconds > 60*c.TimeoutMinutes {
		return c, nil, errors.New("轮询间隔须为 5–300 秒且不超过超时时间（1–60 分钟）")
	}
	if c.Services != "" {
		for _, v := range strings.Split(c.Services, ",") {
			if !serviceName.MatchString(strings.TrimSpace(v)) {
				return c, nil, errors.New("请用英文逗号分隔工程名")
			}
		}
	}
	if len(c.Prompt) > 12000 || c.AnalyzeFailure && (c.AgentID == "" || c.SkillID == "") {
		return c, nil, errors.New("请检查部署分析角色、技能和提示词长度")
	}
	contracts := []domain.ArtifactContract{}
	seen := map[string]bool{}
	if len(n.ArtifactOutputs) != 0 && len(n.ArtifactOutputs) != 4 {
		return c, nil, errors.New("请保留四项部署产物")
	}
	for i, key := range []string{"plan", "result", "report", "error"} {
		ext, media := ".json", "application/json"
		if i >= 2 {
			ext, media = ".md", "text/markdown"
		}
		a := domain.ArtifactContract{Name: "deploy-" + key, Path: "deploy/" + key + ext, MediaType: media, Required: i != 3}
		if len(n.ArtifactOutputs) > 0 {
			v := n.ArtifactOutputs[i]
			if v.Name != a.Name || !deploymentPath.MatchString(v.Path) || !strings.HasSuffix(v.Path, ext) || seen[v.Path] || len(v.Path) > 200 {
				return c, nil, errors.New("请检查 deploy/ 下的产物路径、扩展名和重复项")
			}
			a.Path = v.Path
		}
		seen[a.Path] = true
		contracts = append(contracts, a)
	}
	return c, contracts, nil
}

type plannedService struct {
	Name   string `json:"name"`
	Branch string `json:"branch"`
	SHA    string `json:"sha"`
}

func recordDeployment(out *reportedOutputs, contracts []domain.ArtifactContract, c domain.DeploymentSettings, plan []plannedService, results json.RawMessage, report string, failure error) {
	if plan == nil {
		plan = []plannedService{}
	}
	if len(results) == 0 {
		results = json.RawMessage("[]")
	}
	p, _ := json.Marshal(map[string]any{"environment": "test", "intervalSeconds": c.IntervalSeconds, "timeoutMinutes": c.TimeoutMinutes, "targets": plan})
	r, _ := json.Marshal(map[string]any{"success": failure == nil, "results": results})
	files := map[string]string{contracts[0].Path: string(p), contracts[1].Path: string(r), contracts[2].Path: report}
	if failure != nil {
		files[contracts[3].Path] = report
	}
	out.absorb(&domain.RunnerTaskOutputs{Files: files})
}

func (e *Engine) deploymentAdvice(ctx context.Context, ec domain.TelemetryContext, c domain.DeploymentSettings, results json.RawMessage) string {
	const fallback = "请核对流水线状态和构建日志，确认原任务结束后再决定是否重跑。"
	if len(results) == 0 || e.repo.FlashRelay == nil {
		return fallback
	}
	agent, ok := e.repo.Agent(c.AgentID)
	if !ok || (!agent.Shared && agent.ProjectID != ec.ProjectID) {
		return "分析角色不可用。" + fallback
	}
	skill, ok := e.repo.Skill(c.SkillID)
	if !ok || (!skill.Shared && skill.ProjectID != ec.ProjectID) {
		return "分析技能不可用。" + fallback
	}
	content := skill.Content
	if content == "" {
		content = skill.Files["SKILL.md"]
	}
	if content == "" {
		data, _ := e.repo.SkillFileContent(skill.ID, "SKILL.md")
		content = string(data)
	}
	brief := strings.Join([]string{agent.Prompt, content, c.Prompt, string(results)}, "\n")
	if content != "" && len(brief) <= 64000 {
		relay := e.repo.FlashRelay.ForProject(ec.ProjectID, ec.ResponsibleUserID)
		if relay == nil {
			return fallback
		}
		if advice := relay.DeploymentAdvice(ctx, ec.ResponsibleUserID, brief); advice != "" {
			return "AI 建议（仅依据流水线状态）\n\n" + advice
		}
	}
	return "AI 分析不可用。" + fallback
}
