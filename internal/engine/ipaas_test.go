package engine

import (
	"agentflow/internal/domain"
	"agentflow/internal/gitwork"
	"agentflow/internal/repo"
	"agentflow/internal/runtime"
	"context"
	"encoding/json"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestDeploymentNodeFailsClosed(t *testing.T) {
	st, err := repo.OpenTest()
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	e := New(st, runtime.NewManagerWithLimit(t.TempDir(), 1))
	t.Setenv("LOOPFORGE_DEPLOY_SOCKET", "")
	n := domain.WorkflowNode{ID: "deploy", Type: "script", Script: deployScript, ScriptLanguage: "shell", MaxAttempts: 3}
	wf := domain.WorkflowDefinition{ID: "deployment", SandboxProfileID: "test-native", Nodes: []domain.WorkflowNode{n}}
	r := domain.Run{ID: "deploy-test", WorkflowID: wf.ID, WorkflowSnapshot: wf, Status: "running", Nodes: map[string]*domain.NodeRun{"deploy": {NodeID: "deploy", Status: "pending"}}}
	if err := st.PutRun(r); err != nil {
		t.Fatal(err)
	}
	if _, err := e.acquireLease(r); err != nil {
		t.Fatal(err)
	}
	e.executeNode(context.Background(), r.ID, wf, n)
	result, _ := st.RunState(r.ID)
	nr := result.Nodes["deploy"]
	if nr.Status != "failed" || nr.Attempt != 1 || !strings.Contains(nr.Error, "部署服务") {
		t.Fatal(nr.Status, nr.Error)
	}
}

func TestDeploymentBatch(t *testing.T) {
	for _, success := range []bool{true, false} {
		socket := filepath.Join(t.TempDir(), "s")
		l, err := net.Listen("unix", socket)
		if err != nil {
			t.Fatal(err)
		}
		defer l.Close()
		go func() {
			c, err := l.Accept()
			if err != nil {
				return
			}
			defer c.Close()
			var req deployRequest
			if json.NewDecoder(c).Decode(&req) != nil || req.Actor != 1 {
				return
			}
			enc := json.NewEncoder(c)
			enc.Encode(map[string]string{"Progress": "started"})
			enc.Encode(map[string]any{"Success": success, "Report": "report"})
		}()
		var progress string
		out, err := deployBatch(context.Background(), socket, deployRequest{Actor: 1}, new(json.RawMessage), func(s string) { progress = s })
		if out != "report" || progress != "started" || (err == nil) != success {
			t.Fatal(out, progress, err)
		}
	}
}

func TestDeploymentGraph(t *testing.T) {
	wf := domain.WorkflowDefinition{Nodes: []domain.WorkflowNode{{ID: "a"}, {ID: "b"}, {ID: "deploy", Script: deployScript}, {ID: "test"}}, Edges: []domain.WorkflowEdge{{Source: "a", Target: "deploy"}, {Source: "deploy", Target: "test"}}}
	if checkDeployGraph(wf, "deploy") == nil {
		t.Fatal("independent branch accepted")
	}
	wf.Edges = append(wf.Edges, domain.WorkflowEdge{Source: "b", Target: "deploy"})
	if err := checkDeployGraph(wf, "deploy"); err != nil {
		t.Fatal(err)
	}
	r := domain.Run{Nodes: map[string]*domain.NodeRun{"a": {Status: "succeeded"}, "b": {Status: "running"}, "deploy": {Status: "failed"}, "test": {Status: "pending"}}}
	for _, status := range []string{"running", "pending", "failed", "succeeded"} {
		r.Nodes["b"].Status = status
		if ready, _, _ := nodeReadiness(wf, r, wf.Nodes[2]); ready != (status == "succeeded") {
			t.Fatal("upstream status", status, ready)
		}
	}
	if ready, _, _ := nodeReadiness(wf, r, wf.Nodes[3]); ready {
		t.Fatal("failed deployment released tests")
	}
	r.Nodes["deploy"].Status = "succeeded"
	if ready, _, _ := nodeReadiness(wf, r, wf.Nodes[3]); !ready {
		t.Fatal("tests not released")
	}
}

func TestDeploymentIssueEndToEnd(t *testing.T) {
	for _, name := range []string{"demo", "member-python"} {
		t.Run(name, func(t *testing.T) { testDeploymentIssue(t, name) })
	}
}

func testDeploymentIssue(t *testing.T, name string) {
	st, err := repo.OpenTest()
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	check := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	root := t.TempDir()
	remote := filepath.Join(root, name+".git")
	dir := filepath.Join(root, name)
	testGit(t, root, "init", "--bare", remote)
	testGit(t, root, "init", "-b", "master", dir)
	testGit(t, dir, "config", "user.name", "test")
	testGit(t, dir, "config", "user.email", "test@example.com")
	testGit(t, dir, "commit", "--allow-empty", "-m", "initial")
	testGit(t, dir, "remote", "add", "origin", remote)
	testGit(t, dir, "push", "origin", "master")
	testGit(t, dir, "checkout", "-b", "feature/example")
	check(gitwork.RecordBaseline(dir, "master"))
	check(os.WriteFile(filepath.Join(dir, "file"), []byte("content"), 0600))
	if name == "member-python" {
		check(os.Mkdir(filepath.Join(dir, "app"), 0700))
		check(os.WriteFile(filepath.Join(dir, "app", "main.py"), []byte("print(1)"), 0600))
		check(os.WriteFile(filepath.Join(dir, "requirements.txt"), nil, 0600))
	}
	cat := filepath.Join(root, "catalog")
	catalog, _ := json.Marshal([]map[string]string{{"url": remote, "name": name}})
	check(os.WriteFile(cat, catalog, 0600))
	t.Setenv("LOOPFORGE_REPOSITORY_CATALOG_FILE", cat)
	check(st.PutUser(domain.User{ID: 801, LoginName: "release-test"}))
	check(st.PutProject(domain.Project{ID: "example", Key: "EXAMPLE", Name: "Example", OwnerID: 801}))
	check(st.PutRepository(domain.Repository{ID: name, ProjectID: "example", Name: name, CloneURL: remote, DefaultBranch: "master"}))
	check(st.PutIssue(domain.Issue{ID: "issue", ProjectID: "example", Title: "KHJZ-654321 示例需求", Status: "in_progress", RepositoryID: name}))
	socket := filepath.Join(root, "s")
	t.Setenv("LOOPFORGE_DEPLOY_SOCKET", socket)
	l, err := net.Listen("unix", socket)
	check(err)
	defer l.Close()
	requests := make(chan deployRequest, 1)
	go func() {
		c, err := l.Accept()
		if err != nil {
			return
		}
		defer c.Close()
		var req deployRequest
		if json.NewDecoder(c).Decode(&req) != nil {
			return
		}
		requests <- req
		json.NewEncoder(c).Encode(map[string]any{"Success": true, "Report": "pipeline ok"})
	}()
	e := New(st, runtime.NewManagerWithLimit(t.TempDir(), 1))
	n := domain.WorkflowNode{ID: "deploy", Type: "script", Script: deployScript}
	wf := domain.WorkflowDefinition{Nodes: []domain.WorkflowNode{{ID: "check"}, n}, Edges: []domain.WorkflowEdge{{Source: "check", Target: "deploy"}}}
	r := domain.Run{ID: "run", ExecutionContext: domain.TelemetryContext{ProjectID: "example", IssueID: "issue", ResponsibleUserID: 801}, Nodes: map[string]*domain.NodeRun{"check": {Status: "succeeded"}}, Repository: domain.RepositoryContext{RepositoryID: name, WorkspaceDir: name, CloneURL: remote, Name: name, WorkBranch: "feature/example", BaseBranch: "master"}}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	n.Deployment = &domain.DeploymentSettings{IntervalSeconds: 23, TimeoutMinutes: 1}
	outputs := newReportedOutputs(nil)
	r.Nodes["check"].Status = "failed"
	if _, err := e.deployIssue(ctx, r, wf, n, root, 1, newReportedOutputs(nil), func(string) {}); err == nil || !strings.Contains(err.Error(), "上游") {
		t.Fatal("failed upstream accepted", err)
	}
	r.Nodes["check"].Status = "succeeded"
	out, err := e.deployIssue(ctx, r, wf, n, root, 1, outputs, func(string) {})
	check(err)
	if !strings.Contains(out, "pipeline ok") || len(st.Comments("issue")) != 1 {
		t.Fatal(out)
	}
	if subject := testGit(t, remote, "log", "-1", "--format=%s", "feature/example"); !strings.HasPrefix(subject, "KHJZ-654321:") {
		t.Fatal(subject)
	}
	request := <-requests
	if len(request.Targets) != 1 || (len(request.Targets[0].Source) > 0) != (name == "member-python") {
		t.Fatal("wrong build inputs")
	}
	if name == "member-python" && !strings.Contains(string(request.Targets[0].Source), "comment="+request.Targets[0].SHA) {
		t.Fatal("archive revision mismatch")
	}
	_, n.ArtifactOutputs, err = deploymentConfig(n)
	check(err)
	downstream := domain.WorkflowNode{ID: "test", Type: "script", Script: "true"}
	wf.Nodes = []domain.WorkflowNode{wf.Nodes[0], n, downstream}
	wf.Edges = append(wf.Edges, domain.WorkflowEdge{Source: n.ID, Target: downstream.ID, When: "success"})
	r.Nodes[n.ID] = &domain.NodeRun{NodeID: n.ID, Status: "succeeded", Attempt: 1}
	r.Nodes[downstream.ID] = &domain.NodeRun{NodeID: downstream.ID, Status: "pending"}
	check(validateArtifactOutputs(outputs, r, n))
	r.Artifacts, err = collectArtifactsMode(outputs, r, n, out, false)
	check(err)
	_, selected, _ := selectArtifactInputs(wf, downstream, r)
	found := map[string]bool{}
	for _, v := range selected {
		found[v.Name] = true
	}
	if !found["deploy-plan"] || !found["deploy-result"] || !found["deploy-report"] {
		t.Fatal(found)
	}
	if ready, _, _ := nodeReadiness(wf, r, downstream); !ready {
		t.Fatal("tests blocked after success")
	}
	for _, path := range []string{"deploy/plan.json", "deploy/result.json", "deploy/report.md"} {
		data, err := outputs.readFile(path)
		check(err)
		if len(data) == 0 || strings.HasSuffix(path, "json") && !json.Valid(data) {
			t.Fatal(path)
		}
	}
	if request.IntervalSeconds != 23 || request.TimeoutMinutes != 1 || len(request.Targets) != 1 || request.Targets[0].SHA != testGit(t, remote, "rev-parse", "feature/example") {
		t.Fatal(request)
	}
}

func TestDeploymentSettings(t *testing.T) {
	n := domain.WorkflowNode{ID: "release", Type: "script", Script: deployScript}
	c, a, err := deploymentConfig(n)
	if err != nil || c.IntervalSeconds != 20 || c.TimeoutMinutes != 12 {
		t.Fatal(c, err)
	}
	n.Deployment = &c
	n.ArtifactOutputs = a
	c.IntervalSeconds = 23
	c.TimeoutMinutes = 1
	c.Services = "fund, ump"
	c.Prompt = "检查超时"
	a[2].Path = "deploy/test/summary.md"
	raw, err := json.Marshal(domain.WorkflowDefinition{Nodes: []domain.WorkflowNode{n}})
	var wf domain.WorkflowDefinition
	if err != nil || json.Unmarshal(raw, &wf) != nil || *wf.Nodes[0].Deployment != c {
		t.Fatal(string(raw))
	}
	if err := validateNode("wf", wf.Nodes[0]); err != nil {
		t.Fatal(err)
	}
	if !serviceIncluded(c.Services, "ump") || serviceIncluded(c.Services, "u") {
		t.Fatal(c.Services)
	}
	out := newReportedOutputs(nil)
	recordDeployment(out, a, c, nil, nil, "timeout", context.DeadlineExceeded)
	for _, name := range []string{"deploy/test/summary.md", "deploy/error.md"} {
		if data, err := out.readFile(name); err != nil || string(data) != "timeout" {
			t.Fatal(name, err)
		}
	}
	for _, v := range [][2]int{{0, 1}, {61, 1}, {20, 61}, {300, 0}, {301, 60}} {
		c.IntervalSeconds, c.TimeoutMinutes = v[0], v[1]
		if validateNode("wf", n) == nil {
			t.Fatal(v)
		}
	}
	c.IntervalSeconds, c.TimeoutMinutes = 20, 12
	for _, path := range []string{"../x.md", "deploy/../x.md", "deploy/error.md", "deploy/result.json"} {
		a[2].Path = path
		if validateNode("wf", n) == nil {
			t.Fatal(path)
		}
	}
}
