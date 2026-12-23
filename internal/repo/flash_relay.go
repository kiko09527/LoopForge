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
	"strings"
	"sync"
	"time"

	"agentflow/internal/domain"
)

const SharedFlash = "deepseek-flash"
const catalogOnly = "catalog-only"

// FlashRelay is local to a single server. Only the loopback relay holds
// the upstream secret. Runner hosts must use their own credentials.
type FlashRelay struct {
	store                   *Store
	upstream, secret, local string
	client                  *http.Client
	mu                      sync.Mutex
	tickets                 map[string]grant
}
type grant struct {
	user  int64
	until time.Time
}

func StartFlashRelay(s *Store, base, secret string) (*http.Server, error) {
	u, err := url.Parse(base)
	if err != nil || u.Scheme != "https" || u.Host == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" || secret == "" || strings.ContainsAny(secret, " \r\n\t") {
		return nil, errors.New("invalid shared model configuration")
	}
	ln, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		return nil, err
	}
	p := &FlashRelay{store: s, upstream: strings.TrimRight(base, "/") + "/chat/completions", secret: secret, local: "http://" + ln.Addr().String() + "/v1", tickets: make(map[string]grant),
		client: &http.Client{Timeout: 15 * time.Minute, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}}
	s.FlashRelay = p
	s.UsersRepo.sharedFlashEnabled = true
	srv := &http.Server{Handler: p, ReadTimeout: 30 * time.Second, IdleTimeout: time.Minute}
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
	return id > 0
}

// WithFlash always copies the credential map. Never persist the returned user.
func (p *FlashRelay) WithFlash(u domain.User, runner string, execute bool) domain.User {
	if p == nil || runner != "" || u.HasExecutorCredential("dsh") || !p.allowed(u.ID) {
		return u
	}
	key := catalogOnly
	if execute {
		key = rand.Text()
		p.mu.Lock()
		now := time.Now()
		for k, v := range p.tickets {
			if !now.Before(v.until) {
				delete(p.tickets, k)
			}
		}
		p.tickets[key] = grant{u.ID, now.Add(time.Hour)}
		p.mu.Unlock()
	}
	c := make(map[string]domain.AgentCLICredential)
	maps.Copy(c, u.AgentCLICredentials)
	c["dsh"] = domain.AgentCLICredential{APIKey: key, APIKeyConfigured: true, BaseURL: p.local, Protocol: "chat", Models: []domain.CLIModel{{ID: SharedFlash, Name: SharedFlash}}}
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
	p.mu.Lock()
	g, ok := p.tickets[key]
	p.mu.Unlock()
	if !bearer || !ok || !time.Now().Before(g.until) || !p.allowed(g.user) {
		w.WriteHeader(403)
		return
	}
	raw, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 16<<20))
	var body map[string]json.RawMessage
	if err != nil || json.Unmarshal(raw, &body) != nil || string(body["model"]) != "\""+SharedFlash+"\"" {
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
	req, err := http.NewRequestWithContext(r.Context(), "POST", p.upstream, bytes.NewReader(raw))
	if err != nil {
		w.WriteHeader(500)
		return
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+p.secret)
	resp, err := p.client.Do(req)
	if err != nil {
		w.WriteHeader(502)
		return
	}
	defer resp.Body.Close()
	log.Printf("shared model user=%d model=%s status=%d", g.user, SharedFlash, resp.StatusCode)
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
