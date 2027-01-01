package httpapi

import (
	"archive/tar"
	"bytes"
	"context"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"agentflow/internal/domain"
)

func TestDevMiniArchive(t *testing.T) {
	root := t.TempDir()
	dist := filepath.Join(root, "app/dist/weapp")
	if err := os.MkdirAll(dist, 0700); err != nil {
		t.Fatal(err)
	}
	const id = "wx1234567890abcdef"
	if err := os.WriteFile(filepath.Join(root, "app/project.config.json"), []byte(`{"appid":"`+id+`","miniprogramRoot":"dist/weapp/","libVersion":"3.8.12","scripts":{"beforePreview":"bad"}}`), 0600); err != nil {
		t.Fatal(err)
	}
	for _, file := range []string{"app.js", "app.json", "app.js.map", "private.key", ".env", "ext.json", "project.private.config.json"} {
		if err := os.WriteFile(filepath.Join(dist, file), []byte(file), 0600); err != nil {
			t.Fatal(err)
		}
	}
	if miniArchive(root, "app", "wxaaaaaaaaaaaaaaaa", io.Discard) == nil {
		t.Fatal("wrong app accepted")
	}
	var output bytes.Buffer
	if err := miniArchive(root, "app", id, &output); err != nil {
		t.Fatal(err)
	}
	tr := tar.NewReader(&output)
	for _, name := range []string{"project.config.json", "dist/weapp/app.js", "dist/weapp/app.json"} {
		header, err := tr.Next()
		if err != nil || header.Name != name {
			t.Fatal(name, err)
		}
		if body, err := io.ReadAll(tr); err != nil || bytes.Contains(body, []byte("beforePreview")) {
			t.Fatal("unexpected scripts")
		} else if name == "project.config.json" && (!bytes.Contains(body, []byte(`"libVersion":"3.8.12"`)) || !bytes.Contains(body, []byte(`"minifyWXSS":true`))) {
			t.Fatal("missing preview settings")
		}
	}
	if _, err := tr.Next(); err != io.EOF {
		t.Fatal("unexpected files")
	}
	if err := os.Symlink(filepath.Join(root, "app/project.config.json"), filepath.Join(dist, "other.js")); err != nil {
		t.Fatal(err)
	}
	if miniArchive(root, "app", id, io.Discard) == nil {
		t.Fatal("symlink accepted")
	}
}

func TestDevMiniViewerIsolation(t *testing.T) {
	t.Setenv("LOOPFORGE_WECHAT_PROJECT", "p")
	t.Setenv("LOOPFORGE_WECHAT_APPID", "wx1234567890abcdef")
	t.Setenv("LOOPFORGE_WECHAT_IMAGE", "sha256:"+strings.Repeat("b", 64))
	k := qrKey{devKey{"p", "issue", "benefit-app"}, 1, "chat"}
	v := devInstance{Run: "r", Branch: "feature"}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	h := devEnvironmentHandlers{instances: map[devKey]devInstance{k.devKey: v}, qr: map[qrKey]*qrJob{k: {instance: v, cancel: cancel, qrView: qrView{"login", "private-image"}}}}
	call := func(key qrKey, op string) string {
		c, w := workbenchContext(domain.User{ID: key.viewer}, "POST", "/", bytes.NewBuffer(nil))
		h.miniAction(c, key, v.Branch, op)
		return w.Body.String()
	}
	other := k
	other.viewer++
	if strings.Contains(call(other, "qr-status"), "private-image") || !strings.Contains(call(k, "qr-status"), "private-image") {
		t.Fatal("wrong QR scope")
	}
	call(other, "qr-close")
	if ctx.Err() != nil {
		t.Fatal("cross-user close")
	}
	call(k, "qr-close")
	if ctx.Err() == nil || len(h.qr) != 0 {
		t.Fatal("not canceled")
	}
}
