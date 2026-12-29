package httpapi

import (
	"agentflow/internal/domain"
	"bytes"
	"context"
	"encoding/json"
	"github.com/gin-gonic/gin"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestDevEnvironment(t *testing.T) {
	h, u := workbenchFixture(t)
	d := &devEnvironmentHandlers{assistantHandlers: h, instances: map[devKey]devInstance{}}
	dir := t.TempDir()
	file := filepath.Join(dir, "catalog")
	t.Setenv("LOOPFORGE_REPOSITORY_CATALOG_FILE", file)
	if err := os.WriteFile(file, []byte(`[{"name":"scrm-system","url":"https://example.org/team/scrm-system.git"},{"name":"huiyuan-system","url":"https://example.org/team/huiyuan-system.git"}]`), 0600); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"scrm-system", "huiyuan-system"} {
		if err := h.repo.PutRepository(domain.Repository{ID: name, Name: name, ProjectID: "workbench", CloneURL: "https://example.org/team/" + name, DefaultBranch: "master"}); err != nil {
			t.Fatal(err)
		}
	}
	issue := domain.Issue{ID: "need1", ProjectID: "workbench", Title: "test", Status: "todo", RepositoryIDs: []string{"scrm-system"}, RepositoryBranches: map[string]string{"scrm-system": "Feature-R1"}}
	if err := h.repo.PutIssue(issue); err != nil {
		t.Fatal(err)
	}
	if err := h.repo.PutAssistantSession(u.ID, domain.AssistantSession{ID: "chat-demo", ProjectID: "workbench", IssueID: issue.ID}); err != nil {
		t.Fatal(err)
	}
	call := func(method, body string, code int) string {
		c, r := workbenchContext(u, method, "/api/assistant/sessions/chat-demo/dev-environment", bytes.NewBufferString(body))
		c.Params = gin.Params{{Key: "id", Value: "chat-demo"}}
		d.handle(c)
		if r.Code != code {
			t.Fatalf("%d %s", r.Code, r.Body.String())
		}
		return r.Body.String()
	}
	var res struct{ Apps []devApp }
	if err := json.Unmarshal([]byte(call("GET", "", 200)), &res); err != nil || len(res.Apps) != 3 || res.Apps[0].Branch != "Feature-R1" || res.Apps[1].Branch != "master" || res.Apps[2].Repository != "" {
		t.Fatal(res, err)
	}
	call("POST", `{"issue":"other","name":"scrm-system","operation":"start","branch":"master"}`, 409)
	call("POST", `{"issue":"need1","name":"scrm-system","operation":"start","branch":"--upload-pack"}`, 409)
	call("POST", `{"issue":"need1","name":"benefit-app","operation":"start","branch":"master"}`, 409)
	for i := range 5 {
		d.instances[devKey{User: u.ID + int64(i) + 1, Project: "workbench", Issue: "need1", Session: "chat-demo", Name: "scrm-system"}] = devInstance{Branch: "other-private"}
	}
	if strings.Contains(call("GET", "", 200), "other-private") {
		t.Fatal("leaked another user")
	}
}
func TestDevCheckout(t *testing.T) {
	root := t.TempDir()
	remote := t.TempDir()
	git := func(dir string, args ...string) {
		cmd := exec.Command("git", args...)
		cmd.Dir = dir
		if b, e := cmd.CombinedOutput(); e != nil {
			t.Fatalf("%s %v", b, e)
		}
	}
	git(remote, "init", "-b", "master")
	git(remote, "-c", "user.name=Test", "-c", "user.email=test@example.org", "commit", "--allow-empty", "-m", "base")
	git(remote, "branch", "Feature-R1")
	a := devApp{Name: "demo", Remote: remote}
	first, err := devCheckout(context.Background(), root, a, "Feature-R1")
	if err != nil {
		t.Fatal(err)
	}
	f := filepath.Join(root, first, "unsaved.js")
	if err = os.WriteFile(f, []byte("pending"), 0600); err != nil {
		t.Fatal(err)
	}
	other, err := devCheckout(context.Background(), root, a, "master")
	if err != nil || first == other {
		t.Fatal(other, err)
	}
	again, err := devCheckout(context.Background(), root, a, "Feature-R1")
	if err != nil || again != first {
		t.Fatal(again, err)
	}
	if b, err := os.ReadFile(f); err != nil || string(b) != "pending" {
		t.Fatal(err)
	}
}
