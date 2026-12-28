package engine

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"os"
	"slices"
	"strings"
	"time"

	"agentflow/internal/domain"
	"agentflow/internal/repo"
)

// Preserve scheme, authority and namespace. Only the optional Git suffix and
// terminal slash are aliases of a catalog entry.
func catalogURL(raw string) string {
	return strings.TrimSuffix(strings.TrimRight(strings.TrimSpace(raw), "/"), ".git")
}

func managedService(url string) (string, error) {
	if os.Getenv("LOOPFORGE_IPAAS_LINKS") != "1" || url == "" {
		return "", nil
	}
	data, err := os.ReadFile(os.Getenv("LOOPFORGE_REPOSITORY_CATALOG_FILE"))
	var rows []struct{ URL, Name string }
	if err != nil || json.Unmarshal(data, &rows) != nil {
		return "", errors.New("无法读取 iPaaS 工程清单")
	}
	for _, row := range rows {
		if catalogURL(row.URL) == catalogURL(url) && row.Name != "member-python" {
			return row.Name, nil
		}
	}
	return "", nil
}

type linkReply struct {
	ID            int64
	Branch, Error string
	Rejected      bool
}

func callLink(ctx context.Context, link repo.IPaaSLink, title, url, base string) (linkReply, error) {
	var result linkReply
	ctx, cancel := context.WithTimeout(ctx, 45*time.Second)
	defer cancel()
	conn, err := (&net.Dialer{Timeout: 4 * time.Second}).DialContext(ctx, "unix", os.Getenv("LOOPFORGE_DEPLOY_SOCKET"))
	if err != nil {
		return linkReply{Rejected: true}, errors.New("无法连接 iPaaS 服务")
	}
	defer conn.Close()
	stop := context.AfterFunc(ctx, func() { conn.Close() })
	defer stop()
	req := map[string]any{"Link": link, "Title": title, "URL": url, "Base": base}
	if json.NewEncoder(conn).Encode(req) != nil || json.NewDecoder(conn).Decode(&result) != nil {
		return result, errors.New("请求结果未确认，请核对 iPaaS 记录")
	}
	if result.Error != "" {
		return result, errors.New(result.Error)
	}
	if result.ID <= 0 {
		return result, errors.New("iPaaS 未返回有效编号，请核对记录")
	}
	return result, nil
}

// An empty repository ID requests the task alone. A branch depends on the
// committed task record; it never creates a second task for another repository.
func (e *Engine) LinkIssue(ctx context.Context, issueID, repositoryID string) (repo.IPaaSLink, error) {
	var empty repo.IPaaSLink
	if os.Getenv("LOOPFORGE_IPAAS_LINKS") != "1" || os.Getenv("LOOPFORGE_DEPLOY_SOCKET") == "" {
		return empty, errors.New("未启用 iPaaS 任务关联")
	}
	issue, ok := e.repo.Issue(issueID)
	if !ok || issue.ProjectID == "" || issue.Completed() || issue.DeliveryLocked() || issue.Status == "cancelled" {
		return empty, errors.New("需要有效的未关闭需求")
	}
	var service string
	var def domain.Repository
	if repositoryID != "" {
		def, ok = e.repo.Repository(repositoryID)
		if !ok || def.ProjectID != issue.ProjectID {
			return empty, errors.New("工程不属于当前项目")
		}
		var err error
		service, err = managedService(def.CloneURL)
		if err != nil {
			return empty, err
		}
		if service == "" || def.DefaultBranch != "master" {
			return empty, errors.New("该工程不适用 iPaaS 分支管理")
		}
		if issue.WorkBranchForRepository(repositoryID) != "" {
			links, err := e.repo.IPaaSLinks([]domain.Issue{issue})
			if err != nil {
				return empty, err
			}
			for _, old := range links[issue.ID] {
				if linkedBranch(links[issue.ID], issue, repositoryID, service, issue.WorkBranchForRepository(repositoryID), old) {
					return old, nil
				}
			}
			return empty, errors.New("已指定已有分支，请先核对原关联，不覆盖已有分支")
		}
	}
	scope := issue.BranchScope()
	if scope == "" {
		return empty, errors.New("缺少有效项目标识或需求编号，无法生成分支名")
	}
	keyword := scope + projectBranchDate(time.Now())
	task, err := e.createLink(ctx, repo.IPaaSLink{ProjectID: issue.ProjectID, IssueID: issue.ID, Keyword: keyword}, issue.Title, "", "")
	if err != nil || repositoryID == "" {
		return task, err
	}
	branch, err := e.createLink(ctx, repo.IPaaSLink{ProjectID: issue.ProjectID, IssueID: issue.ID, RepositoryID: repositoryID, Service: service, Keyword: keyword, TaskID: task.TaskID}, "", def.CloneURL, def.DefaultBranch)
	if err != nil {
		return branch, err
	}
	_, err = e.repo.PatchIssue(issue.ID, func(i *domain.Issue) error {
		if i.ProjectID != issue.ProjectID {
			return errors.New("需求项目已变更")
		}
		old := i.WorkBranchForRepository(repositoryID)
		if old != "" && old != branch.Branch {
			return errors.New("已有分支已变更，保留原值")
		}
		ids := i.EffectiveRepositoryIDs()
		if i.RepositoryBranches == nil {
			i.RepositoryBranches = map[string]string{}
			if len(ids) == 1 && i.BaseBranch != "" {
				i.RepositoryBranches[ids[0]] = i.BaseBranch
			}
		}
		if !slices.Contains(ids, repositoryID) {
			ids = append(ids, repositoryID)
		}
		i.RepositoryIDs = ids
		if i.RepositoryID == "" {
			i.RepositoryID = ids[0]
		}
		i.RepositoryBranches[repositoryID] = branch.Branch
		i.BaseBranch = ""
		return nil
	})
	return branch, err
}

