package repo

import (
	"bytes"
	"crypto/rand"
	"encoding/json"
	"errors"
	"io"
	"log"
	"maps"
	"net"
	"net/http"
	"net/url"
	"os"
	"strings"
	"sync"
	"time"

	"agentflow/internal/domain"
)

const catalogOnly = "catalog-only"

// FlashRelay is local to a single server. Only the server relay holds
// the upstream secret. Runner hosts must use their own credentials.
type FlashRelay struct {
	defaults                *FlashRelay
	projectsMu              sync.Mutex
	projects                map[string]*FlashRelay
	keys                    gatewayBox
	sealed                  string
	store                   *Store
	ProjectID               string
	settings                SharedModelSettings
	upstream, secret, local string
	client                  *http.Client
	mu                      sync.Mutex
	tickets                 map[string]grant
}
type grant struct {
	user  int64
	until time.Time
}

func StartFlashRelay(s *Store, base, secret, project, model string) (*http.Server, error) {
	if base != "" || secret != "" || model != "" {
		u, err := url.Parse(base)
		if err != nil || u.Scheme != "https" || u.Host == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" || secret == "" || strings.ContainsAny(secret, " \r\n\t") {
			return nil, errors.New("invalid shared model configuration")
		}
	}
	host, err := sharedRelayHost(os.Getenv("LOOPFORGE_SHARED_RELAY_IP"))
	if err != nil {
		return nil, err
	}
	ln, err := net.Listen("tcp4", net.JoinHostPort(host, "0"))
	if err != nil {
		return nil, err
	}
	p := &FlashRelay{store: s, upstream: strings.TrimRight(base, "/") + "/chat/completions", secret: secret, local: "http://" + ln.Addr().String() + "/v1", tickets: make(map[string]grant),
		client: &http.Client{Timeout: 15 * time.Minute, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}}
	if err := p.initGateway(); err != nil {
		ln.Close()
		return nil, err
	}
	if base == "" {
		p.upstream = ""
	}
	if len(project) > 51 {
		ln.Close()
		return nil, errors.New("invalid sponsor project")
	}
	if err := p.loadPlatform(project, model); err != nil {
		ln.Close()
		return nil, err
	}
	s.FlashRelay = p
	s.UsersRepo.sharedRelay = p
	srv := &http.Server{Handler: sameHostRelay(host, p), ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 30 * time.Second, IdleTimeout: time.Minute}
	go func() {
		if err := srv.Serve(ln); err != nil && err != http.ErrServerClosed {
			log.Print("project model relay stopped")
		}
	}()
	return srv, nil
}

func (p *FlashRelay) allowed(id int64) bool {
	u, ok := p.store.User(id)
	if !ok || u.Disabled() {
		return false
	}
	return id > 0 && p.member(id)
}

// ForChat resolves an explicit shared selection without changing saved credentials.
func (p *FlashRelay) ForChat(u domain.User, runner, model string) domain.User {
	if p == nil || runner != "" || !strings.HasPrefix(model, "dsh:") {
		return u
	}
	if strings.HasPrefix(model, "dsh:shared/") {
		u.AgentCLICredentials = maps.Clone(u.AgentCLICredentials)
		delete(u.AgentCLICredentials, "dsh")
	}
	return p.WithFlash(u, runner, true)
}

// WithFlash always copies the credential map. Never persist the returned user.
func (p *FlashRelay) WithFlash(u domain.User, runner string, execute bool) domain.User {
	if p == nil || runner != "" || u.HasExecutorCredential("dsh") || !p.allowed(u.ID) {
		return u
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	settings := p.settings
	if !settings.Enabled || p.secret == "" {
		return u
	}
	key := catalogOnly
	if execute {
		key = rand.Text()
		if p.defaults != nil {
			key = projectRelayKey(p.ProjectID) + "." + key
		}
		now := time.Now()
		for k, v := range p.tickets {
			if !now.Before(v.until) {
				delete(p.tickets, k)
			}
		}
		p.tickets[key] = grant{u.ID, now.Add(time.Hour)}
	}
	c := make(map[string]domain.AgentCLICredential)
	maps.Copy(c, u.AgentCLICredentials)
	c["dsh"] = domain.AgentCLICredential{APIKey: key, APIKeyConfigured: true, BaseURL: p.local, Protocol: "chat", Models: []domain.CLIModel{{ID: settings.Model, Name: settings.Model}}}
	u.AgentCLICredentials = c
	return u
}

func (p *FlashRelay) Shared(u domain.User) bool {
	return p != nil && u.AgentCLICredentials["dsh"].BaseURL == p.local
}

func (p *FlashRelay) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.Method != "POST" || r.URL.Path != "/v1/chat/completions" || r.URL.RawQuery != "" {
		w.WriteHeader(404)
		return
	}
	key, bearer := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
	if scope, _, scoped := strings.Cut(key, "."); scoped && p.defaults == nil {
		p.projectsMu.Lock()
		child := p.projects[scope]
		p.projectsMu.Unlock()
		if child == nil {
			w.WriteHeader(403)
			return
		}
		p = child
	}
	p.mu.Lock()
	g, ok := p.tickets[key]
	settings := p.settings
	upstream, secret := p.upstream, p.secret
	p.mu.Unlock()
	if !settings.Enabled || !bearer || !ok || !time.Now().Before(g.until) || !p.allowed(g.user) {
		w.WriteHeader(403)
		return
	}
	raw, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 16<<20))
	var body map[string]json.RawMessage
	if err != nil || json.Unmarshal(raw, &body) != nil || string(body["model"]) != "\""+settings.Model+"\"" {
		w.WriteHeader(400)
		return
	}
	for k := range body {
		if k != "model" && strings.EqualFold(k, "model") {
			w.WriteHeader(400)
			return
		}
	}
	raw, err = json.Marshal(body)
	if err != nil {
		w.WriteHeader(400)
		return
	}
	req, err := http.NewRequestWithContext(r.Context(), "POST", upstream, bytes.NewReader(raw))
	if err != nil {
		w.WriteHeader(500)
		return
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+secret)
	resp, err := p.client.Do(req)
	if err != nil {
		w.WriteHeader(502)
		return
	}
	defer resp.Body.Close()
	log.Printf("shared model user=%d model=%s status=%d", g.user, settings.Model, resp.StatusCode)
	if resp.StatusCode != 200 {
		w.WriteHeader(502)
		return
	}
	w.Header().Set("Content-Type", resp.Header.Get("Content-Type"))
	buf := make([]byte, 32768)
	for {
		n, err := resp.Body.Read(buf)
		if n > 0 {
			if _, e := w.Write(buf[:n]); e != nil {
				return
			}
			http.NewResponseController(w).Flush()
		}
		if err != nil {
			return
		}
	}
}

// A rootless Docker network can forward connections through the host's own
// private address. Never expose the relay to other hosts on that network.
func sharedRelayHost(raw string) (string, error) {
	if raw == "" {
		return "127.0.0.1", nil
	}
	ip := net.ParseIP(raw)
	if ip.To4() == nil || (!ip.IsPrivate() && !ip.IsLoopback()) {
		return "", errors.New("shared relay requires a private or loopback IPv4 address")
	}
	return ip.String(), nil
}
func sameHostRelay(host string, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		peer, _, err := net.SplitHostPort(r.RemoteAddr)
		if err != nil || peer != host {
			http.Error(w, "forbidden", http.StatusForbidden)
			return
		}
		next.ServeHTTP(w, r)
	})
}
