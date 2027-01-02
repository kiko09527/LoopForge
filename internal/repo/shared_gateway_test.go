package repo

import (
	"agentflow/internal/credcrypt"
	"agentflow/internal/domain"
	"crypto/rand"
	"encoding/base64"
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
