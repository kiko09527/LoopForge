package httpapi

import (
	"archive/tar"
	"bufio"
	"context"
	"crypto/rand"
	_ "embed"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"agentflow/internal/domain"
	"github.com/gin-gonic/gin"
)

//go:embed dev_wechat.py
var wechatWorker string

type qrKey struct {
	devKey
	viewer  int64
	session string
}
type qrView struct {
	Status string `json:"status"`
	Image  string `json:"image,omitempty"`
}
type qrJob struct {
	qrView
	instance devInstance
	cancel   context.CancelFunc
	last     time.Time
}

var miniVersion = regexp.MustCompile(`^[0-9]{1,3}\.[0-9]{1,3}\.[0-9]{1,3}$`)
var miniID = regexp.MustCompile(`^wx[a-f0-9]{16}$`)

var miniImage = regexp.MustCompile(`^sha256:[a-f0-9]{64}$`)

func miniEnabled(project, session string) bool {
	target, chat := os.Getenv("LOOPFORGE_WECHAT_PROJECT"), os.Getenv("LOOPFORGE_WECHAT_CHAT")
	return project != "" && session != "" && (target != "" || chat != "") &&
		(target == "" || target == project) && (chat == "" || chat == session) &&
		miniID.MatchString(os.Getenv("LOOPFORGE_WECHAT_APPID")) && miniImage.MatchString(os.Getenv("LOOPFORGE_WECHAT_IMAGE"))
}

// Only exported regular build files may enter the disposable IDE. Never send
// project scripts, workspace configuration, source maps or host paths.
func miniArchive(root, dir, appid string, out io.Writer) error {
	base, err := os.OpenRoot(root)
	if err != nil {
		return err
	}
	defer base.Close()
	app, err := base.OpenRoot(dir)
	if err != nil {
		return err
	}
	defer app.Close()
	if info, e := app.Lstat("project.config.json"); e != nil || !info.Mode().IsRegular() {
		return errors.New("invalid project config")
	}
	config, err := app.Open("project.config.json")
	if err != nil {
		return err
	}
	defer config.Close()
	var cfg struct{ Appid, MiniprogramRoot, LibVersion string }
	if json.NewDecoder(io.LimitReader(config, 65536)).Decode(&cfg) != nil || !miniID.MatchString(appid) || cfg.Appid != appid || cfg.MiniprogramRoot != "dist/weapp/" {
		return errors.New("unexpected mini project")
	}
	dist, err := app.OpenRoot("dist/weapp")
	if err != nil {
		return err
	}
	defer dist.Close()
	tw := tar.NewWriter(out)
	version := ""
	if miniVersion.MatchString(cfg.LibVersion) {
		version = fmt.Sprintf(`"libVersion":"%s",`, cfg.LibVersion)
	}
	settings := fmt.Sprintf(`{"appid":"%s",%s"compileType":"miniprogram","miniprogramRoot":"dist/weapp/","setting":{"minified":true,"minifyWXSS":true,"minifyWXML":true,"postcss":true,"es6":true,"uploadWithSourceMap":false}}`, appid, version)
	if err = tw.WriteHeader(&tar.Header{Name: "project.config.json", Size: int64(len(settings)), Mode: 0600}); err != nil {
		return err
	}
	if _, err = io.WriteString(tw, settings); err != nil {
		return err
	}
	var total int64
	var count int
	required := map[string]bool{"app.js": false, "app.json": false}
	err = fs.WalkDir(dist.FS(), ".", func(path string, d fs.DirEntry, e error) error {
		if e != nil {
			return e
		}
		count++
		if count > 24000 || len(path) > 512 || strings.Contains(path, "\\") {
			return errors.New("invalid build tree")
		}
		if path != "." && strings.HasPrefix(d.Name(), ".") {
			if d.IsDir() {
				return fs.SkipDir
			}
			return nil
		}
		if d.IsDir() {
			return nil
		}
		if !d.Type().IsRegular() {
			return errors.New("unexpected file")
		}
		switch strings.ToLower(filepath.Ext(path)) {
		case ".js", ".json", ".wxml", ".wxss", ".wxs", ".png", ".jpg", ".jpeg", ".webp", ".gif", ".svg", ".ttf", ".woff", ".woff2", ".wasm", ".br", ".mp3", ".mp4", ".ico", ".bin":
		default:
			return nil
		}
		if d.Name() == "project.config.json" || d.Name() == "project.private.config.json" || d.Name() == "ext.json" {
			return nil
		}
		f, err := dist.Open(path)
		if err != nil {
			return err
		}
		defer f.Close()
		info, err := f.Stat()
		if err != nil || !info.Mode().IsRegular() {
			return errors.New("invalid output")
		}
		total += info.Size()
		if total > 128<<20 {
			return errors.New("package too large")
		}
		if _, ok := required[path]; ok {
			required[path] = info.Size() > 0
		}
		if err = tw.WriteHeader(&tar.Header{Name: "dist/weapp/" + path, Size: info.Size(), Mode: 0600}); err != nil {
			return err
		}
		_, err = io.CopyN(tw, f, info.Size())
		return err
	})
	if err != nil {
		return err
	}
	if !required["app.js"] || !required["app.json"] {
		return errors.New("incomplete package")
	}
	return tw.Close()
}

