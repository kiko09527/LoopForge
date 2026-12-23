package gitwork

import (
	"strings"
	"testing"
)

func TestLegacyGogsScope(t *testing.T) {
	host := "http://git.example.org"
	t.Setenv("LOOPFORGE_LEGACY_GOGS_SCOPE", host)
	token := strings.Repeat("a", 40)
	for _, s := range []string{host, host + ":8080", "git.example.org", host + ".other"} {
		u, p := GitBasicAuth(s, "alice", token)
		if s == host {
			if u != token || p != "x-oauth-basic" {
				t.Fatal("not adapted")
			}
		} else if u != "alice" || p != token {
			t.Fatal("scope mismatch")
		}
	}
	if u, _ := GitBasicAuth(host, "alice", "password"); u != "alice" {
		t.Fatal("password changed")
	}
}
