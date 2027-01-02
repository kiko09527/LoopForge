package httpapi

import (
	"agentflow/internal/domain"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"github.com/gin-gonic/gin"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestDevEnvironment(t *testing.T) {
	t.Setenv("AGENTFLOW_AUTH_REQUIRED", "true")
	h, u := workbenchFixture(t)
	d := &devEnvironmentHandlers{assistantHandlers: h, instances: map[devKey]devInstance{}}
	dir := t.TempDir()
	file := filepath.Join(dir, "catalog")
	t.Setenv("LOOPFORGE_REPOSITORY_CATALOG_FILE", file)
	if err := os.WriteFile(file, []byte(`[{"name":"scrm-system","url":"https://example.org/team/scrm-system.git"},{"name":"huiyuan-system","url":"https://example.org/team/huiyuan-system.git"}]`), 0600); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"scrm-system", "huiyuan-system"} {
		if err := h.repo.PutRepository(domain.Repository{ID: name, Name: name, ProjectID: "workbench", CloneURL: "https://example.org/team/" + name, DefaultBranch: "master"}); err != nil {
			t.Fatal(err)
		}
	}
	issue := domain.Issue{ID: "need1", ProjectID: "workbench", Title: "test", Status: "todo", RepositoryIDs: []string{"scrm-system"}, RepositoryBranches: map[string]string{"scrm-system": "Feature-R1"}}
	if err := h.repo.PutIssue(issue); err != nil {
		t.Fatal(err)
	}
	if err := h.repo.PutAssistantSession(u.ID, domain.AssistantSession{ID: "chat-demo", ProjectID: "workbench", IssueID: issue.ID}); err != nil {
		t.Fatal(err)
	}
	actor, session := u, "chat-demo"
	call := func(method, body string, code int) string {
		c, r := workbenchContext(actor, method, "/api/assistant/sessions/"+session+"/dev-environment", bytes.NewBufferString(body))
		c.Params = gin.Params{{Key: "id", Value: session}}
		d.handle(c)
		if r.Code != code {
			t.Fatalf("%d %s", r.Code, r.Body.String())
		}
		return r.Body.String()
	}
	var res struct{ Apps []devApp }
	if err := json.Unmarshal([]byte(call("GET", "", 200)), &res); err != nil || len(res.Apps) != 3 || res.Apps[0].Branch != "Feature-R1" || res.Apps[1].Branch != "master" || res.Apps[2].Repository != "" {
		t.Fatal(res, err)
	}
	call("POST", `{"issue":"other","name":"scrm-system","operation":"start","branch":"master"}`, 409)
	call("POST", `{"issue":"need1","name":"scrm-system","operation":"start","branch":"--upload-pack"}`, 409)
	call("POST", `{"issue":"need1","name":"benefit-app","operation":"start","branch":"master"}`, 409)
	newUser := func(login string) domain.User {
		if err := h.repo.PutUser(domain.User{LoginName: login}); err != nil {
			t.Fatal(err)
		}
		user, _ := h.repo.UserByLoginName(login)
		return user
	}
	member, outsider, viewer := newUser("member"), newUser("outside"), newUser("viewer")
	project, _ := h.repo.Project(issue.ProjectID)
	project.Members = []domain.ProjectMember{{UserID: member.ID, Role: "member"}, {UserID: viewer.ID, Role: "viewer"}}
	if err := h.repo.PutProject(project); err != nil {
		t.Fatal(err)
	}
	key := devKey{Project: project.ID, Issue: issue.ID, Name: "scrm-system"}
	d.instances[key] = devInstance{source: devSource{Owner: u.ID, User: u.ID, Session: session}, Branch: "shared-branch", Status: "ready"}
	actor = member
	if !strings.Contains(call("GET", "", 200), "shared-branch") {
		t.Fatal("member cannot view original chat")
	}
	session = "chat-member"
	if err := h.repo.PutAssistantSession(member.ID, domain.AssistantSession{ID: session, ProjectID: project.ID, IssueID: issue.ID}); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(call("GET", "", 200), "shared-branch") {
		t.Fatal("missing shared environment")
	}
	call("POST", `{"issue":"need1","name":"scrm-system","operation":"start","branch":"master"}`, 409)
	issue.ID = "need2"
	if err := h.repo.PutIssue(issue); err != nil {
		t.Fatal(err)
	}
	session = "chat-other"
	if err := h.repo.PutAssistantSession(member.ID, domain.AssistantSession{ID: session, ProjectID: project.ID, IssueID: issue.ID}); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(call("GET", "", 200), "shared-branch") {
		t.Fatal("cross-issue leak")
	}
	session = "chat-demo"
	run := domain.Run{ID: "preview-run", Kind: domain.RunKindWorkspace, Status: "running", ExecutionContext: domain.TelemetryContext{ProjectID: project.ID, ResponsibleUserID: u.ID}}
	if err := h.repo.PutRun(run); err != nil {
		t.Fatal(err)
	}
	browser := browserHandlers{deps: h.deps}
	for _, who := range []domain.User{outsider, viewer, member} {
		actor = who
		if who.ID != member.ID {
			call("GET", "", 403)
			call("POST", `{"issue":"need1","name":"scrm-system","operation":"stop"}`, 403)
		}
		for _, port := range []string{"8090", "8085"} {
			c, _ := workbenchContext(who, "GET", "/devpreview/preview-run/"+port+"/", bytes.NewBuffer(nil))
			if _, allowed := browser.devServerRun(c, run.ID); allowed != (who.ID == member.ID) {
				t.Fatalf("preview access %s %s", who.LoginName, port)
			}
		}
	}
	session = "chat-member"
	call("POST", `{"issue":"need1","name":"scrm-system","operation":"stop"}`, 202)
	for deadline := time.Now().Add(2 * time.Second); ; {
		d.mu.Lock()
		_, exists := d.instances[key]
		d.mu.Unlock()
		if !exists {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("member stop did not remove shared environment")
		}
		time.Sleep(time.Millisecond)
	}
	session = "chat-demo"
	for _, op := range []string{"start", "restart"} {
		call("POST", `{"issue":"need1","name":"scrm-system","operation":"`+op+`","branch":"master"}`, 202)
		for deadline := time.Now().Add(2 * time.Second); ; {
			d.mu.Lock()
			state := d.instances[key]
			d.mu.Unlock()
			if state.Status == "error" {
				if state.source.User != member.ID || state.source.Owner != u.ID || state.source.Session != session || state.Error != "请先配置个人 Git 凭据" {
					t.Fatalf("unexpected %s identity or error: %+v", op, state)
				}
				break
			}
			if time.Now().After(deadline) {
				t.Fatal("member operation timed out")
			}
			time.Sleep(time.Millisecond)
		}
	}
	conv, _ := h.repo.AssistantSession(u.ID, session)
	conv.WorkspaceRunID = run.ID
	if err := h.repo.PutAssistantSession(u.ID, conv); err != nil {
		t.Fatal(err)
	}
	v := devInstance{Run: run.ID, source: devSource{Owner: u.ID, Session: session, User: member.ID}}
	if !d.bound(key, v, run) {
		t.Fatal("shared workspace binding not recognized")
	}
	browser.devEnvs = d
	v.Status, v.Service, v.Dir = "starting", "lf-scrm-system", "private-directory"
	d.instances[key] = v
	for _, tc := range []struct {
		who  domain.User
		port int
		code int
	}{{member, 8090, 200}, {member, 8085, 410}, {outsider, 8090, 403}, {viewer, 8090, 403}} {
		c, w := workbenchContext(tc.who, "GET", devServerPrefix(run.ID, tc.port)+"/__lf_build", bytes.NewBuffer(nil))
		browser.proxyDevServer(c, run.ID, tc.port, "/__lf_build")
		c.Writer.WriteHeaderNow()
		if w.Code != tc.code || strings.Contains(w.Body.String(), v.Dir) || (tc.code == 200 && !strings.Contains(w.Body.String(), "starting")) {
			t.Fatalf("unexpected build response: %d %s", w.Code, w.Body.String())
		}
	}
	key.Issue = "need2"
	if d.bound(key, v, run) {
		t.Fatal("workspace shared across requirements")
	}
}
func TestDevCheckout(t *testing.T) {
	root := t.TempDir()
	remote := t.TempDir()
	git := func(dir string, args ...string) {
		cmd := exec.Command("git", args...)
		cmd.Dir = dir
		if b, e := cmd.CombinedOutput(); e != nil {
			t.Fatalf("%s %v", b, e)
		}
	}
	git(remote, "init")
	git(remote, "symbolic-ref", "HEAD", "refs/heads/master")
	git(remote, "-c", "user.name=Test", "-c", "user.email=test@example.org", "commit", "--allow-empty", "-m", "base")
	git(remote, "branch", "Feature-R1")
	a := devApp{Name: "demo", Remote: remote}
	first, err := devCheckout(context.Background(), root, a, "Feature-R1")
	if err != nil {
		t.Fatal(err)
	}
	f := filepath.Join(root, first, "unsaved.js")
	if err = os.WriteFile(f, []byte("pending"), 0600); err != nil {
		t.Fatal(err)
	}
	secondRoot := t.TempDir()
	second, err := devCheckout(context.Background(), secondRoot, a, "master")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(secondRoot, second, "unsaved.js")); !os.IsNotExist(err) {
		t.Fatal("edit visible in another requirement")
	}
	other, err := devCheckout(context.Background(), root, a, "master")
	if err != nil || first == other {
		t.Fatal(other, err)
	}
	again, err := devCheckout(context.Background(), root, a, "Feature-R1")
	if err != nil || again != first {
		t.Fatal(again, err)
	}
	if b, err := os.ReadFile(f); err != nil || string(b) != "pending" {
		t.Fatal(err)
	}
}