func (h *devEnvironmentHandlers) miniState(k qrKey, v devInstance) (string, string) {
	h.mu.Lock()
	current, ok := h.instances[k.devKey]
	h.mu.Unlock()
	if !ok || current.Run != v.Run || current.Last != v.Last || current.Branch != v.Branch || current.Error != "" || current.Status == "stopping" || current.Status == "starting" {
		return "", ""
	}
	run, ok := h.repo.RunState(v.Run)
	if !ok || !run.LiveWorkspace() || !run.WorkspaceCleanedAt.IsZero() || !h.bound(k.devKey, v, run) {
		return "", ""
	}
	root, reason := h.engine.LocalRunWorkspace(run)
	if reason != "" {
		return "", ""
	}
	var state devInstance
	readDevState(root, k.Name, &state, false, domain.User{})
	if state.Status != "ready" {
		return root, ""
	}
	return root, state.Hash
}

func (h *devEnvironmentHandlers) miniAction(c *gin.Context, k qrKey, branch, operation string) {
	if !miniEnabled(k.Project, k.session) || k.Name != "benefit-app" {
		c.JSON(409, gin.H{"error": "当前项目尚未配置远程微信工具"})
		return
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.qr == nil {
		h.qr = map[qrKey]*qrJob{}
	}
	job := h.qr[k]
	v, ok := h.instances[k.devKey]
	if job != nil && (!ok || v.Last != job.instance.Last || operation == "qr-close") {
		job.cancel()
		delete(h.qr, k)
		job = nil
	}
	if operation == "qr-close" {
		c.JSON(200, qrView{Status: "closed"})
		return
	}
	if !ok || v.Run == "" || v.Error != "" || v.Branch != branch || v.Status == "starting" || v.Status == "stopping" {
		c.JSON(409, gin.H{"error": "请等待当前分支编译完成"})
		return
	}
	if job == nil {
		if operation != "qr-start" {
			c.JSON(200, qrView{Status: "closed"})
			return
		}
		if len(h.qr) >= devAppLimit(k.Name) {
			c.JSON(429, gin.H{"error": "远程扫码席位已满，请稍后重试"})
			return
		}
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Minute)
		job = &qrJob{qrView: qrView{Status: "starting"}, instance: v, cancel: cancel, last: time.Now()}
		h.qr[k] = job
		go h.runMini(ctx, k, job)
	}
	job.last = time.Now()
	c.JSON(200, job.qrView)
}

func (h *devEnvironmentHandlers) runMini(ctx context.Context, k qrKey, job *qrJob) {
	defer job.cancel()
	defer func() {
		h.mu.Lock()
		if h.qr[k] == job {
			delete(h.qr, k)
		}
		h.mu.Unlock()
	}()
	publish := func(status, image string) {
		h.mu.Lock()
		defer h.mu.Unlock()
		job.qrView = qrView{status, image}
	}
	go func() {
		ticker := time.NewTicker(4 * time.Second)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				h.mu.Lock()
				stale := time.Since(job.last) > 35*time.Second || h.instances[k.devKey].Last != job.instance.Last
				h.mu.Unlock()
				if stale {
					job.cancel()
					return
				}
			}
		}
	}()
	if err := h.miniProcess(ctx, k, job, publish); err != nil && ctx.Err() == nil {
		status := "error"
		if e, ok := err.(miniFailure); ok {
			status = string(e)
		}
		publish(status, "")
		select {
		case <-ctx.Done():
		case <-time.After(30 * time.Second):
		}
	}
}

