package repo

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"agentflow/internal/domain"
)

func TestFlashRelay(t *testing.T) {
	s, err := OpenTest()
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	u := domain.User{ID: 7, StaffID: 7, LoginName: "tester"}
	if err := s.PutUser(u); err != nil {
		t.Fatal(err)
	}
	upstream := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/chat/completions" || r.Header.Get("Authorization") != "Bearer upstream-only" || r.Header.Get("Cookie") != "" {
			t.Error("unexpected upstream request")
		}
		w.Header().Set("Content-Type", "text/event-stream")
		io.WriteString(w, "data: [DONE]\n\n")
	}))
	defer upstream.Close()
	srv, err := StartFlashRelay(s, upstream.URL+"/v1", "upstream-only")
	if err != nil {
		t.Fatal(err)
	}
	defer srv.Close()
	prefs := domain.AssistantDefaults{Executor: "dsh", Model: SharedFlash}
	saved, err := s.UpdateUserCredentials(u.ID, UserCredentialUpdate{AssistantDefaults: &prefs})
	if err != nil || saved.AssistantDefaults.Model != SharedFlash || saved.HasExecutorCredential("dsh") {
		t.Fatal("shared default", err)
	}
	prefs.Model = "other"
	if _, err := s.UpdateUserCredentials(u.ID, UserCredentialUpdate{AssistantDefaults: &prefs}); err != ErrAssistantDefaultExecutorUnavailable {
		t.Fatal("unsupported shared default", err)
	}
	p := s.FlashRelay
	p.client.Transport = upstream.Client().Transport
	if p.Shared(p.WithFlash(domain.User{}, "", true)) || p.Shared(p.WithFlash(u, "runner", true)) {
		t.Fatal("unexpected grant")
	}
	personal := u
	personal.AgentCLICredentials = map[string]domain.AgentCLICredential{"dsh": {APIKey: "personal"}}
	if p.Shared(p.WithFlash(personal, "", true)) {
		t.Fatal("personal credential replaced")
	}
	c := p.WithFlash(u, "", true).AgentCLICredentials["dsh"]
	if c.APIKey == "" || c.APIKey == "upstream-only" || u.HasExecutorCredential("dsh") {
		t.Fatal("credential isolation")
	}
	check := func(key, body string, status int) {
		t.Helper()
		req := httptest.NewRequest("POST", "/v1/chat/completions", strings.NewReader(body))
		req.Header.Set("Authorization", "Bearer "+key)
		req.Header.Set("Cookie", "private")
		w := httptest.NewRecorder()
		p.ServeHTTP(w, req)
		if w.Code != status || (status == 200 && w.Body.String() != "data: [DONE]\n\n") {
			t.Fatalf("unexpected response %d", w.Code)
		}
	}
	valid := `{"model":"deepseek-flash"}`
	check(catalogOnly, valid, 403)
	check(c.APIKey, `{"model":"other"}`, 400)
	check(c.APIKey, `{"model":"deepseek-flash","Model":"other"}`, 400)
	check(c.APIKey, valid, 200)
	p.tickets[c.APIKey] = grant{u.ID, time.Now().Add(-time.Second)}
	check(c.APIKey, valid, 403)
}
