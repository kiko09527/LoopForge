package httpapi

import (
	"agentflow/internal/domain"
	"agentflow/internal/engine"
	"agentflow/internal/gitwork"
	"agentflow/internal/procwatch"
	"agentflow/internal/repo"
	"context"
	"crypto/sha256"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/gin-gonic/gin"
	"io"
	"log"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
)

//go:embed dev_start.py
var devStart string

//go:embed dev_redirect.cjs
var devRedirectLoader string

//go:embed dev_server.cjs
var devServer string

type devApp struct {
	Limit      int    `json:"limit"`
	Used       int    `json:"used"`
	Name       string `json:"name"`
	Title      string `json:"title"`
	Port       int    `json:"port"`
	Path       string `json:"path"`
	Branch     string `json:"branch"`
	Repository string `json:"repository"`
	Remote     string `json:"-"`
}
type devKey struct {
	Project, Issue, Name string
}

// Keep the workspace binding separate from the member authorizing Git operations.
type devSource struct {
	Owner, User int64
	Session     string
}
type devInstance struct {
	claim      string
	source     devSource
	Run        string    `json:"run"`
	Branch     string    `json:"branch"`
	Dir        string    `json:"dir"`
	Status     string    `json:"status"`
	Diagnostic string    `json:"diagnostic,omitempty"`
	Hash       string    `json:"hash"`
	Progress   string    `json:"progress,omitempty"`
	Log        string    `json:"log,omitempty"`
	Error      string    `json:"error,omitempty"`
	Service    string    `json:"-"`
	Last       time.Time `json:"-"`
}
type devEnvironmentHandlers struct {
	*assistantHandlers
	mu        sync.Mutex
	instances map[devKey]devInstance
	qr        map[qrKey]*qrJob
	locks     [32]sync.Mutex
}

