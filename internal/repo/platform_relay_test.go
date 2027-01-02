package repo

import (
	"agentflow/internal/domain"
	"testing"
)

func TestPlatformRelayInheritance(t *testing.T) {
	s, err := OpenTest()
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	u := domain.User{ID: 7, StaffID: 7, LoginName: "model-admin"}
	if err := s.PutUser(u); err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{"legacy", "other"} {
		if err := s.PutProject(domain.Project{ID: id, Key: id, Name: id, OwnerID: u.ID}); err != nil {
			t.Fatal(err)
		}
	}
	start := func(base, secret, model string) *FlashRelay {
		srv, err := StartFlashRelay(s, base, secret, "legacy", model)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { srv.Close() })
		return s.FlashRelay
	}
	p := start("https://gateway.example.org/v1", "bootstrap", "first")
	if p.CanEdit("", 7) {
		t.Fatal("owner has platform access")
	}
	admin := domain.User{ID: 8, StaffID: 8, LoginName: "other-admin"}
	if err := s.PutUser(admin); err != nil {
		t.Fatal(err)
	}
	if p.ForSettings("other", 8) != nil {
		t.Fatal("unrelated account can read project settings")
	}
	t.Setenv("AGENTFLOW_PLATFORM_ADMINS", u.LoginName+","+admin.LoginName)
	config := p.ForSettings("other", 8)
	if config == nil || !config.CanEdit("other", 8) || p.ForProject("other", 8) != nil || config.Shared(config.WithFlash(admin, "", true)) {
		t.Fatal("settings and execution permissions must remain separate")
	}
	a, b := p.ForProject("legacy", 7), p.ForProject("other", 7)
	old := a.Settings()
	custom := b.Settings()
	custom.Model = "custom"
	if err := b.Save("other", 7, custom, ""); err != nil {
		t.Fatal(err)
	}
	next := p.Settings()
	next.Model = "next"
	if err := p.Save("", 7, next, ""); err != nil {
		t.Fatal(err)
	}
	if a.Settings().Model != "next" || !a.Settings().Inherited || b.Settings().Model != "custom" || a.Save("legacy", 7, old, "") == nil {
		t.Fatal("wrong inheritance or stale save")
	}
	if err := p.Reset("", 7, p.Settings().Revision); err != nil {
		t.Fatal(err)
	}
	for _, r := range []*FlashRelay{p, a, b} {
		if r.Shared(r.WithFlash(u, "", true)) {
			t.Fatal("cleared key still available")
		}
	}
	for _, r := range []*FlashRelay{start("https://gateway.example.org/v1", "bootstrap", "first"), start("", "", "")} {
		if r.Settings().Model != "" || r.ForProject("legacy", 7).Settings().Enabled {
			t.Fatal("cleared platform resurrected")
		}
	}
}