func (e *Engine) createLink(ctx context.Context, v repo.IPaaSLink, title, url, base string) (repo.IPaaSLink, error) {
	link, claimed, err := e.repo.ClaimIPaaSLink(v)
	if err != nil || !claimed {
		return link, err
	}
	response, err := callLink(ctx, link, title, url, base)
	link.State = "unknown"
	if response.Rejected {
		link.State = "rejected"
	}
	if err == nil {
		if link.RepositoryID == "" {
			link.TaskID = response.ID
			link.State = "ready"
		} else if domain.ValidNewWorkBranchName(response.Branch) && strings.HasPrefix(response.Branch, "Feature-"+link.Service+"-") && strings.HasSuffix(response.Branch, "-"+link.Keyword) {
			link.BranchID = response.ID
			link.Branch = response.Branch
			link.State = "ready"
		} else {
			err = errors.New("分支名称与请求不匹配，需核对 iPaaS")
		}
	}
	if saveErr := e.repo.FinishIPaaSLink(link); saveErr != nil {
		return link, saveErr
	}
	return link, err
}

// Older tasks can have both legacy and newly numbered branch receipts.
func matchesBranchKeyword(issue domain.Issue, task, branch repo.IPaaSLink) bool {
	if task.Keyword == branch.Keyword {
		return true
	}
	if !strings.HasSuffix(branch.Branch, "-"+branch.Keyword) {
		return false
	}
	for _, prefix := range []string{issue.BranchScope(), issue.BranchProjectKey()} {
		if date, ok := strings.CutPrefix(branch.Keyword, prefix); ok && prefix != "" {
			if _, err := time.Parse("20060102", date); err == nil {
				return true
			}
		}
	}
	return false
}

// Both receipts must refer to this requirement, service and task.
func linkedBranch(rows []repo.IPaaSLink, issue domain.Issue, id, service, branch string, b repo.IPaaSLink) bool {
	if b.ProjectID != issue.ProjectID || b.IssueID != issue.ID || b.RepositoryID != id || b.Service != service || b.State != "ready" || b.BranchID <= 0 || b.TaskID <= 0 || b.Branch != branch || branch == "" {
		return false
	}
	for _, task := range rows {
		if task.ProjectID == issue.ProjectID && task.IssueID == issue.ID && task.RepositoryID == "" && task.State == "ready" && task.TaskID == b.TaskID && matchesBranchKeyword(issue, task, b) {
			return true
		}
	}
	return false
}

func (e *Engine) requireLinkedBranch(issue domain.Issue, r domain.RepositoryContext, service string) error {
	rows, err := e.repo.IPaaSLinks([]domain.Issue{issue})
	if err != nil {
		return err
	}
	for _, b := range rows[issue.ID] {
		if linkedBranch(rows[issue.ID], issue, r.RepositoryID, service, r.WorkBranch, b) && issue.WorkBranchForRepository(r.RepositoryID) == r.WorkBranch {
			return nil
		}
	}
	return fmt.Errorf("%s 分支 %q 未关联当前需求的 iPaaS 任务，请先通过 iPaaS 创建并关联分支", service, r.WorkBranch)
}

// Also guard resumed runs whose repository snapshots predate the link policy.
func (e *Engine) checkRunBranchLinks(run domain.Run) (bool, error) {
	ec := run.ExecutionContext
	if os.Getenv("LOOPFORGE_IPAAS_LINKS") != "1" || ec.ProjectID == "" || ec.IsEvolutionReplay() || ec.IssueID == "" {
		return false, nil
	}
	managed := false
	for _, rc := range run.RepositoryContexts() {
		if rc.ReadOnly || rc.AlignOnly {
			continue
		}
		service, err := managedService(rc.CloneURL)
		if err != nil {
			return false, err
		}
		if service == "" {
			continue
		}
		managed = true
		issue, ok := e.repo.Issue(ec.IssueID)
		if !ok || issue.ProjectID != ec.ProjectID || !rc.RequireExistingWorkBranch || rc.CreateNewWorkBranch {
			return true, fmt.Errorf("%s 未绑定 iPaaS 已有开发分支，请从需求重新派发，不可继续旧运行", service)
		}
		if err := e.requireLinkedBranch(issue, rc, service); err != nil {
			return true, err
		}
	}
	return managed, nil
}