func (h *devEnvironmentHandlers) apps(issue domain.Issue) ([]devApp, error) {
	apps := []devApp{{Name: "scrm-system", Title: "商家中心", Port: 8090, Path: "/user/login"}, {Name: "huiyuan-system", Title: "星济运营平台", Port: 8085, Path: "/home"}, {Name: "benefit-app", Title: "高济健康 Pro", Path: "dist/weapp/"}}
	catalog, err := repositoryCatalog()
	if err != nil {
		return nil, err
	}
	repos := h.repo.Repositories()
	for i := range apps {
		a := &apps[i]
		a.Branch = "master"
		for _, preset := range catalog {
			if preset.Name != a.Name {
				continue
			}
			for _, r := range repos {
				if r.ProjectID == issue.ProjectID && gitwork.SameCheckoutOrigin(preset.URL, r.CloneURL) {
					a.Repository = r.ID
					a.Remote = preset.URL
					if branch := issue.WorkBranchForRepository(r.ID); branch != "" {
						a.Branch = branch
					}
					break
				}
			}
		}
	}
	return apps, nil
}
func (h *devEnvironmentHandlers) branches(ctx context.Context, user int64, a devApp) (context.Context, []string, error) {
	ep, ok := gitwork.GitHTTPRemoteEndpoint(a.Remote)
	if !ok {
		return ctx, nil, errors.New("工程未关联或仓库地址无效")
	}
	if ep.Scheme == "http" {
		if allowed, err := h.repo.PlatformGitHTTPHostAuthorized(ctx, ep.Authority); err != nil || !allowed {
			return ctx, nil, errors.New("仓库主机未经平台授权")
		}
	}
	cred, ok := h.repo.GitHTTPCredentialForHost(ctx, user, ep.Scope())
	if !ok {
		return ctx, nil, errors.New("请先配置个人 Git 凭据")
	}
	ctx = gitwork.WithHTTPCredentials(ctx, map[string]gitwork.HTTPCredential{ep.Scope(): {Username: cred.GitUsername(), Token: cred.Token}})
	probe, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	raw, err := gitwork.Run(probe, "", "ls-remote", "--heads", "--", a.Remote)
	if err != nil {
		if strings.Contains(raw, "403") || strings.Contains(raw, "401") || strings.Contains(raw, "denied") {
			return ctx, nil, errors.New("Git 拒绝访问，请检查个人令牌与工程读取权限")
		}
		return ctx, nil, errors.New("读取远程分支失败，请检查仓库连接和个人 Git 凭据")
	}
	branches := []string{}
	for _, line := range strings.Split(raw, "\n") {
		if _, b, ok := strings.Cut(line, "\trefs/heads/"); ok && domain.ValidNewWorkBranchName(b) {
			branches = append(branches, b)
		}
	}
	return ctx, branches, nil
}
func (h *devEnvironmentHandlers) handle(c *gin.Context) {
	c.Header("Cache-Control", "private, no-store")
	actor, ok := h.requestUser(c.Request, true)
	if !ok {
		c.JSON(401, gin.H{"error": "请先登录"})
		return
	}
	user, ok := h.repo.User(actor.ID)
	if !ok {
		c.JSON(403, gin.H{"error": "用户不可用"})
		return
	}
	id := c.Param("id")
	owner, _, err := h.conversationScope(c, id, "", "", user.ID)
	if err != nil {
		c.JSON(403, gin.H{"error": "无权访问该项目对话"})
		return
	}
	conv, ok := h.repo.AssistantSession(owner, id)
	if !ok || conv.ProjectID == "" || !h.workbenchProjectAllowed(c, conv.ProjectID, user.ID) || !h.speakerProjectWriter(conv.ProjectID, user, user.ID) {
		c.JSON(403, gin.H{"error": "需要项目开发权限"})
		return
	}
	issue, ok := h.workbenchIssue(conv.ProjectID, conv.IssueID)
	if !ok {
		c.JSON(409, gin.H{"error": "请先在当前对话中关联需求"})
		return
	}
	apps, err := h.apps(issue)
	if err != nil {
		c.JSON(500, gin.H{"error": "工程清单不可用"})
		return
	}
	ctx := c.Request.Context()
	key := devKey{Project: issue.ProjectID, Issue: issue.ID}
	if c.Request.Method == "GET" {
		if name := c.Query("name"); name != "" {
			for _, a := range apps {
				if a.Name == name && a.Repository != "" {
					_, list, err := h.branches(ctx, user.ID, a)
					if err != nil {
						c.JSON(422, gin.H{"error": err.Error()})
						return
					}
					c.JSON(200, list)
					return
				}
			}
			c.JSON(404, gin.H{"error": "项目未关联工程"})
			return
		}
		state := map[string]devInstance{}
		h.mu.Lock()
		snapshot := make(map[devKey]devInstance, len(h.instances))
		usage := make(map[string]int)
		for k, v := range h.instances {
			snapshot[k] = v
			if v.occupiesSlot() {
				usage[k.Name]++
			}
		}
		h.mu.Unlock()
		for i, app := range apps {
			apps[i].Limit, apps[i].Used = devAppLimit(app.Name), usage[app.Name]
			key.Name = app.Name
			v, exists := snapshot[key]
			if !exists {
				continue
			}
			if v.Run != "" && v.Status != "starting" && v.Status != "stopping" {
				run, found := h.repo.RunState(v.Run)
				if !found || !run.LiveWorkspace() || !h.bound(key, v, run) || !run.WorkspaceCleanedAt.IsZero() {
					v.Status = "expired"
				} else if root, reason := h.engine.LocalRunWorkspace(run); reason == "" {
					readDevState(root, app.Name, &v, c.Query("log") == app.Name, user)
					h.redactDevOutput(&v, run, user.ID)
					if v.Error != "" {
						v.Status = "error"
					}
				}
			}
			state[app.Name] = v
		}
		c.JSON(200, gin.H{"wechat": miniEnabled(issue.ProjectID, id, issue.ID), "issue": issue.ID, "number": issue.Number, "title": issue.Title, "apps": apps, "state": state, "perUser": devLimit("LOOPFORGE_DEV_PER_USER", 3), "total": devLimit("LOOPFORGE_DEV_TOTAL", 10), "idle": int(engine.ConversationWorkspaceIdleTimeout().Minutes())})
		return
	}
	var body struct{ Issue, Name, Branch, Operation string }
	if c.ShouldBindJSON(&body) != nil || body.Issue != issue.ID || !slices.Contains([]string{"start", "stop", "restart", "qr-start", "qr-status", "qr-close"}, body.Operation) {
		c.JSON(409, gin.H{"error": "需求已变化或请求无效，请刷新"})
		return
	}
	key.Name = body.Name
	var app devApp
	for _, a := range apps {
		if a.Name == key.Name {
			app = a
		}
	}
	if app.Name == "" {
		c.JSON(400, gin.H{"error": "未知工程"})
		return
	}
	stop := body.Operation == "stop"
	if !stop && (app.Repository == "" || !domain.ValidNewWorkBranchName(body.Branch) || issue.Completed()) {
		c.JSON(409, gin.H{"error": "请选择有效分支，并使用未完成需求的云端普通对话"})
		return
	}
	if strings.HasPrefix(body.Operation, "qr-") {
		if c.GetHeader("Origin") != os.Getenv("LOOPFORGE_WECHAT_ORIGIN") || !strings.HasPrefix(c.GetHeader("Origin"), "https://") || c.GetHeader("X-LoopForge-Preview") != "wechat" || c.ContentType() != "application/json" {
			c.JSON(403, gin.H{"error": "无效的预览请求"})
			return
		}
		h.miniAction(c, qrKey{key, user.ID, id}, body.Branch, body.Operation)
		return
	}
	h.mu.Lock()
	old, exists := h.instances[key]
	if exists && (old.Status == "starting" || old.Status == "stopping" || (!stop && body.Operation == "start" && old.Error == "")) {
		h.mu.Unlock()
		c.JSON(409, gin.H{"error": "环境已启动或正在操作，请刷新后再试"})
		return
	}
	if stop && !exists {
		h.mu.Unlock()
		c.JSON(200, gin.H{})
		return
	}
	source := devSource{Owner: owner, Session: id, User: user.ID}
	if old.Run != "" {
		source = old.source
		if !stop {
			source.User = user.ID
		}
	} else if !stop && (conv.RunID != "" || conv.Execution().RunnerID != "") {
		h.mu.Unlock()
		c.JSON(409, gin.H{"error": "请使用云端普通对话启动开发环境"})
		return
	}
	if !stop {
		if err := h.checkCapacity(key, source, app); err != nil {
			h.mu.Unlock()
			c.JSON(409, gin.H{"error": err.Error()})
			return
		}
	}
	v := old
	v.source = source
	if stop {
		v.Status = "stopping"
	} else {
		v.Status = "starting"
		v.Progress = "等待当前工作区的其他操作完成"
		v.Branch = body.Branch
		v.Error = ""
	}
	v.Last = time.Now()
	h.instances[key] = v
	h.mu.Unlock()
	go h.execute(key, source, user, app, old, body.Branch, stop)
	c.JSON(202, gin.H{"status": v.Status})
}

