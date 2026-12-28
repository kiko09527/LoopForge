package engine

import (
	"agentflow/internal/domain"
	"agentflow/internal/repo"
	"context"
	"encoding/json"
	"net"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestIPaaSBranchReusesTask(t *testing.T) {
	e, s := retryEngine(t)
	dir := t.TempDir()
	socket := filepath.Join(dir, "s")
	ln, err := net.Listen("unix", socket)
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	t.Setenv("LOOPFORGE_DEPLOY_SOCKET", socket)
	t.Setenv("LOOPFORGE_IPAAS_LINKS", "1")
	t.Setenv("LOOPFORGE_REPOSITORY_CATALOG_FILE", filepath.Join(dir, "list"))
	var defs []domain.Repository
	for _, name := range []string{"one", "two"} {
		def := domain.Repository{ID: name, Name: name, CloneURL: "https://example.org/" + name, ProjectID: "platform", DefaultBranch: "master"}
		if err := s.PutRepository(def); err != nil {
			t.Fatal(err)
		}
		defs = append(defs, def)
	}
	if err := os.WriteFile(filepath.Join(dir, "list"), []byte(`[{"name":"one","url":"https://example.org/one.git"},{"name":"two","url":"https://example.org/two.git"}]`), 0600); err != nil {
		t.Fatal(err)
	}
	var calls atomic.Int32
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			var req struct {
				Link struct {
					Service, Keyword string
					TaskID           int64
				}
			}
			json.NewDecoder(c).Decode(&req)
			calls.Add(1)
			resp := linkReply{ID: 45}
			if req.Link.Service != "" {
				if req.Link.TaskID != 45 {
					resp.Error = "missing task"
				}
				resp.ID = 78
				resp.Branch = "Feature-" + req.Link.Service + "-owner-" + req.Link.Keyword
			}
			json.NewEncoder(c).Encode(resp)
			c.Close()
		}
	}()
	issue := domain.Issue{ID: "issue1", Number: 12, ProjectID: "platform", Title: "test", Kind: "requirement", Source: "local", Status: "todo"}
	if err := s.PutIssue(issue); err != nil {
		t.Fatal(err)
	}
	if err := s.PutProject(domain.Project{ID: "other", Name: "Other"}); err != nil {
		t.Fatal(err)
	}
	if err := s.PutRepository(domain.Repository{ID: "foreign", Name: "one", ProjectID: "other", DefaultBranch: "master", CloneURL: defs[0].CloneURL}); err != nil {
		t.Fatal(err)
	}
	if _, err := e.LinkIssue(context.Background(), issue.ID, "foreign"); err == nil || calls.Load() != 0 {
		t.Fatal("cross-project write")
	}
	for _, id := range []string{"one", "", "one", "two", "two"} {
		v, err := e.LinkIssue(context.Background(), issue.ID, id)
		if err != nil || v.TaskID != 45 || v.Keyword != "platformR12"+projectBranchDate(time.Now()) {
			t.Fatalf("%+v %v", v, err)
		}
	}
	stored, _ := s.Issue(issue.ID)
	if len(stored.RepositoryBranches) != 2 || calls.Load() != 3 {
		t.Fatalf("%v %d", stored.RepositoryBranches, calls.Load())
	}
	links, err := s.IPaaSLinks([]domain.Issue{stored})
	if err != nil || len(links[issue.ID]) != 3 {
		t.Fatal(links, err)
	}
	for _, def := range defs {
		repos := []domain.RepositoryContext{{RepositoryID: def.ID, CloneURL: def.CloneURL}}
		if err := e.assignProjectBranches(context.Background(), domain.TelemetryContext{IssueID: issue.ID, ProjectID: issue.ProjectID}, repos); err != nil || !repos[0].RequireExistingWorkBranch || repos[0].WorkBranch != stored.RepositoryBranches[def.ID] {
			t.Fatal(repos, err)
		}
	}
	ec := domain.TelemetryContext{IssueID: issue.ID, ProjectID: issue.ProjectID}
	rc := domain.RepositoryContext{RepositoryID: "one", CloneURL: defs[0].CloneURL + ".git/", WorkBranch: stored.RepositoryBranches["one"], RequireExistingWorkBranch: true}
	if err := e.assignProjectBranches(context.Background(), ec, []domain.RepositoryContext{rc}); err != nil {
		t.Fatal(err)
	}
	run := domain.Run{ExecutionContext: ec, Repositories: []domain.RepositoryContext{rc}}
	if managed, err := e.checkRunBranchLinks(run); !managed || err != nil {
		t.Fatal(managed, err)
	}
	run.Repositories[0].RequireExistingWorkBranch = false
	if _, err := e.checkRunBranchLinks(run); err == nil {
		t.Fatal("legacy run continued")
	}
	rc.WorkBranch = "Feature-one-user-manual1234"
	if err := e.assignProjectBranches(context.Background(), ec, []domain.RepositoryContext{rc}); err == nil || !strings.Contains(err.Error(), "iPaaS") {
		t.Fatal("unlinked branch accepted", err)
	}
	for _, url := range []string{"https://elsewhere.org/one", "https://example.org/other/one.git", "https://example.org/One", "https://example.org/one.git?ref=x"} {
		if service, err := managedService(url); err != nil || service != "" {
			t.Fatal("wrong repository", url, service, err)
		}
	}
	if calls.Load() != 3 {
		t.Fatal("duplicate API call")
	}
}

func TestIPaaSBranchDateReservations(t *testing.T) {
	_, s := retryEngine(t)
	task := repo.IPaaSLink{ProjectID: "platform", Keyword: "platform1234"}
	b := repo.IPaaSLink{ProjectID: "platform", IssueID: "a", RepositoryID: "one", Service: "one", Keyword: "platform20261228", Branch: "Feature-one-user-platform20261228"}
	issue := domain.Issue{ProjectID: "platform", Number: 1}
	if !matchesBranchKeyword(issue, task, b) {
		t.Fatal("older task must support a new dated branch")
	}
	b.Keyword = "platformR120261228"
	b.Branch = "Feature-one-user-" + b.Keyword
	if !matchesBranchKeyword(issue, task, b) {
		t.Fatal("old task rejected a new requirement branch")
	}
	issue.Number = 2
	if matchesBranchKeyword(issue, task, b) {
		t.Fatal("wrong requirement number accepted")
	}
	if _, ok, err := s.ClaimIPaaSLink(b); err != nil || !ok {
		t.Fatal(err)
	}
	b.IssueID = "b"
	if _, ok, err := s.ClaimIPaaSLink(b); err == nil || ok {
		t.Fatal("duplicate branch reserved")
	}
	b.Keyword = "platformR220261228"
	b.Branch = "Feature-one-user-" + b.Keyword
	if _, ok, err := s.ClaimIPaaSLink(b); err != nil || !ok {
		t.Fatal("distinct requirement blocked", err)
	}
}