type miniFailure string

func (e miniFailure) Error() string { return string(e) }

func (h *devEnvironmentHandlers) miniProcess(ctx context.Context, k qrKey, job *qrJob, publish func(string, string)) error {
	_, initial := h.miniState(k, job.instance)
	if initial == "" {
		return errors.New("not ready")
	}
	var nonce [12]byte
	if _, err := rand.Read(nonce[:]); err != nil {
		return err
	}
	name := "lf-qr-" + hex.EncodeToString(nonce[:])
	cmd := exec.CommandContext(ctx, "docker", "run", "--pull=never", "--log-driver=none", "--rm", "--init", "-i", "--name", name, "--user=1000:1000", "--cap-drop=ALL", "--security-opt=no-new-privileges", "--memory=3g", "--cpus=2", "--pids-limit=384", "--read-only", "--tmpfs=/tmp:rw,nosuid,nodev,size=1400m", "--shm-size=256m", "-e", "HOME=/tmp", "--entrypoint=timeout", os.Getenv("LOOPFORGE_WECHAT_IMAGE"), "910", "xvfb-run", "-a", "-s", "-screen 0 1280x1024x24 -nolisten tcp", "python3", "-c", wechatWorker)
	input, err := cmd.StdinPipe()
	if err != nil {
		return err
	}
	output, err := cmd.StdoutPipe()
	if err != nil {
		return err
	}
	if err = cmd.Start(); err != nil {
		return err
	}
	defer func() {
		input.Close()
		cleanup, cancel := context.WithTimeout(context.Background(), 8*time.Second)
		defer cancel()
		exec.CommandContext(cleanup, "docker", "rm", "-f", name).Run()
		cmd.Process.Kill()
		cmd.Wait()
	}()
	scanner := bufio.NewScanner(output)
	scanner.Buffer(nil, 768<<10)
	last := ""
	for scanner.Scan() {
		var msg struct{ Event, Image string }
		if err = json.Unmarshal(scanner.Bytes(), &msg); err != nil {
			return err
		}
		switch msg.Event {
		case "preview_error", "preview_size", "preview_permission", "preview_network", "preview_timeout", "preview_compile", "preview_project":
			publish(msg.Event, "")
		case "unavailable", "login_timeout":
			return miniFailure(msg.Event)
		case "login", "preview":
			data, e := base64.StdEncoding.DecodeString(msg.Image)
			kind := http.DetectContentType(data)
			if e != nil || len(data) > 512<<10 || (kind != "image/png" && kind != "image/jpeg") {
				return errors.New("invalid QR")
			}
			publish(msg.Event, "data:"+kind+";base64,"+msg.Image)
		case "request":
			for {
				root, hash := h.miniState(k, job.instance)
				if root == "" {
					return errors.New("expired")
				}
				if hash == "" {
					publish("building", "")
				}
				if hash != "" && hash != last {
					publish("packing", "")
					if err = h.sendMini(k, job, root, hash, input); err != nil {
						return err
					}
					last = hash
					break
				}
				select {
				case <-ctx.Done():
					return ctx.Err()
				case <-time.After(3 * time.Second):
				}
			}
		default:
			return errors.New("unexpected event")
		}
	}
	return errors.New("IDE exited")
}
func (h *devEnvironmentHandlers) sendMini(k qrKey, job *qrJob, root, hash string, input io.Writer) error {
	f, err := os.CreateTemp("", "lf-pack-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	defer f.Close()
	if err = miniArchive(root, ".agentflow/dev-services/weapp-test", os.Getenv("LOOPFORGE_WECHAT_APPID"), f); err != nil {
		return err
	}
	if _, current := h.miniState(k, job.instance); current != hash {
		return errors.New("changed")
	}
	size, err := f.Seek(0, io.SeekCurrent)
	if err != nil {
		return err
	}
	if _, err = f.Seek(0, io.SeekStart); err != nil {
		return err
	}
	if _, err = fmt.Fprintln(input, size); err != nil {
		return err
	}
	_, err = io.Copy(input, f)
	return err
}