func (h *devEnvironmentHandlers) bound(k devKey, v devInstance, run domain.Run) bool {
	conv, ok := h.repo.AssistantSession(v.source.Owner, v.source.Session)
	return ok && conv.ProjectID == k.Project && conv.IssueID == k.Issue && conv.WorkspaceRunID == v.Run && run.ID == v.Run && run.IsWorkspace() && conversationMayBind(conv, run, k.Project)
}

var devSecret = regexp.MustCompile(`(?i)(password|passwd|secret|token|api[_-]?key|cookie)["']?\s*[:=]\s*[^\r\n]+`)

func (h *devEnvironmentHandlers) redactDevOutput(v *devInstance, run domain.Run, viewer int64) {
	if v.Log == "" && v.Diagnostic == "" {
		return
	}
	seen := map[int64]bool{}
	for _, uid := range []int64{viewer, v.source.User, v.source.Owner, run.ExecutionContext.ResponsibleUserID} {
		if uid > 0 && !seen[uid] {
			seen[uid] = true
			if u, ok := h.repo.User(uid); ok {
				v.Log = redactAgentToolResult(v.Log, u)
				v.Diagnostic = redactAgentToolResult(v.Diagnostic, u)
			}
		}
	}
}

func readDevState(root, name string, v *devInstance, logs bool, user domain.User) {
	base, err := os.OpenRoot(root)
	if err != nil {
		return
	}
	defer base.Close()
	path := ".agentflow/dev-services/" + name
	open := func(name string) (*os.File, error) {
		if info, e := base.Lstat(name); e != nil || !info.Mode().IsRegular() {
			return nil, errors.New("状态文件不可用")
		}
		f, err := base.OpenFile(name, os.O_RDONLY, 0)
		if err != nil {
			return nil, err
		}
		if stat, e := f.Stat(); e != nil || !stat.Mode().IsRegular() {
			f.Close()
			return nil, errors.New("无效的状态文件")
		}
		return f, nil
	}
	if f, err := open(path + ".json"); err == nil {
		defer f.Close()
		var s struct{ Status, Hash, Diagnostic string }
		if json.NewDecoder(io.LimitReader(f, 32768)).Decode(&s) == nil && slices.Contains([]string{"installing", "building", "ready", "error"}, s.Status) {
			v.Status = s.Status
			v.Hash = s.Hash
			v.Diagnostic = ""
			if s.Status == "error" {
				detail := redactAgentToolResult(devSecret.ReplaceAllString(s.Diagnostic, "$1=[redacted]"), user)
				runes := []rune(detail)
				v.Diagnostic = string(runes[:min(len(runes), 4096)])
			}
		}
	}
	if logs {
		if f, err := open(path + ".log"); err == nil {
			defer f.Close()
			if info, err := f.Stat(); err == nil && info.Mode().IsRegular() {
				if info.Size() > 12000 {
					f.Seek(-12000, io.SeekEnd)
				}
				data, _ := io.ReadAll(io.LimitReader(f, 12000))
				v.Log = redactAgentToolResult(string(data), user)
			}
		}
	}
}

