package httpapi

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"

	"agentflow/internal/domain"
	"agentflow/internal/repo"
)

func TestProjectSharedModelSettings(t *testing.T) {
	h, user := workbenchFixture(t)
	if err := h.repo.PutProject(domain.Project{ID: "second", Key: "SECOND", Name: "Second", OwnerID: user.ID}); err != nil {
		t.Fatal(err)
	}
	srv, err := repo.StartFlashRelay(h.repo, "https://gateway.example.org/v1", "mock-secret", "workbench", "base")
	if err != nil {
		t.Fatal(err)
	}
	defer srv.Close()
	handler := sharedModelHandlers{h.deps}
	call := func(project, method, body string, want int) repo.SharedModelSettings {
		t.Helper()
		c, rec := workbenchContext(user, method, "/api/projects/"+project+"/shared-model", bytes.NewBufferString(body))
		c.AddParam("id", project)
		c.Request.Header.Set("Origin", "https://"+c.Request.Host)
		handler.settings(c)
		var data struct {
			Settings repo.SharedModelSettings
			Editable bool
		}
		if rec.Code != want || strings.Contains(rec.Body.String(), "mock-secret") || json.Unmarshal(rec.Body.Bytes(), &data) != nil || (want == 200 && !data.Editable) {
			t.Fatalf("%s %s: unexpected status or response %d", method, project, rec.Code)
		}
		return data.Settings
	}
	if !call("second", "GET", "", 200).Inherited {
		t.Fatal("new project did not inherit")
	}
	update := `{"model":"second-model","enabled":true,"revision":0}`
	if settings := call("second", "PUT", update, 200); settings.Inherited || settings.Model != "second-model" {
		t.Fatal("missing override")
	}
	call("second", "PUT", update, 409)
	if call("workbench", "GET", "", 200).Model != "base" {
		t.Fatal("project changed default")
	}
	relay := h.repo.FlashRelay.ForProject("second", user.ID)
	shared := relay.ForChat(user, "", "dsh:shared/second-model")
	if _, _, refusal := h.assistantTurnUser(shared, "dsh:shared/second-model", false); refusal != "" {
		t.Fatal(refusal)
	}
	if _, _, refusal := h.assistantTurnUser(shared, "dsh:shared/base", false); refusal == "" {
		t.Fatal("unexpected default")
	}
	if settings := call("second", "PUT", `{"reset":true,"revision":1}`, 200); !settings.Inherited || settings.Model != "base" {
		t.Fatal("reset did not restore default")
	}
}

func TestPlatformSharedModelAdmin(t *testing.T) {
	h, user := workbenchFixture(t)
	srv, err := repo.StartFlashRelay(h.repo, "https://gateway.example.org/v1", "mock-secret", "workbench", "base")
	if err != nil {
		t.Fatal(err)
	}
	defer srv.Close()
	handler := sharedModelHandlers{h.deps}
	call := func(method, body string, sameOrigin bool, want int) {
		t.Helper()
		c, rec := workbenchContext(user, method, "/api/platform/shared-model", bytes.NewBufferString(body))
		if sameOrigin {
			c.Request.Header.Set("Origin", "https://"+c.Request.Host)
		}
		handler.platform(c)
		if rec.Code != want || strings.Contains(rec.Body.String(), "mock-secret") {
			t.Fatalf("%s unexpected response %d", method, rec.Code)
		}
	}
	t.Setenv("AGENTFLOW_PLATFORM_ADMINS", "")
	call("GET", "", true, 403)
	call("PUT", "{}", true, 403)
	t.Setenv("AGENTFLOW_PLATFORM_ADMINS", user.LoginName)
	call("GET", "", true, 200)
	call("PUT", "{}", false, 403)
	child := h.repo.FlashRelay.ForProject("workbench", user.ID)
	call("PUT", `{"model":"new-platform","revision":0,"enabled":true}`, true, 200)
	if child.Settings().Model != "new-platform" {
		t.Fatal("project did not inherit the new default")
	}
}
