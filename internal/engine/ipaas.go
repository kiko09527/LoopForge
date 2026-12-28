package engine

import (
	"agentflow/internal/domain"
	"agentflow/internal/gitwork"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// Stored as a reserved run-scoped script for compatibility with workflow
// snapshots. It is intercepted before any shell or runner dispatch.
const deployScript = "loopforge:ipaas-deploy:v1"

type deployTarget struct {
	URL, Branch, SHA string
	Source           []byte `json:",omitempty"`
}
type deployRequest struct {
	Project, Issue, Run, Node       string
	IntervalSeconds, TimeoutMinutes int
	Actor                           int64
	Attempt                         int
	Targets                         []deployTarget
}

func deployBatch(ctx context.Context, socket string, req deployRequest, results *json.RawMessage, notify func(string)) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, time.Duration(req.TimeoutMinutes+14)*time.Minute)
	defer cancel()
	conn, err := (&net.Dialer{Timeout: 5 * time.Second}).DialContext(ctx, "unix", socket)
	if err != nil {
		return "", errors.New("无法连接平台部署服务")
	}
	defer conn.Close()
	stop := context.AfterFunc(ctx, func() { conn.Close() })
	defer stop()
	if err = json.NewEncoder(conn).Encode(req); err != nil {
		return "", errors.New("部署请求未确认，重跑节点核对原批次")
	}
	decoder := json.NewDecoder(conn)
	for {
		var msg struct {
			Results          json.RawMessage
			Progress, Report string
			Success          bool
		}
		if err = decoder.Decode(&msg); err != nil {
			return "", errors.New("部署连接中断，重跑节点核对原批次")
		}
		if msg.Progress != "" {
			notify(msg.Progress)
			continue
		}
		if msg.Report == "" {
			return "", errors.New("缺少部署结果")
		}
		*results = msg.Results
		if !msg.Success {
			return msg.Report, errors.New("部署未全部成功，测试暂停。请查看部署报告后重跑此节点")
		}
		return msg.Report, nil
	}
}

