package gitwork

import (
	"agentflow/internal/domain"
	"context"
	"errors"
	"fmt"
	"strings"
)

var ErrProtectedBranch = errors.New("master 为只读分支，请先创建或切换到开发分支")

func CheckBranchWrite(branch string) error {
	if domain.SameGitBranch(branch, "master") {
		return ErrProtectedBranch
	}
	return nil
}

func checkCurrentBranch(ctx context.Context, dir string) error {
	branch, err := C(ctx, dir, "branch", "--show-current")
	if err != nil {
		return fmt.Errorf("无法确认当前分支: %w", err)
	}
	return CheckBranchWrite(branch)
}

// Platform Push always takes a single final refspec.
func checkPush(args []string) error {
	if len(args) < 2 {
		return fmt.Errorf("缺少推送目标")
	}
	src, dst, explicit := strings.Cut(args[len(args)-1], ":")
	if !explicit {
		dst = src
	}
	return CheckBranchWrite(dst)
}