func TestDevEnvironmentPreviewError(t *testing.T) {
	for _, tc := range []struct{ reason, want string }{{"docker create: signal: killed", "超时"}, {"permission denied", "权限不足"}, {"no space left", "磁盘空间不足"}, {"other", "进程未就绪"}} {
		e := devPreviewError("run-example", "scrm-system", "检查预览进程", context.Background(), errors.New(tc.reason+" secret-marker"))
		if !strings.Contains(e.Error(), tc.want) || strings.Contains(e.Error(), "secret-marker") {
			t.Fatal(e)
		}
	}
}

func TestDevEnvironmentRegistry(t *testing.T) {
	for _, bad := range []string{"https://user:pass@example.org", "file:///etc", "https://example.org/?token=secret"} {
		t.Setenv("LOOPFORGE_DEV_NPM_REGISTRY", bad)
		if devRegistry("alpha", "demo") != "" {
			t.Fatal("unsafe registry passed")
		}
	}
	t.Setenv("LOOPFORGE_DEV_NPM_REGISTRY", "https://example.org/npm/")
	if devRegistry("alpha", "demo") != "https://example.org/npm/" {
		t.Fatal("registry not configured")
	}
}
func TestDevEnvironmentLargeBundle(t *testing.T) {
	c, w := workbenchContext(domain.User{}, "GET", "/main.js", bytes.NewBuffer(nil))
	data := strings.Repeat("x", 13<<20)
	state := domain.BrowserState{HTTP: &domain.BrowserHTTPResponse{Status: 200, Header: map[string][]string{"Content-Type": {"application/javascript"}, "Set-Cookie": {"sid=test"}}}}
	writeWorkspacePreview(c, state, strings.NewReader(data), "/devpreview/run/8085", 8085)
	if w.Code != 200 || w.Body.Len() != len(data) || !strings.Contains(w.Header().Get("Set-Cookie"), "af_devpreview_run_8085_") {
		t.Fatal(w.Code, w.Body.Len(), w.Header())
	}
}

