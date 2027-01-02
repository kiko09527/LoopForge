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
	srv, err := StartFlashRelay(s, upstream.URL+"/v1", "upstream-only", "sponsor", "deepseek-flash")
	if err != nil {
		t.Fatal(err)
	}
	defer srv.Close()
	prefs := domain.AssistantDefaults{Executor: "dsh", Model: "deepseek-flash"}
	saved, err := s.UpdateUserCredentials(u.ID, UserCredentialUpdate{AssistantDefaults: &prefs})
	if err != nil || saved.AssistantDefaults.Model != "deepseek-flash" || saved.HasExecutorCredential("dsh") {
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

func TestSponsorControlsSharedModel(t *testing.T) {
	s, err := OpenTest()
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	for _, id := range []int64{7, 8} {
		if err := s.PutUser(domain.User{ID: id, StaffID: int(id), LoginName: string(rune('a' + id))}); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.PutProject(domain.Project{ID: "sponsor", Name: "Example", Key: "EX", OwnerID: 7}); err != nil {
		t.Fatal(err)
	}
	srv, err := StartFlashRelay(s, "https://example.org/v1", "test", "sponsor", "first")
	if err != nil {
		t.Fatal(err)
	}
	defer srv.Close()
	p := s.FlashRelay.ForProject("sponsor", 7)
	next := SharedModelSettings{Model: "second", Enabled: true}
	if p.Save("sponsor", 8, next, "") == nil || p.Save("other", 7, next, "") == nil {
		t.Fatal("unauthorized save")
	}
	if err := p.Save("sponsor", 7, next, ""); err != nil {
		t.Fatal(err)
	}
	if p.Save("sponsor", 7, next, "") == nil {
		t.Fatal("stale write")
	}
	if err := p.loadSettings("first"); err != nil || p.Settings().Model != "second" {
		t.Fatal("not persisted", err)
	}
	u, _ := s.User(7)
	c := p.WithFlash(u, "", true).AgentCLICredentials["dsh"]
	if len(c.Models) != 1 || c.Models[0].ID != "second" {
		t.Fatal("catalog mismatch")
	}
	next = p.Settings()
	next.Enabled = false
	if err := p.Save("sponsor", 7, next, ""); err != nil || p.Shared(p.WithFlash(u, "", false)) || len(p.tickets) > 0 {
		t.Fatal("disable failed", err)
	}
}

func TestFlashRelayHostBoundary(t *testing.T) {
	if host, err := sharedRelayHost(""); err != nil || host != "127.0.0.1" {
		t.Fatal(host, err)
	}
	for _, bad := range []string{"0.0.0.0", "::", "example.org", "192.0.2.1"} {
		if _, err := sharedRelayHost(bad); err == nil {
			t.Fatal(bad)
		}
	}
	host, err := sharedRelayHost("10.0.0.9")
	if err != nil {
		t.Fatal(err)
	}
	h := sameHostRelay(host, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(204) }))
	for peer, want := range map[string]int{"10.0.0.9:1234": 204, "10.0.0.8:1234": 403, "": 403} {
		r := httptest.NewRequest("POST", "/", nil)
		r.RemoteAddr = peer
		r.Header.Set("X-Forwarded-For", host)
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if w.Code != want {
			t.Fatal(peer, w.Code)
		}
	}
}

func TestProjectRelayIsolation(t *testing.T) {
	s, err := OpenTest()
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	for _, id := range []int64{7, 8} {
		if err := s.PutUser(domain.User{ID: id, StaffID: int(id), LoginName: string(rune('a' + id))}); err != nil {
			t.Fatal(err)
		}
	}
	for _, id := range []string{"sponsor", "other"} {
		if err := s.PutProject(domain.Project{ID: id, Name: id, Key: strings.ToUpper(id), OwnerID: 7}); err != nil {
			t.Fatal(err)
		}
	}
	upstream := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(200) }))
	defer upstream.Close()
	srv, err := StartFlashRelay(s, upstream.URL+"/v1", "test", "sponsor", "base")
	if err != nil {
		t.Fatal(err)
	}
	defer srv.Close()
	p := s.FlashRelay
	p.client.Transport = upstream.Client().Transport
	a, b := p.ForProject("sponsor", 7), p.ForProject("other", 7)
	if a == nil || b == nil || a == b || !a.Settings().Inherited || !b.Settings().Inherited || p.ForProject("other", 8) != nil || a.CanEdit("other", 7) {
		t.Fatal("project scope")
	}
	u, _ := s.User(7)
	issue := func(r *FlashRelay) string { return r.WithFlash(u, "", true).AgentCLICredentials["dsh"].APIKey }
	check := func(key, model string, want int) {
		t.Helper()
		req := httptest.NewRequest("POST", "/v1/chat/completions", strings.NewReader(`{"model":"`+model+`"}`))
		req.Header.Set("Authorization", "Bearer "+key)
		w := httptest.NewRecorder()
		p.ServeHTTP(w, req)
		if w.Code != want {
			t.Fatalf("%s: %d, want %d", model, w.Code, want)
		}
	}
	old, other := issue(a), issue(b)
	next := a.Settings()
	next.Model = "local"
	if err := a.Save("sponsor", 7, next, ""); err != nil {
		t.Fatal(err)
	}
	check(old, "base", 403)
	check(other, "base", 200)
	check(issue(a), "local", 200)
	check(issue(a), "base", 400)
	if b.Settings().Model != "base" || p.Settings().Model != "base" || a.Settings().Inherited {
		t.Fatal("leaked settings")
	}
	next = b.Settings()
	next.Enabled = false
	if err := b.Save("other", 7, next, ""); err != nil {
		t.Fatal(err)
	}
	check(other, "base", 403)
	if issue(b) != "" || issue(a) == "" {
		t.Fatal("disable leaked")
	}
	if a.Reset("sponsor", 7, 0) == nil || a.Reset("sponsor", 8, 1) == nil || a.Reset("sponsor", 7, 1) != nil {
		t.Fatal("reset")
	}
	if err := a.loadSettings("base"); err != nil || !a.Settings().Inherited || a.Settings().Model != "base" || a.Settings().Revision != 2 {
		t.Fatal("restore default", err)
	}
	if err := b.loadSettings("base"); err != nil || b.Settings().Inherited || b.Settings().Enabled {
		t.Fatal("disabled override", err)
	}
}
