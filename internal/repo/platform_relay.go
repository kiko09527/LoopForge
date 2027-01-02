package repo

import (
	"errors"
	"gorm.io/gorm"
	"time"
)

// Prefer the dedicated platform record, including an explicit clear.
// The former project ID is used only to read pre-upgrade settings.
func (p *FlashRelay) loadPlatform(legacy, model string) error {
	var row platformSettingsRow
	err := p.store.PlatformSettingsRepo.DB.Where("id = ?", p.rowID()).Take(&row).Error
	if errors.Is(err, gorm.ErrRecordNotFound) && legacy != "" {
		p.ProjectID = legacy
		err = p.loadSettings(model)
		p.ProjectID = ""
		if err != nil {
			return err
		}
		if p.sealed != "" {
			ring := p.store.UsersRepo.credentialKeyring()
			if ring == nil {
				return errors.New("missing gateway keyring")
			}
			p.sealed, err = ring.Seal([]byte(p.secret), p.aad(p.settings.BaseURL))
		}
		return err
	}
	if err != nil && !errors.Is(err, gorm.ErrRecordNotFound) {
		return err
	}
	return p.loadSettings(model)
}

// Project model-only overrides reference the platform key at its exact
// gateway. They never retain a deleted or rotated platform credential.
func (p *FlashRelay) linkDefaultKey() {
	p.secret = ""
	p.upstream = p.settings.BaseURL + "/chat/completions"
	if p.defaults.settings.Enabled && p.defaults.settings.BaseURL == p.settings.BaseURL {
		p.secret = p.defaults.secret
	}
	p.settings.Revision = max(p.settings.Revision, p.defaults.settings.Revision)
}
func (p *FlashRelay) EditorState() (SharedModelSettings, bool, bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.settings, p.secret != "", p.defaults != nil && p.sealed == "" && p.secret != ""
}

// projectsMu serializes edits, project loading and propagation. Never
// acquire the parent settings lock while holding a child settings lock.
func (p *FlashRelay) updateProjects() {
	for _, child := range p.projects {
		child.mu.Lock()
		if child.settings.Inherited {
			child.inherit(child.settings.Revision)
			clear(child.tickets)
		} else if child.sealed == "" {
			child.linkDefaultKey()
			clear(child.tickets)
		}
		child.mu.Unlock()
	}
}
func (p *FlashRelay) clearPlatform(revision int64) error {
	p.projectsMu.Lock()
	defer p.projectsMu.Unlock()
	p.mu.Lock()
	defer p.mu.Unlock()
	if revision != p.settings.Revision {
		return errors.New("stale revision")
	}
	next := SharedModelSettings{Revision: max(time.Now().UnixMicro(), revision+1)}
	if err := p.persist(next, ""); err != nil {
		return err
	}
	p.settings = next
	p.upstream, p.secret, p.sealed = "", "", ""
	clear(p.tickets)
	p.updateProjects()
	return nil
}