func TestDevEnvironmentInstallPaths(t *testing.T) {
	for _, mode := range []string{"cached", "cold", "project"} {
		t.Run(mode, func(t *testing.T) {
			root := t.TempDir()
			put := func(path, data string) {
				path = filepath.Join(root, path)
				if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(path, []byte(data), 0700); err != nil {
					t.Fatal(err)
				}
			}
			put("app/package.json", "{}")
			put("bin/node", "#!/bin/sh\necho node >> ../called\n")
			put("bin/npm", "#!/bin/sh\necho npm \"$@\" >> ../called\n")
			if mode == "cached" {
				put("app/node_modules/.bin/webpack", "")
			}
			if mode == "project" {
				put("app/.npmrc", "registry=https://project.example/")
			}
			cmd := exec.Command("python3", "-c", devStart, `{"dir":"app","name":"test","port":8085,"timeout":5,"registry":"https://registry.example/"}`, "")
			cmd.Dir = root
			cmd.Env = append(os.Environ(), "PATH="+filepath.Join(root, "bin")+":"+os.Getenv("PATH"))
			if out, err := cmd.CombinedOutput(); err != nil {
				t.Fatal(err, string(out))
			}
			out, err := os.ReadFile(filepath.Join(root, "called"))
			if err != nil || !strings.HasSuffix(string(out), "node\n") || strings.Contains(string(out), "npm install") != (mode != "cached") || strings.Contains(string(out), "--registry=https://registry.example/") != (mode == "cold") {
				t.Fatal(string(out), err)
			}
		})
	}
}