// Rootless Docker with vfs copies the image on create. Allow workspace
// restoration and process checks their own time outside that cold start.
func devSandboxTimeout() time.Duration {
	return time.Duration(min(devLimit("LOOPFORGE_DEV_WARM_MINUTES", 8), 30)) * time.Minute
}

func (h *devEnvironmentHandlers) execute(k devKey, source devSource, user domain.User, a devApp, old devInstance, branch string, stop bool) {
	lock := &h.locks[sha256.Sum256([]byte(source.Session))[0]%32]
	lock.Lock()
	defer lock.Unlock()
	warmTimeout := devSandboxTimeout()
	timeout := 6 * time.Minute
	if !stop {
		timeout += warmTimeout
	}
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	var err error
	defer func() {
		if err == nil {
			return
		}
		h.mu.Lock()
		defer h.mu.Unlock()
		if old.Run != "" {
			old.Progress = ""
			old.Status = "error"
			if old.Error != devExited {
				old.Error = err.Error()
			}
			h.instances[k] = old
			return
		}
		h.instances[k] = devInstance{source: source, Branch: branch, Status: "error", Error: err.Error(), Last: time.Now()}
	}()
	conv, ok := h.repo.AssistantSession(source.Owner, source.Session)
	if !stop && (!ok || conv.ProjectID != k.Project || conv.IssueID != k.Issue || conv.RunID != "" || conv.Execution().RunnerID != "" || (old.Run != "" && conv.WorkspaceRunID != old.Run)) {
		err = errors.New("需求已变更")
		return
	}
	progress := func(step string) {
		h.mu.Lock()
		defer h.mu.Unlock()
		v := h.instances[k]
		v.Progress = step
		h.instances[k] = v
	}
	var list []string
	if !stop {
		progress("校验 Git 权限和远程分支")
		ctx, list, err = h.branches(ctx, source.User, a)
		if err != nil {
			return
		}
		if !slices.Contains(list, branch) {
			err = errors.New("远程分支不存在，未切换到其他分支")
			return
		}
	}
	if old.Run != "" {
		if r, ok := h.repo.RunState(old.Run); ok && r.IsWorkspace() && !r.IsPersonalWorkspace() && r.ExecutionContext.ProjectID == k.Project && r.WorkspaceCleanedAt.IsZero() && r.LiveWorkspace() {
			_, e := h.engine.WorkspacePreviewService(ctx, r, domain.WorkspacePreviewServiceRequest{Name: old.Service, Operation: "stop"})
			if e != nil {
				err = errors.New("停止失败，请检查工作区后重试")
				return
			}
		}
		old = devInstance{}
	}
	if stop {
		h.mu.Lock()
		delete(h.instances, k)
		h.mu.Unlock()
		return
	}
	progress("准备需求工作区")
	if conv.WorkspaceRunID == "" {
		gateway := agentToolGateway{deps: h.deps}
		s := &AgentToolSession{User: user, UserID: source.User, ChatOwnerID: source.Owner, ChatSessionID: source.Session, ProjectID: k.Project, SandboxProfileID: conv.SandboxProfileID}
		b, e := gateway.bindConversationWorkspace(ctx, s, workspaceOpenChoice{SandboxID: repo.GenericDockerSandboxID})
		if e != nil {
			err = errors.New("工作区创建失败，请检查云端 Docker 沙箱")
			return
		}
		conv.WorkspaceRunID = b.Run.ID
	}
	run, found := h.repo.RunState(conv.WorkspaceRunID)
	if !found || !run.IsWorkspace() || run.CancelRequested || !conversationMayBind(conv, run, k.Project) || h.engine.RunUsesNativeSandbox(run) {
		err = errors.New("需要项目对话的 Docker 工作区，请检查执行环境")
		return
	}
	if err = h.claimRun(k, run.ID); err != nil {
		return
	}
	turn := newAssistantWorkspaceTurn(h.engine, cancel)
	defer turn.close(context.Background())
	ctx, err = turn.lease(ctx, run.ID)
	if err != nil {
		err = errors.New("工作区忙或准备失败，请等待当前操作结束后重试")
		return
	}
	root, reason := h.engine.LocalRunWorkspace(run)
	if reason != "" {
		err = errors.New(reason)
		return
	}
	progress("检查本地代码，首次使用需克隆远程分支")
	dir, e := devCheckout(ctx, root, a, branch)
	if e != nil {
		err = e
		return
	}
	conv, ok = h.repo.AssistantSession(source.Owner, source.Session)
	if !ok || conv.ProjectID != k.Project || conv.IssueID != k.Issue || conv.WorkspaceRunID != run.ID {
		err = errors.New("需求或工作区已切换")
		return
	}
	progress(fmt.Sprintf("启动 Docker 沙箱，首次准备最多 %d 分钟", warmTimeout/time.Minute))
	warm, cancelWarm := context.WithTimeout(ctx, warmTimeout)
	e = h.engine.WarmLocalPreviewSandbox(warm, run)
	if e != nil {
		err = devPreviewError(run.ID, a.Name, "启动 Docker 沙箱", warm, e)
		cancelWarm()
		return
	}
	cancelWarm()
	conv, ok = h.repo.AssistantSession(source.Owner, source.Session)
	if !ok || conv.ProjectID != k.Project || conv.IssueID != k.Issue || conv.WorkspaceRunID != run.ID {
		err = errors.New("需求或工作区已切换")
		return
	}
	progress("检查预览进程")
	data, _ := json.Marshal(gin.H{"name": a.Name, "port": a.Port, "dir": dir, "registry": devRegistry(k.Project, a.Name), "timeout": devLimit("LOOPFORGE_DEV_INSTALL_SECONDS", 900)})
	quote := func(s string) string { return "'" + strings.ReplaceAll(s, "'", "'\\''") + "'" }
	cmd := "exec python3 -c " + quote(devStart) + " " + quote(string(data)) + " " + quote("const previewLoaderSource = "+strconv.Quote(devRedirectLoader)+";\n"+devServer)
	service := "lf-" + a.Name
	if _, e := h.engine.WorkspacePreviewService(ctx, run, domain.WorkspacePreviewServiceRequest{Operation: "stop", Name: service}); e != nil {
		err = devPreviewError(run.ID, a.Name, "检查预览进程", ctx, e)
		return
	}
	progress("启动预览进程")
	result, e := h.engine.WorkspacePreviewService(ctx, run, domain.WorkspacePreviewServiceRequest{Operation: "start", Name: service, Command: cmd})
	if e != nil || result.Status != "running" {
		err = devPreviewError(run.ID, a.Name, "启动预览进程", ctx, e)
		return
	}
	h.mu.Lock()
	h.instances[k] = devInstance{source: source, Status: "building", Run: run.ID, Branch: branch, Dir: dir, Service: service, Last: time.Now()}
	h.mu.Unlock()
}

