package repo

import (
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"golang.org/x/crypto/nacl/box"
	"net/url"
	"strings"
)

type gatewayBox struct{ public, private *[32]byte }
type storedGateway struct {
	SharedModelSettings
	Sealed string `json:"sealed,omitempty"`
}

func (p *FlashRelay) initGateway() error {
	var err error
	p.keys.public, p.keys.private, err = box.GenerateKey(rand.Reader)
	return err
}
func (p *FlashRelay) PublicKey() string { return base64.StdEncoding.EncodeToString(p.keys.public[:]) }
func validGateway(base string) bool {
	u, err := url.Parse(base)
	return err == nil && len(base) <= 512 && u.Scheme == "https" && u.Hostname() != "" && u.User == nil && u.RawQuery == "" && !u.ForceQuery && u.Fragment == "" && !strings.ContainsAny(base, "#?\r\n\t ")
}
func (p *FlashRelay) aad(base string) string { return p.rowID() + "|" + base }
func (p *FlashRelay) restoreGateway(raw []byte) error {
	var saved storedGateway
	if err := json.Unmarshal(raw, &saved); err != nil {
		return err
	}
	if p.defaults != nil && saved.Inherited {
		p.inherit(saved.Revision)
		return nil
	}
	p.settings = saved.SharedModelSettings
	if p.settings.Model == "" && saved.Sealed == "" && !p.settings.Enabled {
		p.upstream, p.secret, p.sealed = "", "", ""
		return nil
	}
	if saved.Sealed == "" {
		if p.defaults != nil {
			p.linkDefaultKey()
			return nil
		}
		if p.settings.BaseURL != "" && p.settings.BaseURL != p.BaseURL() {
			return errors.New("missing shared gateway credential")
		}
		return nil
	}
	ring := p.store.UsersRepo.credentialKeyring()
	if ring == nil || !validGateway(saved.BaseURL) {
		return errors.New("shared gateway unavailable")
	}
	key, err := ring.Open(saved.Sealed, p.aad(saved.BaseURL))
	if err != nil {
		return err
	}
	p.secret = string(key)
	p.sealed = saved.Sealed
	p.upstream = saved.BaseURL + "/chat/completions"
	return nil
}

// Called with the configuration lock held. Never reuse a saved token at
// another URL, even during connection tests.
func (p *FlashRelay) gateway(next SharedModelSettings, ciphertext string) (base, key, sealed string, err error) {
	invalid := errors.New("invalid gateway update")
	base = next.BaseURL
	if base == "" {
		base = p.settings.BaseURL
	}
	if next.Revision != p.settings.Revision || !validGateway(base) {
		return "", "", "", invalid
	}
	if ciphertext == "" {
		if base != p.settings.BaseURL || p.secret == "" {
			return "", "", "", invalid
		}
		return base, p.secret, p.sealed, nil
	}
	raw, e := base64.StdEncoding.DecodeString(ciphertext)
	if e != nil || len(raw) < 72 || len(raw) > 8192 {
		return "", "", "", invalid
	}
	plain, ok := box.Open(nil, raw[56:], (*[24]byte)(raw[32:56]), (*[32]byte)(raw[:32]), p.keys.private)
	var data struct {
		Key, Project, BaseURL string
		Revision              int64
	}
	if !ok || json.Unmarshal(plain, &data) != nil || data.Project != p.ProjectID || data.BaseURL != base || data.Revision != next.Revision || data.Key == "" || len(data.Key) > 4096 || strings.ContainsAny(data.Key, " \r\n\t") {
		return "", "", "", invalid
	}
	ring := p.store.UsersRepo.credentialKeyring()
	if ring == nil {
		return "", "", "", errors.New("missing credential encryption key")
	}
	sealed, e = ring.Seal([]byte(data.Key), p.aad(base))
	return base, data.Key, sealed, e
}