func TestDevEnvironmentRegistryScope(t *testing.T) {
	const key = "LOOPFORGE_DEV_NPM_REGISTRY_SCRM_SYSTEM"
	t.Setenv("LOOPFORGE_DEV_NPM_REGISTRY", "")
	t.Setenv(key, "https://registry.example/")
	t.Setenv(key+"_PROJECT", "alpha")
	for _, tc := range []struct{ project, app, want string }{
		{"alpha", "scrm-system", "https://registry.example/"},
		{"beta", "scrm-system", ""},
		{"alpha", "huiyuan-system", ""},
		{"alpha", "benefit-app", ""},
	} {
		if got := devRegistry(tc.project, tc.app); got != tc.want {
			t.Errorf("%v: %q", tc, got)
		}
	}
	t.Setenv(key+"_PROJECT", "")
	if devRegistry("beta", "scrm-system") == "" {
		t.Fatal("missing repository default")
	}
}

func TestDevEnvironmentRestartPort(t *testing.T) {
	// Force the server side into TIME_WAIT by closing the accepted socket first.
	cmd := exec.Command("python3", "-c", `
import json, socket, subprocess, sys
from pathlib import Path
Path("app").mkdir()
Path("bin").mkdir()
for name in ("npm","node"):
    path=Path("bin")/name
    path.write_text("#!/bin/sh\necho "+name+" >> ../called\n")
    path.chmod(0o700)
with socket.socket() as server:
    server.setsockopt(socket.SOL_SOCKET,socket.SO_REUSEADDR,1)
    server.bind(("127.0.0.1",0))
    server.listen()
    addr=server.getsockname()
    cfg=json.dumps(dict(dir="app",name="test",port=addr[1],timeout=5))
    args=[sys.executable,"-c",sys.argv[1],cfg,""]
    assert subprocess.run(args).returncode != 0
    assert not Path("called").exists()
    with socket.create_connection(addr,timeout=3) as client:
        conn,_=server.accept()
        conn.close()
        assert client.recv(1)==b""
subprocess.run(args,check=True)
assert Path("called").read_text()=="npm\nnode\n"
`, devStart)
	cmd.Dir = t.TempDir()
	cmd.Env = append(os.Environ(), "PATH="+filepath.Join(cmd.Dir, "bin")+":"+os.Getenv("PATH"))
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatal(err, string(out))
	}
}

func TestDevProfileOrigin(t *testing.T) {
	t.Setenv("LOOPFORGE_DEV_PROFILE_CHAT", "")
	t.Setenv("LOOPFORGE_DEV_PROFILE_PROJECT", "selected")
	const origin = "https://preview.example.org"
	t.Setenv("LOOPFORGE_DEV_PROFILE_ORIGIN", origin)
	if devProfileOrigin("selected", "chat-demo", "") != origin || devProfileOrigin("other", "chat-demo", "") != "" || devProfileOrigin("", "chat-demo", "") != "" {
		t.Fatal("profile must be restricted to the configured project")
	}
	for _, invalid := range []string{"", "http://preview.example.org", "https://user@example.org", "https://example.org/path", "https://example.org?q", "https://example.org#test"} {
		t.Setenv("LOOPFORGE_DEV_PROFILE_ORIGIN", invalid)
		if devProfileOrigin("selected", "chat-demo", "") != "" {
			t.Errorf("accepted invalid origin %q", invalid)
		}
	}
}

func TestDevProfileChatScope(t *testing.T) {
	const origin = "https://preview.example.org"
	t.Setenv("LOOPFORGE_DEV_PROFILE_ORIGIN", origin)
	t.Setenv("LOOPFORGE_DEV_PROFILE_PROJECT", "")
	t.Setenv("LOOPFORGE_DEV_PROFILE_CHAT", "")
	if devProfileOrigin("p", "demo", "") != "" {
		t.Fatal("missing scope must disable profile")
	}
	t.Setenv("LOOPFORGE_DEV_PROFILE_CHAT", "demo")
	if devProfileOrigin("p", "demo", "") != origin || devProfileOrigin("p", "other", "") != "" {
		t.Fatal("profile limited to selected workspace chat")
	}
	t.Setenv("LOOPFORGE_DEV_PROFILE_PROJECT", "other")
	if devProfileOrigin("p", "demo", "") != "" {
		t.Fatal("both restrictions must hold when configured")
	}
}

