package gitwork

import (
	"encoding/hex"
	"os"
)

// Legacy Gogs expects the personal token as the Basic username. Keep the
// original secret in storage and only adapt the authorized transport.
func GitBasicAuth(scope, user, token string) (string, string) {
	if scope != "" && scope == os.Getenv("LOOPFORGE_LEGACY_GOGS_SCOPE") && len(token) == 40 {
		if _, err := hex.DecodeString(token); err == nil {
			return token, "x-oauth-basic"
		}
	}
	return user, token
}
