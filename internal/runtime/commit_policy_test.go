package runtime

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

func TestCommitPolicyWorkspaceGit(t *testing.T) {
	dir := t.TempDir()
	remote := filepath.Join(t.TempDir(), "remote.git")
	env := map[string]string{}
	run := func(ok bool, args ...string) string {
		cmd := exec.Command("git", args...)
		cmd.Dir = dir
		cmd.Env = append(os.Environ(), "GIT_CONFIG_GLOBAL="+os.DevNull)
		for k, v := range env {
			cmd.Env = append(cmd.Env, k+"="+v)
		}
		out, err := cmd.CombinedOutput()
		if (err == nil) != ok {
			t.Fatalf("%v: %s %v", args, out, err)
		}
		return strings.TrimSpace(string(out))
	}
	bind := func(id string) {
		if err := bindWorkspaceGitEnvironment(context.Background(), nil, dir, env, RunCredentials{GitTicket: id, GitUserName: "Test", GitUserEmail: "test@example.test"}); err != nil {
			t.Fatal(err)
		}
	}
	bind("")
	run(true, "init", "--bare", remote)
	run(true, "init", "-b", "feature/example")
	run(true, "remote", "add", "origin", remote)
	run(true, "commit", "--allow-empty", "-m", "初始提交")
	if s := run(true, "log", "-1", "--format=%s"); !regexp.MustCompile(`^KHJZ-[0-9]{6}:初始提交$`).MatchString(s) {
		t.Fatal(s)
	}
	run(true, "checkout", "-b", "feature/KHJZ-222222")
	run(true, "commit", "--allow-empty", "-m", "KHJZ-333333:更新")
	if s := run(true, "log", "-1", "--format=%s"); s != "KHJZ-222222:更新" {
		t.Fatal(s)
	}
	bind("KHJZ-111111")
	run(true, "commit", "--allow-empty", "-m", "KHJZ-333333： 修复")
	if s := run(true, "log", "-1", "--format=%s"); s != "KHJZ-111111:修复" {
		t.Fatal(s)
	}
	run(false, "commit", "--allow-empty", "-m", "KHJZ-123456:")
	run(true, "push", "origin", "HEAD:refs/heads/test")
	run(true, "-c", "core.hooksPath="+os.DevNull, "commit", "--allow-empty", "-m", "bad")
	run(false, "push", "origin", "HEAD:refs/heads/test")
}

func TestMasterReadOnlyWorkspace(t *testing.T) {
	root := t.TempDir()
	seed := filepath.Join(root, "source")
	clone := filepath.Join(root, "clone")
	env := map[string]string{}
	run := func(dir string, ok bool, args ...string) string {
		cmd := exec.Command("git", args...)
		cmd.Dir = dir
		cmd.Env = append(os.Environ(), "GIT_CONFIG_GLOBAL="+os.DevNull)
		for k, v := range env {
			cmd.Env = append(cmd.Env, k+"="+v)
		}
		out, err := cmd.CombinedOutput()
		if (err == nil) != ok {
			t.Fatalf("%v: %s %v", args, out, err)
		}
		return strings.TrimSpace(string(out))
	}
	run(root, true, "init", "-b", "master", seed)
	run(seed, true, "-c", "user.name=dev", "-c", "user.email=d@example.org", "commit", "--allow-empty", "-m", "baseline")
	head := run(seed, true, "rev-parse", "master")
	if err := bindWorkspaceGitEnvironment(context.Background(), nil, root, env, RunCredentials{GitUserName: "Test", GitUserEmail: "test@example.org"}); err != nil {
		t.Fatal(err)
	}
	run(root, true, "clone", seed, clone)
	run(clone, true, "log", "-1", "master")
	run(clone, false, "commit", "--allow-empty", "-m", "invalid")
	run(clone, true, "switch", "-c", "feature/read", "master")
	run(clone, true, "commit", "--allow-empty", "-m", "开发")
	run(clone, true, "push", "origin", "feature/read")
	run(clone, false, "push", "origin", "HEAD:master")
	run(clone, false, "push", "origin", ":master")
	run(clone, false, "branch", "-D", "master")
	run(clone, false, "branch", "-f", "master", "HEAD")
	if run(clone, true, "rev-parse", "master") != head || run(seed, true, "rev-parse", "master") != head {
		t.Fatal("master changed")
	}
	run(clone, true, "branch", "temporary")
	run(clone, true, "branch", "-D", "temporary")
}
