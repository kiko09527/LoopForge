package engine

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"math/big"
	"net"
	"os"
	"regexp"
	"slices"
	"strings"
	"time"

	"agentflow/internal/domain"
	"agentflow/internal/repo"
)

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
		if row.URL == url && row.Name != "member-python" {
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
				if old.ProjectID == issue.ProjectID && old.RepositoryID == repositoryID && old.State == "ready" && old.Branch == issue.WorkBranchForRepository(repositoryID) {
					return old, nil
				}
			}
			return empty, errors.New("已指定已有分支，请先核对原关联，不覆盖已有分支")
		}
	}
	n, err := rand.Int(rand.Reader, big.NewInt(9000))
	if err != nil {
		return empty, err
	}
	keyword := regexp.MustCompile("[^a-zA-Z0-9]").ReplaceAllString(issue.ProjectID, "") + fmt.Sprint(n.Int64()+1000)
	task, err := e.createLink(ctx, repo.IPaaSLink{ProjectID: issue.ProjectID, IssueID: issue.ID, Keyword: keyword}, issue.Title, "", "")
	if err != nil || repositoryID == "" {
		return task, err
	}
	branch, err := e.createLink(ctx, repo.IPaaSLink{ProjectID: issue.ProjectID, IssueID: issue.ID, RepositoryID: repositoryID, Service: service, Keyword: task.Keyword, TaskID: task.TaskID}, "", def.CloneURL, def.DefaultBranch)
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
