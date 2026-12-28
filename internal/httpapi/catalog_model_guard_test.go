package httpapi

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"agentflow/internal/domain"
	"agentflow/internal/engine"
	"agentflow/internal/repo"
	"agentflow/internal/runtime"
	"agentflow/internal/tracker"
)

func TestModelGuardSharedAndPersonal(t *testing.T) {
	h, u := workbenchFixture(t)
	srv, err := repo.StartFlashRelay(h.repo, "https://example.invalid/v1", "dummy-key", "workbench", "team-current")
	if err != nil {
		t.Fatal(err)
	}
	defer srv.Close()
	h.engine = engine.New(h.repo, runtime.NewManager(t.TempDir()))
	h.api = New(h.repo, h.engine, tracker.NewService(), "", "")
	ctx := withAssistantExecMode(context.Background(), assistantExecMode{AutoWrite: true})
	call := func(tool string, body any) (string, error) {
		return h.callAssistantPlatform(ctx, u, "workbench", assistantMCPCall{Tool: tool, Arguments: map[string]any{"body": body, "query": map[string]any{"builtin": "1"}}})
	}
	out, err := call("executor_models_list", nil)
	var cats map[string]executorModelCatalog
	if err != nil || json.Unmarshal([]byte(out), &cats) != nil || strings.Contains(out, "dummy-key") {
		t.Fatal(err, "catalog failure")
	}
	cat := cats["dsh"]
	if !cat.Configured || cat.Personal || cat.CustomModel || cat.Source != "shared" || len(cat.Models) != 1 || cat.Models[0].ID != "team-current" {
		t.Fatal(cat)
	}
	role := domain.AgentDefinition{ID: "role-sdk", Name: "Baseline", ProjectID: "workbench", ExecutorID: "dsh", Model: "deepseek-v4-pro"}
	toBody := func(v any) map[string]any {
		raw, _ := json.Marshal(v)
		var b map[string]any
		json.Unmarshal(raw, &b)
		return b
	}
	reject := func(tool string, v any) {
		t.Helper()
		if _, err := call(tool, toBody(v)); err == nil || !strings.Contains(err.Error(), "team-current") {
			t.Fatalf("%s %v", tool, err)
		}
	}
	reject("agents_save", role)
	if _, ok := h.repo.Agent(role.ID); ok {
		t.Fatal("saved invalid role")
	}
	if err := h.repo.PutAgent(role); err != nil {
		t.Fatal(err)
	}
	wf := domain.WorkflowDefinition{ID: "loop-sdk", ProjectID: "workbench", Name: "SDK", AutoSelectSandbox: true, Nodes: []domain.WorkflowNode{{ID: "baseline", Name: "Baseline", Type: "agent", AgentID: role.ID}}}
	reject("workflows_save", wf)
	if _, ok := h.repo.Workflow(wf.ID); ok {
		t.Fatal("saved invalid workflow")
	}
	c := &catalogHandlers{deps: h.deps}
	raw, _ := json.Marshal(wf)
	session := &AgentToolSession{User: u, ProjectID: "workbench", ctx: ctx}
	if err := c.checkDesignerModels(session, []assistantDraft{{Tool: "workflows_save", Body: raw}}); err == nil || !strings.Contains(err.Error(), "baseline") {
		t.Fatal(err)
	}
	role.Model = "team-current"
	if _, err := call("agents_save", toBody(role)); err != nil {
		t.Fatal(err)
	}
	if _, err := call("workflows_save", toBody(wf)); err != nil {
		t.Fatal(err)
	}
	if err := c.checkDesignerModels(session, []assistantDraft{{Tool: "workflows_save", Body: raw}}); err != nil {
		t.Fatal(err)
	}
	if _, err := h.repo.UpdateUserCredentials(u.ID, repo.UserCredentialUpdate{AgentCLICredentials: map[string]repo.AgentCLICredentialUpdate{"dsh": {APIKey: "dummy-personal", Models: &[]domain.CLIModel{{ID: "personal-model"}}}}}); err != nil {
		t.Fatal(err)
	}
	if _, err := call("agents_save", toBody(role)); err == nil || !strings.Contains(err.Error(), "personal-model") {
		t.Fatal(err)
	}
	if _, err := h.callAssistantPlatform(ctx, u, "workbench", assistantMCPCall{Tool: "workflows_publish", Path: map[string]any{"id": wf.ID}}); err == nil || !strings.Contains(err.Error(), "personal-model") {
		t.Fatalf("stale publication %v", err)
	}
	parent := domain.WorkflowDefinition{ID: "parent", ProjectID: "workbench", Name: "Outer", AutoSelectSandbox: true, Nodes: []domain.WorkflowNode{{ID: "sub", Type: "sop", SOPWorkflowID: wf.ID}}}
	if _, err := call("workflows_save", toBody(parent)); err == nil || !strings.Contains(err.Error(), "personal-model") {
		t.Fatalf("nested %v", err)
	}
	role.Model = "personal-model"
	if _, err := call("agents_save", toBody(role)); err != nil {
		t.Fatal(err)
	}
}