func devPreviewError(run, name, step string, ctx context.Context, cause error) error {
	detail := "进程未就绪，请检查沙箱运行状态"
	msg := strings.ToLower(fmt.Sprint(cause))
	switch {
	case errors.Is(ctx.Err(), context.DeadlineExceeded) || errors.Is(cause, context.DeadlineExceeded) || strings.Contains(msg, "deadline exceeded") || strings.Contains(msg, "signal: killed"):
		detail = "操作超时或进程被终止，请检查沙箱资源"
	case strings.Contains(msg, "permission denied"):
		detail = "权限不足，请检查 Docker 和工作区目录权限"
	case strings.Contains(msg, "no space left"):
		detail = "磁盘空间不足"
	case strings.Contains(msg, "docker create"):
		detail = "Docker 容器创建失败，请检查镜像和挂载配置"
	case strings.Contains(msg, "docker start"):
		detail = "Docker 容器启动失败"
	case strings.Contains(msg, "python3"):
		detail = "沙箱内 Python 预览控制程序执行失败"
	}
	log.Printf("dev preview run=%s app=%s step=%s cause=%T detail=%s", run, name, step, cause, detail)
	return fmt.Errorf("%s失败，%s（工作区 %s）", step, detail, run)
}

func devCheckout(ctx context.Context, root string, a devApp, branch string) (string, error) {
	for _, co := range gitwork.CheckoutsIncludingNested(ctx, root) {
		if gitwork.SameCheckoutOrigin(co.Origin, a.Remote) && gitwork.CheckoutBranch(ctx, filepath.Join(root, co.Dir)) == branch {
			return co.Dir, nil
		}
	}
	// Clone in a private sibling, never execute host Git with a workspace's config.
	stage, err := os.MkdirTemp(filepath.Dir(root), ".lf-clone-")
	if err != nil {
		return "", errors.New("无法创建临时目录")
	}
	defer os.RemoveAll(stage)
	_, err = gitwork.WatchClone(ctx, stage, procwatch.Options{Label: "准备预览代码"}, gitwork.CloneOptions{Shallow: true, SingleBranch: true}, "--branch", branch, "--", a.Remote, "source")
	if err != nil {
		return "", errors.New("克隆失败，请检查仓库权限和连接")
	}
	dir := a.Name
	if _, err = os.Lstat(filepath.Join(root, dir)); !os.IsNotExist(err) {
		dir = fmt.Sprintf("%s-%x", a.Name, sha256.Sum256([]byte(branch)))
	}
	if _, err = os.Lstat(filepath.Join(root, dir)); !os.IsNotExist(err) {
		return "", errors.New("目录已存在，已保留原有改动")
	}
	if err = os.Rename(filepath.Join(stage, "source"), filepath.Join(root, dir)); err != nil {
		return "", errors.New("无法放入工作区，未覆盖已有文件")
	}
	return dir, nil
}