func (e *Engine) deployIssue(ctx context.Context, r domain.Run, wf domain.WorkflowDefinition, node domain.WorkflowNode, root string, attempt int, outputs *reportedOutputs, notify func(string)) (report string, err error) {
	cfg, contracts, err := deploymentConfig(node)
	if err != nil {
		return "", err
	}
	var plan []plannedService
	var results json.RawMessage
	defer func() {
		if err != nil && !strings.Contains(report, err.Error()) {
			report += "\n" + err.Error()
		}
		recordDeployment(outputs, contracts, cfg, plan, results, report, err)
	}()
	socket := os.Getenv("LOOPFORGE_DEPLOY_SOCKET")
	ec := r.ExecutionContext
	if node.Type != "script" || node.ExecutionRunnerID != "" || node.OnFailure == "reject" || socket == "" || ec.IsEvolutionReplay() || ec.SharedScheduleID != "" || ec.IssueID == "" || e.defaultExecutionRunner(r) != "" || node.RunOnWorkspaceRebuild || node.ExecutionScope == "repositories" {
		return "", errors.New("自动部署仅支持已启用部署服务的服务器本地需求 LOOP，禁止回放或远程执行")
	}
	// Every parallel path must meet here or follow the deployment.
	if err := checkDeployGraph(wf, node.ID); err != nil {
		return "", err
	}
	for _, edge := range wf.Edges {
		if edge.Target == node.ID {
			nr := r.Nodes[edge.Source]
			if nr == nil || nr.Status != "succeeded" {
				return "", errors.New("部署前必须完成所有上游检查")
			}
		}
	}
	project, ok := e.repo.Project(ec.ProjectID)
	if !ok || !project.HasMember(ec.ResponsibleUserID) {
		return "", errors.New("部署需要项目成员身份")
	}
	actor, ok := e.repo.User(ec.ResponsibleUserID)
	if !ok || actor.Disabled() {
		return "", errors.New("部署负责人不可用")
	}
	issue, ok := e.repo.Issue(ec.IssueID)
	if !ok || issue.ProjectID != project.ID || issue.DeliveryLocked() || issue.Completed() || issue.Status == "cancelled" {
		return "", errors.New("需求不可部署")
	}
	req := deployRequest{IntervalSeconds: cfg.IntervalSeconds, TimeoutMinutes: cfg.TimeoutMinutes, Project: project.ID, Issue: issue.ID, Actor: ec.ResponsibleUserID, Run: r.ID, Node: node.ID, Attempt: attempt}
	allowed := map[string]bool{}
	for _, id := range issue.EffectiveRepositoryIDs() {
		allowed[id] = true
	}
	var catalog []struct{ URL, Name string }
	data, err := os.ReadFile(os.Getenv("LOOPFORGE_REPOSITORY_CATALOG_FILE"))
	if err != nil || json.Unmarshal(data, &catalog) != nil {
		return "", errors.New("工程清单不可用")
	}
	names := map[string]string{}
	for _, c := range catalog {
		names[catalogURL(c.URL)] = c.Name
	}
	if cfg.Services != "" {
		available := map[string]bool{}
		for _, rc := range r.RepositoryContexts() {
			if !rc.ReadOnly && !rc.AlignOnly {
				available[names[catalogURL(rc.CloneURL)]] = true
			}
		}
		for _, service := range strings.Split(cfg.Services, ",") {
			if !available[strings.TrimSpace(service)] {
				return "", fmt.Errorf("部署范围中 %s 不属于本需求可写工程", service)
			}
		}
	}
	ctx = gitwork.WithTicket(gitwork.WithWorkspaceCheckoutRoot(ctx, root), issue.Title)
	var changed []domain.RepositoryContext
	var skipped []string
	for _, rc := range r.RepositoryContexts() {
		if rc.ReadOnly || rc.AlignOnly {
			skipped = append(skipped, rc.Name+"（只读）")
			continue
		}
		repo, ok := e.repo.Repository(rc.RepositoryID)
		if !ok || repo.ProjectID != project.ID || catalogURL(repo.CloneURL) != catalogURL(rc.CloneURL) || names[catalogURL(rc.CloneURL)] == "" || !allowed[rc.RepositoryID] || !existingDevelopmentBranch(rc) || rc.WorkBranch == repo.DefaultBranch || rc.WorkBranch == repo.IntegrateBranch || rc.WorkspaceDir != "" && !filepath.IsLocal(rc.WorkspaceDir) {
			return "", fmt.Errorf("%s 未通过需求、仓库或开发分支校验", rc.Name)
		}
		if !serviceIncluded(cfg.Services, names[catalogURL(rc.CloneURL)]) {
			skipped = append(skipped, names[catalogURL(rc.CloneURL)]+"（范围外）")
			continue
		}
		dir := repositoryWorkspacePath(root, rc)
		if os.Getenv("LOOPFORGE_IPAAS_LINKS") == "1" && names[catalogURL(rc.CloneURL)] != "member-python" {
			if err := e.requireLinkedBranch(issue, rc, names[catalogURL(rc.CloneURL)]); err != nil {
				return "", err
			}
		}
		dirty, err := gitwork.DeploymentChanges(ctx, dir)
		if err != nil {
			return "", fmt.Errorf("%s 无法确认变更范围，停止部署", rc.Name)
		}
		if !dirty {
			skipped = append(skipped, names[catalogURL(rc.CloneURL)]+"（未变更）")
			continue
		}
		changed = append(changed, rc)
	}
	if len(r.RepositoryContexts()) == 0 {
		return "", errors.New("缺少需求仓库")
	}
	report = fmt.Sprintf("## 测试环境部署 · %s\n项目 %s · 负责人 #%d · 运行 %s · 第 %d 次\n", issue.ID, project.ID, req.Actor, r.ID, attempt)
	report += fmt.Sprintf("每 %d 秒查询，%d 分钟超时。\n", cfg.IntervalSeconds, cfg.TimeoutMinutes)
	if len(skipped) > 0 {
		report += "\n跳过 " + strings.Join(skipped, "、") + "\n"
	}
	for _, rc := range changed {
		if ctx.Err() != nil {
			return "", ctx.Err()
		}
		dir := repositoryWorkspacePath(root, rc)
		sha, err := gitwork.PushForDeployment(withRepositoryGit(ctx, rc), dir, rc.CloneURL, rc.WorkBranch, "更新 "+names[catalogURL(rc.CloneURL)]+" · "+issue.ID, rc.RequireExistingWorkBranch)
		if err != nil {
			return report, fmt.Errorf("%s: %w", rc.Name, err)
		}
		plan = append(plan, plannedService{names[catalogURL(rc.CloneURL)], rc.WorkBranch, sha})
		target := deployTarget{URL: rc.CloneURL, Branch: rc.WorkBranch, SHA: sha}
		if names[catalogURL(rc.CloneURL)] == "member-python" {
			// Send only the committed build inputs, never the checkout, credentials or Compose file.
			target.Source, err = gitwork.RunOfflineWorkspaceGit(ctx, dir, "archive", "--format=tar", sha, "--", "app", "requirements.txt")
			if err != nil || len(target.Source) == 0 || len(target.Source) > 16<<20 {
				return report, errors.New("member-python 打包失败，请检查 app、requirements.txt 和 16 MiB 大小限制")
			}
		}
		req.Targets = append(req.Targets, target)
		notify(fmt.Sprintf("%s · %s · 已推送 %s", names[catalogURL(rc.CloneURL)], rc.WorkBranch, sha))
	}
	if len(req.Targets) > 0 {
		result, deployErr := deployBatch(ctx, socket, req, &results, notify)
		report += "\n" + result
		err = deployErr
		if err != nil {
			report += "\n\n" + err.Error()
			if cfg.AnalyzeFailure {
				report += "\n\n### 排查建议\n" + e.deploymentAdvice(ctx, ec, cfg, results)
			}
		}
	} else {
		report += "\n没有待部署变更。"
	}
	if !cfg.ReportOnly {
		if saveErr := e.repo.PutComment(domain.IssueComment{ID: fmt.Sprintf("deploy-%d", time.Now().UnixNano()), IssueID: issue.ID, AuthorType: "agent", AuthorID: "ipaas-release-engineer", Body: report}); saveErr != nil {
			notify("需求评论写入失败，请在运行记录查看部署报告")
		}
	}
	return report, err
}

func checkDeployGraph(wf domain.WorkflowDefinition, id string) error {
	hasSource := false
	for _, edge := range wf.Edges {
		if edge.Target == id {
			hasSource = true
			break
		}
	}
	if !hasSource {
		return errors.New("请将自动化部署连接在开发、评审和构建检查之后")
	}
	related := map[string]bool{id: true}
	for _, forward := range []bool{true, false} {
		seen := map[string]bool{id: true}
		stack := []string{id}
		for len(stack) > 0 {
			last := stack[len(stack)-1]
			stack = stack[:len(stack)-1]
			for _, edge := range wf.Edges {
				from, to := edge.Source, edge.Target
				if !forward {
					from, to = to, from
				}
				if from == last && !seen[to] {
					seen[to] = true
					related[to] = true
					stack = append(stack, to)
				}
			}
		}
	}
	for _, n := range wf.Nodes {
		if !related[n.ID] {
			return errors.New("请将所有并行分支接到部署前或部署后，避免与部署同时运行")
		}
		if n.ID != id && strings.TrimSpace(n.Script) == deployScript {
			return errors.New("每条 LOOP 只需一个自动化部署节点")
		}
	}
	return nil
}