func TestDevDiagnostic(t *testing.T) {
	root := t.TempDir()
	dir := filepath.Join(root, ".agentflow", "dev-services")
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	var v devInstance
	for _, status := range []string{"error", "ready"} {
		data, _ := json.Marshal(map[string]string{"status": status, "diagnostic": "index.js (1:14)\npassword=example-secret\n" + strings.Repeat("文", 5000)})
		if err := os.WriteFile(filepath.Join(dir, "app.json"), data, 0600); err != nil {
			t.Fatal(err)
		}
		readDevState(root, "app", &v, false, domain.User{})
		if status == "error" && (!strings.Contains(v.Diagnostic, "index.js (1:14)") || strings.Contains(v.Diagnostic, "example-secret") || len([]rune(v.Diagnostic)) > 4096) {
			t.Fatal("invalid or unsanitized diagnostic")
		}
		if status == "ready" && v.Diagnostic != "" {
			t.Fatal("stale diagnostic")
		}
	}
}

func TestDevMiniLockedDependenciesAndMissingBuild(t *testing.T) {
	root := t.TempDir()
	for name, body := range map[string]string{
		"app/package.json":                      `{"devDependencies":{"@tarojs/cli":"3.6.15","webpack":"^5.88.2"}}`,
		"app/yarn.lock":                         "webpack@^5.88.2:\n  version \"5.89.0\"\nenhanced-resolve@^5.15.0, enhanced-resolve@^5.7.0:\n  version \"5.15.0\"\n",
		"app/node_modules/.bin/taro":            "",
		"app/node_modules/webpack/package.json": `{"version":"5.114.5"}`,
		"bin/npm":                               "#!/bin/sh\necho \"$@\" >> \"$CALLS\"\n",
	} {
		path := filepath.Join(root, name)
		if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(body), 0700); err != nil {
			t.Fatal(err)
		}
	}
	cmd := exec.Command("python3", "-c", devStart, `{"dir":"app","name":"benefit-app","port":0,"timeout":5}`, "")
	cmd.Dir = root
	cmd.Env = append(os.Environ(), "CALLS="+filepath.Join(root, "called"), "PATH="+filepath.Join(root, "bin")+":"+os.Getenv("PATH"))
	if cmd.Run() == nil {
		t.Fatal("missing test package ignored")
	}
	calls, err := os.ReadFile(filepath.Join(root, "called"))
	if err != nil || !strings.Contains(string(calls), "install --no-save webpack@5.89.0 enhanced-resolve@5.15.0") || !strings.Contains(string(calls), "run build:weapp:test") || strings.Contains(string(calls), "dev:weapp") {
		t.Fatal(string(calls), err)
	}
	var v devInstance
	readDevState(root, "benefit-app", &v, false, domain.User{})
	if v.Status != "error" {
		t.Fatal(v.Status)
	}
}

func TestDevSandboxTimeout(t *testing.T) {
	for value, minutes := range map[string]time.Duration{"": 8, "0": 8, "12": 12, "90": 30} {
		t.Setenv("LOOPFORGE_DEV_WARM_MINUTES", value)
		if got := devSandboxTimeout(); got != minutes*time.Minute {
			t.Fatalf("warm timeout for %q = %v", value, got)
		}
	}
}

func TestDevMiniTestPackageOnly(t *testing.T) {
	root := t.TempDir()
	for name, body := range map[string]string{
		"app/node_modules/.bin/taro": "",
		"app/dist/weapp/app.js":      "old",
		"app/project.config.json":    "{}",
		"bin/npm": `#!/bin/sh
set -e
test "$*" = "run build:weapp:test"
test ! -e dist/weapp/app.js
mkdir -p dist/weapp
echo test >dist/weapp/app.js
echo '{}' >dist/weapp/app.json
echo "Webpack Compiled successfully"
`,
	} {
		path := filepath.Join(root, name)
		if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(body), 0700); err != nil {
			t.Fatal(err)
		}
	}
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "python3", "-c", devStart, `{"dir":"app","name":"benefit-app","port":0,"timeout":5}`, "")
	cmd.Dir = root
	cmd.Env = append(os.Environ(), "PATH="+filepath.Join(root, "bin")+":"+os.Getenv("PATH"))
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() { cancel(); cmd.Wait() }()
	for ctx.Err() == nil {
		var v devInstance
		readDevState(root, "benefit-app", &v, false, domain.User{})
		if v.Status == "error" {
			t.Fatal("test build failed")
		}
		if v.Status == "ready" {
			for file, want := range map[string]string{
				"app/dist/weapp/app.js":                                "old",
				".agentflow/dev-services/weapp-test/dist/weapp/app.js": "test",
			} {
				got, err := os.ReadFile(filepath.Join(root, file))
				if err != nil || strings.TrimSpace(string(got)) != want {
					t.Fatal(file, err)
				}
			}
			return
		}
		time.Sleep(30 * time.Millisecond)
	}
	t.Fatal("package was not ready")
}

