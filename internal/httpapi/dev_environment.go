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
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
)

//go:embed dev_start.py
var devStart string

//go:embed dev_server.cjs
var devServer string

type devApp struct {
	Name       string `json:"name"`
	Title      string `json:"title"`
	Port       int    `json:"port"`
	Path       string `json:"path"`
	Branch     string `json:"branch"`
	Repository string `json:"repository"`
	Remote     string `json:"-"`
}
type devKey struct {
	User                          int64
	Project, Issue, Session, Name string
}
type devInstance struct {
	Run     string    `json:"run"`
	Branch  string    `json:"branch"`
	Dir     string    `json:"dir"`
	Status  string    `json:"status"`
	Hash    string    `json:"hash"`
	Log     string    `json:"log,omitempty"`
	Error   string    `json:"error,omitempty"`
	Service string    `json:"-"`
	Last    time.Time `json:"-"`
}
type devEnvironmentHandlers struct {
	*assistantHandlers
	mu        sync.Mutex
	instances map[devKey]devInstance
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
	if err != nil || owner != user.ID {
		c.JSON(403, gin.H{"error": "请在自己的对话中关联同一需求，使用独立环境"})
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
	key := devKey{User: user.ID, Project: issue.ProjectID, Issue: issue.ID, Session: id}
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
		for _, app := range apps {
			key.Name = app.Name
			h.mu.Lock()
			v, exists := h.instances[key]
			h.mu.Unlock()
			if !exists {
				continue
			}
			if v.Run != "" && v.Status != "starting" && v.Status != "stopping" {
				run, found := h.repo.RunState(v.Run)
				if !found || !run.LiveWorkspace() || run.ID != conv.WorkspaceRunID || run.ExecutionContext.ResponsibleUserID != user.ID || !run.WorkspaceCleanedAt.IsZero() {
					v.Status = "expired"
				} else if root, reason := h.engine.LocalRunWorkspace(run); reason == "" {
					readDevState(root, app.Name, &v, c.Query("log") == app.Name, user)
					if v.Error != "" {
						v.Status = "error"
					}
				}
			}
			state[app.Name] = v
		}
		c.JSON(200, gin.H{"issue": issue.ID, "number": issue.Number, "title": issue.Title, "apps": apps, "state": state, "perUser": devLimit("LOOPFORGE_DEV_PER_USER", 3), "total": devLimit("LOOPFORGE_DEV_TOTAL", 10), "idle": int(engine.ConversationWorkspaceIdleTimeout().Minutes())})
		return
	}
	var body struct{ Issue, Name, Branch, Operation string }
	if c.ShouldBindJSON(&body) != nil || body.Issue != issue.ID || !slices.Contains([]string{"start", "stop", "restart"}, body.Operation) {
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
	if !stop && (app.Repository == "" || !domain.ValidNewWorkBranchName(body.Branch) || issue.Completed() || conv.RunID != "" || conv.Execution().RunnerID != "") {
		c.JSON(409, gin.H{"error": "请选择有效分支，并使用未完成需求的云端普通对话"})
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
	if !stop {
		users, total := 0, 0
		for k, v := range h.instances {
			if k == key || (v.Error != "" && v.Run == "") {
				continue
			}
			if k.User == key.User && k.Project == key.Project && k.Issue == key.Issue && k.Name == key.Name {
				h.mu.Unlock()
				c.JSON(409, gin.H{"error": "当前需求的该工程已在你的其他会话启动，请回原会话预览或停止"})
				return
			}
			if k.Session == id && k.Issue != key.Issue {
				h.mu.Unlock()
				c.JSON(409, gin.H{"error": "此会话仍有其他需求的环境，请使用新对话"})
				return
			}
			total++
			if k.User == user.ID {
				users++
			}
		}
		if users >= devLimit("LOOPFORGE_DEV_PER_USER", 3) || total >= devLimit("LOOPFORGE_DEV_TOTAL", 10) {
			h.mu.Unlock()
			c.JSON(409, gin.H{"error": "已达开发环境并发上限，请停止闲置服务"})
			return
		}
	}
	v := old
	if stop {
		v.Status = "stopping"
	} else {
		v.Status = "starting"
		v.Branch = body.Branch
		v.Error = ""
	}
	v.Last = time.Now()
	h.instances[key] = v
	h.mu.Unlock()
	go h.execute(key, user, app, old, body.Branch, stop)
	c.JSON(202, gin.H{"status": v.Status})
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
		var s struct{ Status, Hash string }
		if json.NewDecoder(io.LimitReader(f, 2048)).Decode(&s) == nil && slices.Contains([]string{"installing", "building", "ready", "error"}, s.Status) {
			v.Status = s.Status
			v.Hash = s.Hash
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

func (h *devEnvironmentHandlers) execute(k devKey, user domain.User, a devApp, old devInstance, branch string, stop bool) {
	lock := &h.locks[sha256.Sum256([]byte(k.Session))[0]%32]
	lock.Lock()
	defer lock.Unlock()
	ctx, cancel := context.WithTimeout(context.Background(), 6*time.Minute)
	defer cancel()
	var err error
	defer func() {
		if err == nil {
			return
		}
		h.mu.Lock()
		defer h.mu.Unlock()
		if old.Run != "" {
			old.Status = "error"
			old.Error = err.Error()
			h.instances[k] = old
			return
		}
		h.instances[k] = devInstance{Branch: branch, Status: "error", Error: err.Error(), Last: time.Now()}
	}()
	conv, ok := h.repo.AssistantSession(k.User, k.Session)
	if !stop && (!ok || conv.ProjectID != k.Project || conv.IssueID != k.Issue) {
		err = errors.New("需求已变更")
		return
	}
	var list []string
	if !stop {
		ctx, list, err = h.branches(ctx, k.User, a)
		if err != nil {
			return
		}
		if !slices.Contains(list, branch) {
			err = errors.New("远程分支不存在，未切换到其他分支")
			return
		}
	}
	if old.Run != "" {
		if r, ok := h.repo.RunState(old.Run); ok && r.ExecutionContext.ResponsibleUserID == k.User && r.WorkspaceCleanedAt.IsZero() && r.LiveWorkspace() {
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
	if conv.WorkspaceRunID == "" {
		gateway := agentToolGateway{deps: h.deps}
		s := &AgentToolSession{User: user, UserID: k.User, ChatOwnerID: k.User, ChatSessionID: k.Session, ProjectID: k.Project, SandboxProfileID: conv.SandboxProfileID}
		b, e := gateway.bindConversationWorkspace(ctx, s, workspaceOpenChoice{SandboxID: repo.GenericDockerSandboxID})
		if e != nil {
			err = errors.New("工作区创建失败，请检查云端 Docker 沙箱")
			return
		}
		conv.WorkspaceRunID = b.Run.ID
	}
	run, found := h.repo.RunState(conv.WorkspaceRunID)
	if !found || !run.IsWorkspace() || run.CancelRequested || !conversationMayBind(conv, run, k.Project) || run.ExecutionContext.ResponsibleUserID != k.User || h.engine.RunUsesNativeSandbox(run) {
		err = errors.New("需要本人对话的 Docker 工作区，请检查执行环境")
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
	dir, e := devCheckout(ctx, root, a, branch)
	if e != nil {
		err = e
		return
	}
	conv, ok = h.repo.AssistantSession(k.User, k.Session)
	if !ok || conv.IssueID != k.Issue || conv.WorkspaceRunID != run.ID {
		err = errors.New("需求或工作区已切换")
		return
	}
	data, _ := json.Marshal(gin.H{"name": a.Name, "port": a.Port, "dir": dir, "timeout": devLimit("LOOPFORGE_DEV_INSTALL_SECONDS", 600)})
	quote := func(s string) string { return "'" + strings.ReplaceAll(s, "'", "'\\''") + "'" }
	cmd := "exec python3 -c " + quote(devStart) + " " + quote(string(data)) + " " + quote(devServer)
	service := "lf-" + a.Name
	if _, e := h.engine.WorkspacePreviewService(ctx, run, domain.WorkspacePreviewServiceRequest{Operation: "stop", Name: service}); e != nil {
		err = errors.New("准备预览进程失败，请检查 Docker 沙箱")
		return
	}
	result, e := h.engine.WorkspacePreviewService(ctx, run, domain.WorkspacePreviewServiceRequest{Operation: "start", Name: service, Command: cmd})
	if e != nil || result.Status != "running" {
		err = errors.New("开发服务启动失败，请检查 Docker 工作区")
		return
	}
	h.mu.Lock()
	h.instances[k] = devInstance{Status: "building", Run: run.ID, Branch: branch, Dir: dir, Service: service, Last: time.Now()}
	h.mu.Unlock()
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
			if v.Run == "" || v.Error == "服务进程已退出，请查看日志并重启" {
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
									v.Error = "服务进程已退出，请查看日志并重启"
									h.instances[k] = v
								} else {
									delete(h.instances, k)
								}
							}
							h.mu.Unlock()
							continue
						}
					}
					conv, ok := h.repo.AssistantSession(k.User, k.Session)
					if !ok || conv.WorkspaceRunID != v.Run || conv.IssueID != k.Issue || conv.ProjectID != k.Project {
						h.mu.Lock()
						if h.instances[k] == v {
							old := v
							v.Status = "stopping"
							h.instances[k] = v
							go h.execute(k, domain.User{}, devApp{}, old, "", true)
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
