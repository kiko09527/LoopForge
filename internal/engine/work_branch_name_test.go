package engine

import (
	"context"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"agentflow/internal/domain"

	"agentflow/internal/repo"
)

// Chat workspaces and free collaboration runs have no issue to name their
// branch after; two opened in the same minute must still get their own.
func TestDefaultWorkBranchKeepsUnrelatedRunsApart(t *testing.T) {
	now := time.Date(2026, 10, 30, 19, 38, 9, 0, time.Local)
	a, b := defaultWorkBranch(0, "", now), defaultWorkBranch(0, "", now)
	if a == b || !strings.HasPrefix(a, "feature/fix-20261030-1938-") || !gitBranchName(a) {
		t.Fatalf("same-minute branches %q and %q", a, b)
	}
	if got := defaultWorkBranch(12, "", now); got != "feature/fix-issue-12-20261030-1938" {
		t.Fatalf("issue branch changed: %q", got)
	}
}

func gitBranchName(name string) bool {
	return exec.Command("git", "check-ref-format", "refs/heads/"+name).Run() == nil
}

func TestSOPWorkBranchNamingOverridesManualAndAI(t *testing.T) {
	const taken = "aicb/payment-timeout-retry"

	source := t.TempDir()
	testGit(t, source, "init", "-b", "main")
	testGit(t, source, "-c", "user.name=Test", "-c", "user.email=test@example.com", "commit", "--allow-empty", "-m", "base")
	testGit(t, source, "branch", taken)
	remote := filepath.Join(t.TempDir(), "origin.git")
	testGit(t, source, "clone", "--bare", ".", remote)
	oldHead := testGit(t, remote, "rev-parse", "refs/heads/"+taken)

	e, store := retryEngine(t)
	e.ConfigureExecution("branch-probe", "test", time.Minute, false)
	repository := domain.Repository{
		ID: "branch-probe", ProjectID: "platform", Name: "Example", CloneURL: remote, DefaultBranch: "main",
		WorkBranchNaming: &domain.WorkBranchNaming{Mode: domain.WorkBranchNamingAI, ExecutorID: "codebuddy", Model: "hy4std", Prompt: "Use aicb/ and lowercase English words"},
	}
	if err := store.PutRepository(repository); err != nil {
		t.Fatal(err)
	}
	wf := domain.WorkflowDefinition{
		ID: "branch-probe", Name: "Branch probe", SandboxProfileID: repo.DefaultSandboxProfileID,
		Nodes: []domain.WorkflowNode{{ID: "check", Name: "Check", Type: "script", Script: "true"}},
	}
	if err := store.PutWorkflow(wf); err != nil {
		t.Fatal(err)
	}
	e.GenerateSOPWorkBranch = func(context.Context, SOPWorkBranchRequest) (string, error) {
		t.Fatal("legacy generator invoked")
		return "", nil
	}
	r, err := e.StartWithRepositoriesContext(wf.ID, "test", []domain.RepositoryContext{{RepositoryID: repository.ID, Name: repository.Name, CloneURL: remote, BaseBranch: "main", WorkBranch: "manual", CreateNewWorkBranch: true}}, domain.TelemetryContext{ProjectID: repository.ProjectID, ResponsibleUserID: 1})
	if err != nil || r.Repository.WorkBranch != "Feature-origin-demo-owner-platform"+projectBranchDate(time.Now()) || !r.Repository.CreateNewWorkBranch {
		t.Fatalf("%+v %v", r.Repository, err)
	}
	workspace := t.TempDir()
	if err := prepareRepository(context.Background(), workspace, r.Repository); err != nil {
		t.Fatal(err)
	}
	if branch := testGit(t, workspace, "branch", "--show-current"); branch != r.Repository.WorkBranch {
		t.Fatal(branch)
	}
	if head := testGit(t, remote, "rev-parse", "refs/heads/"+taken); head != oldHead {
		t.Fatalf("existing branch head changed from %q to %q", oldHead, head)
	}
}

