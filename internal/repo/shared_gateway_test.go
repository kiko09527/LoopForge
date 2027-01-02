package repo

import (
	"agentflow/internal/credcrypt"
	"agentflow/internal/domain"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"golang.org/x/crypto/nacl/box"
	"strings"
	"testing"
)

func TestSharedGatewayRotation(t *testing.T) {
	s, err := OpenTest()
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	ring, err := credcrypt.Parse("test:" + base64.StdEncoding.EncodeToString(make([]byte, 32)))
	if err != nil {
		t.Fatal(err)
	}
	s.SetCredentialKeyring(ring)
	u := domain.User{ID: 7, StaffID: 7, LoginName: "owner"}
	if err = s.PutUser(u); err != nil {
		t.Fatal(err)
	}
	if err = s.PutProject(domain.Project{ID: "sponsor", Name: "Example", Key: "EX", OwnerID: 7}); err != nil {
		t.Fatal(err)
	}
	srv, err := StartFlashRelay(s, "https://example.org/v1", "original", "sponsor", "first")
	if err != nil {
		t.Fatal(err)
	}
	defer srv.Close()
	p := s.FlashRelay.ForProject("sponsor", 7)
	next := p.Settings()
	next.BaseURL = "https://example.net/v1"
	if p.Save("sponsor", 7, next, "") == nil {
		t.Fatal("reused credential")
	}
	pub, priv, err := box.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	var nonce [24]byte
	rand.Read(nonce[:])
	payload := []byte(`{"key":"replacement-value","project":"sponsor","baseUrl":"https://example.net/v1","revision":0}`)
	raw := append(pub[:], nonce[:]...)
	raw = box.Seal(raw, payload, &nonce, p.keys.public, priv)
	enc := base64.StdEncoding.EncodeToString(raw)
	if p.Save("sponsor", 8, next, enc) == nil {
		t.Fatal("non-owner succeeded")
	}
	if err = p.Save("sponsor", 7, next, enc); err != nil {
		t.Fatal(err)
	}
	var row platformSettingsRow
	if err = s.DB.Where("id = ?", p.rowID()).Take(&row).Error; err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(row.Payload), "replacement-value") {
		t.Fatal("plaintext persisted")
	}
	p.secret = ""
	if err = p.loadSettings("first"); err != nil || p.secret != "replacement-value" || p.BaseURL() != next.BaseURL {
		t.Fatal("restore", err)
	}
}

func TestPlatformEmptyAndCustomKeys(t *testing.T) {
	s, err := OpenTest()
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	ring, err := credcrypt.Parse("test:" + base64.StdEncoding.EncodeToString(make([]byte, 32)))
	if err != nil {
		t.Fatal(err)
	}
	s.SetCredentialKeyring(ring)
	u := domain.User{ID: 7, StaffID: 7, LoginName: "model-admin"}
	t.Setenv("AGENTFLOW_PLATFORM_ADMINS", u.LoginName)
	if err := s.PutUser(u); err != nil {
		t.Fatal(err)
	}
	if err := s.PutProject(domain.Project{ID: "project", Key: "EX", Name: "Project", OwnerID: 7}); err != nil {
		t.Fatal(err)
	}
	start := func() *FlashRelay {
		srv, err := StartFlashRelay(s, "", "", "", "")
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { srv.Close() })
		return s.FlashRelay
	}
	p := start()
	child := p.ForProject("project", 7)
	if child.Settings().Model != "" || child.Shared(child.WithFlash(u, "", false)) {
		t.Fatal("unexpected default")
	}
	save := func(r *FlashRelay, model string) {
		pub, priv, err := box.GenerateKey(rand.Reader)
		if err != nil {
			t.Fatal(err)
		}
		var nonce [24]byte
		rand.Read(nonce[:])
		cfg := r.Settings()
		cfg.Model = model
		cfg.BaseURL = "https://" + model + ".example.org/v1"
		cfg.Enabled = true
		payload, _ := json.Marshal(map[string]any{"key": "test-" + model, "project": r.ProjectID, "baseUrl": cfg.BaseURL, "revision": cfg.Revision})
		raw := box.Seal(append(pub[:], nonce[:]...), payload, &nonce, r.keys.public, priv)
		if err := r.Save(r.ProjectID, 7, cfg, base64.StdEncoding.EncodeToString(raw)); err != nil {
			t.Fatal(err)
		}
	}
	save(p, "first")
	if child.Settings().Model != "first" || child.secret != "test-first" {
		t.Fatal("default not propagated")
	}
	save(child, "own")
	save(p, "second")
	p = start()
	if p.Settings().Model != "second" || p.secret != "test-second" {
		t.Fatal("default not persisted")
	}
	if err := p.Reset("", 7, p.Settings().Revision); err != nil {
		t.Fatal(err)
	}
	child = start().ForProject("project", 7)
	if child.Settings().Model != "own" || child.secret != "test-own" {
		t.Fatal("independent key changed")
	}
}
