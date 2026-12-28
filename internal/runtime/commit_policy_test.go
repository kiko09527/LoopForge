package runtime

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"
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

func TestProjectBranchWorkspaceGit(t *testing.T) {
	dir := t.TempDir()
	remote := filepath.Join(t.TempDir(), "fund.git")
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

	run(true, "init", "--bare", remote)
	// The simulated remote must not inherit the client's system hooks.
	run(true, "--git-dir="+remote, "config", "core.hooksPath", t.TempDir())
	run(true, "init", "-b", "legacy")
	run(true, "remote", "add", "origin", remote)
	run(true, "-c", "user.name=Test", "-c", "user.email=test@example.com", "commit", "--allow-empty", "-m", "base")
	run(true, "push", "-u", "origin", "legacy")
	if err := bindWorkspaceGitEnvironment(context.Background(), nil, dir, env, RunCredentials{GitBranchOwner: "ddzhao", GitBranchProject: "MPROJR12", GitUserName: "Test", GitUserEmail: "test@example.com"}); err != nil {
		t.Fatal(err)
	}
	for _, bad := range []string{"manual", "Feature-fund-ddzhao-MPROJ1234", "Feature-fund-ddzhao-MPROJ20000101", "Feature-fund-other-MPROJ1234", "Feature-ump-ddzhao-MPROJ1234", "Feature-fund-ddzhao-MPROJ12345", "Feature-fund-ddzhao-X1234", "master"} {
		run(false, "branch", bad)
		run(false, "push", "origin", "HEAD:refs/heads/"+bad)
	}
	run(true, "lf-branch", "legacy")
	run(false, "lf-branch", "legacy")
	branch := run(true, "branch", "--show-current")
	if branch != "Feature-fund-ddzhao-MPROJR12"+time.Now().UTC().Add(8*time.Hour).Format("20060102") {
		t.Fatal(branch)
	}
	run(true, "commit", "--allow-empty", "-m", "test")
	run(true, "push", "origin", branch)
	run(true, "checkout", "legacy")
	run(true, "commit", "--allow-empty", "-m", "update")
	run(true, "push", "origin", "legacy")
	catalog := filepath.Join(t.TempDir(), "catalog")
	if err := os.WriteFile(catalog, []byte(`[{"name":"fund"}]`), 0600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("LOOPFORGE_IPAAS_LINKS", "1")
	t.Setenv("LOOPFORGE_REPOSITORY_CATALOG_FILE", catalog)
	if err := bindWorkspaceGitEnvironment(context.Background(), nil, dir, env, RunCredentials{GitBranchOwner: "ddzhao", GitBranchProject: "MPROJR12"}); err != nil {
		t.Fatal(err)
	}
	run(false, "lf-branch", "legacy")
	run(false, "branch", "Feature-fund-ddzhao-MPROJ4555")
	run(false, "push", "origin", "HEAD:refs/heads/Feature-fund-ddzhao-MPROJ4555")
	run(true, "checkout", branch)
}
