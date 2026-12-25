package gitwork

import (
	"context"
	"errors"
	"fmt"
	"strings"
)

// DeploymentChanges checks the frozen baseline, including changes not yet
// committed. A missing baseline must never be interpreted as an empty diff.
func DeploymentChanges(ctx context.Context, dir string) (bool, error) {
	w, err := openWorkspaceInspection(ctx, dir)
	if err != nil {
		return false, err
	}
	defer w.root.Close()
	base, err := w.baseline()
	if err != nil || !isObjectID(base) {
		return false, fmt.Errorf("无法确认检出基线")
	}
	status, err := w.git(nil, append([]string{"status", "--porcelain", "--", "."}, ExcludePathspecs...)...)
	if err != nil {
		return false, err
	}
	if len(status) > 0 {
		return true, nil
	}
	diff, err := w.git(nil, append([]string{"diff", "--name-only", base, "HEAD", "--", "."}, ExcludePathspecs...)...)
	return len(diff) > 0, err
}

// PushForDeployment never assumes the local tracking ref proves a remote push.
func PushForDeployment(ctx context.Context, dir, remote, branch, message string, existing bool) (string, error) {
	if err := RequireOnWorkBranch(ctx, dir, branch); err != nil {
		return "", err
	}
	for _, args := range [][]string{{"remote", "get-url", "origin"}, {"remote", "get-url", "--push", "--all", "origin"}} {
		actual, err := C(ctx, dir, args...)
		if err != nil || actual != remote {
			return "", fmt.Errorf("远端地址与绑定仓库不一致")
		}
	}
	push := PushWorkBranch
	if existing {
		push = PushExistingWorkBranch
	}
	if _, err := push(ctx, dir, branch, message); err != nil {
		if errors.Is(err, ErrCommitSubject) {
			return "", err
		}
		return "", fmt.Errorf("提交或推送失败，请核对分支与 Git 权限")
	}
	sha, ok := RevParse(ctx, dir, "HEAD")
	if !ok || !isObjectID(sha) {
		return "", fmt.Errorf("无法读取提交号")
	}
	ref := "refs/heads/" + branch
	out, err := C(ctx, dir, "ls-remote", "--heads", "--", remote, ref)
	if err != nil || strings.TrimSpace(out) != sha+"\t"+ref {
		return "", fmt.Errorf("远端分支未确认指向本次提交")
	}
	return sha, nil
}