func TestDevMiniRendererLock(t *testing.T) {
	cmd := exec.Command("python3", "-c", `
import sys
from pathlib import Path
from tempfile import TemporaryDirectory
with TemporaryDirectory() as directory:
    import os
    os.chdir(directory)
    Path("app").mkdir()
    sys.argv = ["runner", '{"name":"benefit-app","port":0,"dir":"app"}']
    exec(sys.stdin.read().split("with log.absolute().open")[0])
    manifest = {"dependencies":{"preact":"^10.11.3"}, "devDependencies":{"@tarojs/plugin-framework-react":"^3.6.16"}}
    lock = '''preact@^10.0.0:
  version "10.29.8"
preact@^10.11.3, preact@~10.11.1:
  version "10.11.3"
"@tarojs/plugin-framework-react@^3.6.16":
  version "3.6.19"
'''
    assert locked_renderer_versions(manifest, lock)=={"preact":"10.11.3","@tarojs/plugin-framework-react":"3.6.19"}
    assert not locked_renderer_versions(manifest, "")
`)
	cmd.Stdin = strings.NewReader(devStart)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatal(string(out), err)
	}
}

func TestDevAdditionalGrant(t *testing.T) {
	for _, prefix := range []string{"LOOPFORGE_DEV_PROFILE", "LOOPFORGE_WECHAT"} {
		t.Setenv(prefix+"_PROJECT", "")
		t.Setenv(prefix+"_CHAT", "old")
		t.Setenv(prefix+"_EXTRA", "new:one")
	}
	t.Setenv("LOOPFORGE_DEV_PROFILE_ORIGIN", "https://preview.example.org")
	t.Setenv("LOOPFORGE_WECHAT_APPID", "wx0123456789abcdef")
	t.Setenv("LOOPFORGE_WECHAT_IMAGE", "sha256:"+strings.Repeat("a", 64))
	check := func(chat, issue string, web, mini bool) {
		t.Helper()
		if (devProfileOrigin("p", chat, issue) != "") != web || miniEnabled("p", chat, issue) != mini {
			t.Errorf("wrong scope for %q %q", chat, issue)
		}
	}
	check("old", "two", true, true)
	check("new", "one", true, true)
	check("new", "two", false, false)
	check("new", "", false, false)
	check("other", "one", false, false)
	t.Setenv("LOOPFORGE_DEV_PROFILE_EXTRA", "new:one,second:two,,invalid:,bad:x:y")
	check("new", "one", true, true)
	check("second", "two", true, false)
	check("second", "one", false, false)
	check("new", "two", false, false)
	check("new", "one,second:two", false, false)
	check("bad", "x:y", false, false)
	check("invalid", "", false, false)
	t.Setenv("LOOPFORGE_WECHAT_EXTRA", "new:")
	check("new", "one", true, false)
	check("new", "", false, false)
	t.Setenv("LOOPFORGE_DEV_PROFILE_ORIGIN", "http://preview.example.org")
	check("new", "one", false, false)
}

func TestDevEntryQuery(t *testing.T) {
	t.Setenv("LOOPFORGE_DEV_ENV_8085", "app-local.example")
	for raw, want := range map[string]string{
		"": "previewEnv=app-local.example",
		"x=1%20a": "x=1%20a&previewEnv=app-local.example",
		"previewEnv=other": "previewEnv=app-local.example",
		"previewEnv=other&previewEnv=app-local.example": "previewEnv=app-local.example",
		"previewEnv=app-local.example&lfLoginReturn=1": "previewEnv=app-local.example&lfLoginReturn=1",
	} {
		if got := devEntryQuery(8085, raw); got != want || devEntryQuery(8085, got) != got {
			t.Errorf("unexpected route query for %q: %q", raw, got)
		}
	}
	t.Setenv("LOOPFORGE_DEV_ENV_8085", "invalid&other=1")
	if devEntryQuery(8085, "") != "" || devEntryQuery(3000, "x") != "x" {
		t.Fatal("unexpected environment override")
	}
}