func (h *devEnvironmentHandlers) managedPreview(run domain.Run, port int) (string, bool) {
	k, v, ok := h.lookupPreview(run, port)
	if !ok || v.Status == "stopping" {
		return "", false
	}
	return devProfileOrigin(k.Project, v.source.Session, k.Issue), true
}

func (h *devEnvironmentHandlers) buildState(run domain.Run, port int) (devInstance, bool) {
	k, v, ok := h.lookupPreview(run, port)
	if !ok || !h.bound(k, v, run) {
		return devInstance{}, false
	}
	if v.Status != "starting" && v.Status != "stopping" && v.Error == "" {
		if root, reason := h.engine.LocalRunWorkspace(run); reason == "" {
			readDevState(root, k.Name, &v, false, domain.User{})
		}
	}
	return v, true
}

func (h *devEnvironmentHandlers) lookupPreview(run domain.Run, port int) (devKey, devInstance, bool) {
	name := map[int]string{8090: "scrm-system", 8085: "huiyuan-system"}[port]
	if name == "" || !run.LiveWorkspace() {
		return devKey{}, devInstance{}, false
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	for k, v := range h.instances {
		if k.Name == name && v.Run == run.ID && k.Project == run.ExecutionContext.ProjectID && v.Service == "lf-"+name {
			return k, v, true
		}
	}
	return devKey{}, devInstance{}, false
}

// Web grants are exact chat:issue pairs. Never combine a chat from one
// entry with an issue from another. WeChat retains its single grant.
func devScopeAllowed(prefix, project, session, issue string) bool {
	if project == "" {
		return false
	}
	extra := os.Getenv(prefix + "_EXTRA")
	if session != "" && issue != "" && !strings.ContainsAny(session+issue, ",:") {
		pair := session + ":" + issue
		if extra == pair || (prefix == "LOOPFORGE_DEV_PROFILE" && slices.Contains(strings.Split(extra, ","), pair)) {
			return true
		}
	}
	target, chat := os.Getenv(prefix+"_PROJECT"), os.Getenv(prefix+"_CHAT")
	return (target != "" || chat != "") && (target == "" || target == project) && (chat == "" || chat == session)
}

// Only an administrator-selected project or chat on its dedicated HTTPS origin can
// opt in to the test application's display profile. Never infer it from
// previewEnv, a branch name, a request header or a parent-domain suffix.
func devProfileOrigin(project, session, issue string) string {
	if !devScopeAllowed("LOOPFORGE_DEV_PROFILE", project, session, issue) {
		return ""
	}
	raw := os.Getenv("LOOPFORGE_DEV_PROFILE_ORIGIN")
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "https" || u.Hostname() == "" || u.User != nil || raw != "https://"+u.Host {
		return ""
	}
	return raw
}

// A repository override may be limited to a single project. The sandbox
// still gives the checkout's own .npmrc precedence over this default.
func devRegistry(project, app string) string {
	key := "LOOPFORGE_DEV_NPM_REGISTRY"
	scoped := key + "_" + strings.ToUpper(strings.ReplaceAll(app, "-", "_"))
	if scope := strings.TrimSpace(os.Getenv(scoped + "_PROJECT")); scope == "" || scope == project {
		if _, ok := os.LookupEnv(scoped); ok {
			key = scoped
		}
	}
	raw := strings.TrimSpace(os.Getenv(key))
	u, err := url.Parse(raw)
	if err != nil || u.Hostname() == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" || (u.Scheme != "http" && u.Scheme != "https") {
		return ""
	}
	return u.String()
}

