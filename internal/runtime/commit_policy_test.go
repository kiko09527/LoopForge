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