func TestSOPWorkBranchNamingStartsLeaseAfterGeneration(t *testing.T) {
	store, err := repo.OpenTest()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(store.Close)
	e := leaseEngine(t, store, "branch-lease")
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if err := e.Drain(ctx); err != nil {
			t.Error(err)
		}
	})
	repository := domain.Repository{
		ID: "branch-lease", ProjectID: "platform", Name: "example", LocalPath: t.TempDir(), DefaultBranch: "main",
		WorkBranchNaming: &domain.WorkBranchNaming{Mode: domain.WorkBranchNamingAI, ExecutorID: "codebuddy", Model: "hy4std"},
	}
	if err := store.PutRepository(repository); err != nil {
		t.Fatal(err)
	}
	workflow := domain.WorkflowDefinition{
		ID: "branch-lease", Name: "Branch lease", SandboxProfileID: repo.TestNativeSandboxID,
		Nodes: []domain.WorkflowNode{{ID: "check", Name: "Check", Type: "script", ScriptLanguage: "shell", Script: "true"}},
	}
	if err := store.PutWorkflow(workflow); err != nil {
		t.Fatal(err)
	}
	namedAt := time.Now().UTC()
	e.GenerateSOPWorkBranch = func(context.Context, SOPWorkBranchRequest) (string, error) {
		t.Fatal("legacy AI naming invoked")
		return "test-branch", nil
	}
	run, err := e.StartWithRepositoriesContext(workflow.ID, "Test", []domain.RepositoryContext{
		{RepositoryID: repository.ID, Name: repository.Name, LocalPath: repository.LocalPath, BaseBranch: repository.DefaultBranch},
	}, domain.TelemetryContext{ProjectID: "platform", ResponsibleUserID: 1})
	if err != nil {
		t.Fatal(err)
	}
	if namedAt.IsZero() || run.CreatedAt.Before(namedAt) || run.LeaseUntil.Before(namedAt.Add(e.leaseTTL)) {
		t.Fatalf("branch named at %v, run created at %v and leased until %v", namedAt, run.CreatedAt, run.LeaseUntil)
	}
}

func TestProjectWorkBranches(t *testing.T) {
	e, _ := retryEngine(t)
	repos := []domain.RepositoryContext{{Name: "fund"}, {Name: "member-python"}, {Name: "legacy", RequireExistingWorkBranch: true, WorkBranch: "old"}, {Name: "docs", ReadOnly: true}}
	ec := domain.TelemetryContext{ProjectID: "MPROJ", ResponsibleUserID: 1}
	if err := e.assignProjectBranches(context.Background(), ec, repos); err != nil {
		t.Fatal(err)
	}
	for _, r := range repos[:2] {
		if r.WorkBranch != "Feature-"+r.Name+"-demo-owner-MPROJ"+projectBranchDate(time.Now()) {
			t.Fatal(r)
		}
	}
	if repos[2].WorkBranch != "old" || repos[3].WorkBranch != "" {
		t.Fatal(repos)
	}
	ec.ResponsibleUserID = 0
	if e.assignProjectBranches(context.Background(), ec, repos) == nil {
		t.Fatal("missing user")
	}
}

func TestProjectBranchDate(t *testing.T) {
	midnight := time.Date(2026, 12, 27, 16, 0, 0, 0, time.UTC)
	if projectBranchDate(midnight) != "20261228" || projectBranchDate(midnight.Add(-time.Second)) != "20261227" {
		t.Fatal("expected Beijing calendar date")
	}
}

func TestRequirementBranchScope(t *testing.T) {
	e, store := retryEngine(t)
	issue := domain.Issue{ID: "numbered", ProjectID: "platform", Number: 12, Title: "demo", Status: "todo"}
	if err := store.PutIssue(issue); err != nil {
		t.Fatal(err)
	}
	ec := domain.TelemetryContext{ProjectID: issue.ProjectID, IssueID: issue.ID, ResponsibleUserID: 1}
	repos := []domain.RepositoryContext{{Name: "demo"}}
	if err := e.assignProjectBranches(context.Background(), ec, repos); err != nil || repos[0].WorkBranch != "Feature-demo-demo-owner-platformR12"+projectBranchDate(time.Now()) {
		t.Fatal(repos, err)
	}
	issue.ProjectID, issue.Number = "proj-vcs0", 1
	if got := issue.BranchScope() + projectBranchDate(time.Date(2026, 12, 28, 0, 0, 0, 0, time.UTC)); got != "projvcs0R120261228" {
		t.Fatal(got)
	}
}
