package repo

import (
	"crypto/sha256"
	"encoding/base64"
	"errors"
)

// The legacy row is now a read-only bootstrap default. Even its former
// sponsor uses a separate project row. Never copy a sealed key across rows.
func projectRelayKey(id string) string {
	sum := sha256.Sum256([]byte(id))
	return base64.RawURLEncoding.EncodeToString(sum[:])
}

func (p *FlashRelay) member(uid int64) bool {
	if p.defaults == nil {
		return true
	}
	v, ok := p.store.Project(p.ProjectID)
	return ok && v.ArchivedAt == nil && (v.HasMember(uid) || (v.OwnerID == 0 && len(v.Members) == 0))
}

// ForProject returns nil on permission or storage failure. A disabled
// override must never silently fall back to another gateway.
func (p *FlashRelay) ForProject(id string, uid int64) *FlashRelay {
	return p.projectRelay(id, uid, false)
}

// Administrative access to settings does not grant execution rights.
func (p *FlashRelay) ForSettings(id string, uid int64) *FlashRelay {
	return p.projectRelay(id, uid, true)
}

func (p *FlashRelay) projectRelay(id string, uid int64, settings bool) *FlashRelay {
	if p == nil || id == "" {
		return p
	}
	if p.defaults != nil {
		p = p.defaults
	}
	scope := projectRelayKey(id)
	p.projectsMu.Lock()
	child := p.projects[scope]
	p.projectsMu.Unlock()
	if child != nil {
		if !child.member(uid) && !(settings && child.CanEdit(id, uid)) {
			return nil
		}
		return child
	}
	child = &FlashRelay{store: p.store, defaults: p, ProjectID: id, keys: p.keys, local: p.local, client: p.client, tickets: make(map[string]grant)}
	if !child.member(uid) && !(settings && child.CanEdit(id, uid)) {
		return nil
	}
	p.projectsMu.Lock()
	defer p.projectsMu.Unlock()
	if cached := p.projects[scope]; cached != nil {
		return cached
	}
	if err := child.loadSettings(p.settings.Model); err != nil {
		return nil
	}
	if p.projects == nil {
		p.projects = make(map[string]*FlashRelay)
	}
	p.projects[scope] = child
	return child
}

func (p *FlashRelay) inherit(rev int64) {
	p.settings = p.defaults.settings
	p.settings.Revision = max(rev, p.settings.Revision)
	p.settings.Inherited = true
	p.upstream, p.secret, p.sealed = p.defaults.upstream, p.defaults.secret, ""
	if !p.settings.Enabled {
		p.secret = ""
	}
}

func (p *FlashRelay) Reset(project string, uid, revision int64) error {
	if !p.CanEdit(project, uid) {
		return errors.New("not project owner")
	}
	if p.defaults == nil {
		return p.clearPlatform(revision)
	}
	p.defaults.projectsMu.Lock()
	defer p.defaults.projectsMu.Unlock()
	p.mu.Lock()
	defer p.mu.Unlock()
	if revision != p.settings.Revision {
		return errors.New("stale revision")
	}
	next := SharedModelSettings{Revision: revision + 1, Inherited: true}
	if err := p.persist(next, ""); err != nil {
		return err
	}
	p.inherit(next.Revision)
	clear(p.tickets)
	return nil
}