func devLimit(name string, fallback int) int {
	n, e := strconv.Atoi(os.Getenv(name))
	if e != nil || n < 1 || n > 86400 {
		return fallback
	}
	return n
}

func (h *devEnvironmentHandlers) sweep(ctx context.Context) {
	ticker := time.NewTicker(time.Minute)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
		h.mu.Lock()
		items := make(map[devKey]devInstance)
		for k, v := range h.instances {
			if v.Status != "starting" && v.Status != "stopping" {
				items[k] = v
			}
		}
		h.mu.Unlock()
		for k, v := range items {
			var expired bool
			if v.Run == "" || v.Error == devExited {
				expired = time.Since(v.Last) > 10*time.Minute
			} else {
				run, ok := h.repo.RunState(v.Run)
				expired = !ok || !run.LiveWorkspace()
				if !expired {
					// A preview may die during a container rebuild without producing a final state.
					if time.Since(v.Last) > time.Minute {
						probe, cancel := context.WithTimeout(ctx, 15*time.Second)
						state, err := h.engine.WorkspacePreviewService(probe, run, domain.WorkspacePreviewServiceRequest{Operation: "status", Name: v.Service})
						cancel()
						if err == nil && state.Status != "running" {
							h.mu.Lock()
							if h.instances[k] == v {
								if state.Status == "exited" {
									v.Last = time.Now()
									v.Status = "error"
									v.Error = devExited
									h.instances[k] = v
								} else {
									delete(h.instances, k)
								}
							}
							h.mu.Unlock()
							continue
						}
					}
					if !h.bound(k, v, run) {
						h.mu.Lock()
						if h.instances[k] == v {
							old := v
							v.Status = "stopping"
							h.instances[k] = v
							go h.execute(k, old.source, domain.User{}, devApp{}, old, "", true)
						}
						h.mu.Unlock()
					}
				}
			}
			if expired {
				h.mu.Lock()
				if h.instances[k] == v {
					delete(h.instances, k)
				}
				h.mu.Unlock()
			}
		}
	}
}
