package gitwork

import (
	"context"
	"errors"
	"testing"
)

func TestCommitPolicy(t *testing.T) {
	for _, tc := range []struct{ title, branch, msg, want string }{
		{"【KHJZ-123456】需求", "feature/KHJZ-222222", "KHJZ-333333:修复", "KHJZ-123456:修复"},
		{"", "feature/khjz-123456-test", "更新\n\n正文", "KHJZ-123456:更新\n\n正文"},
		{"", "", "KHJZ-123456： 修复", "KHJZ-123456:修复"},
	} {
		got, err := CommitMessage(tc.title, tc.branch, tc.msg)
		if err != nil || got != tc.want {
			t.Fatal(got, err)
		}
	}
	for _, s := range []string{"修复", "KHJZ-1234567:修复", "KHJZ-12:更新"} {
		got, err := CommitMessage("", "", s)
		if err != nil || !validSubject.MatchString(got) {
			t.Fatal(got, err)
		}
	}
	if _, err := CommitMessage("", "", "KHJZ-123456:  "); !errors.Is(err, ErrCommitSubject) {
		t.Fatal(err)
	}
}
func TestCommitPolicyRefusesInvalidEarlierCommit(t *testing.T) {
	remote, dir := workBranchFixture(t)
	before := workBranchGit(t, remote, "rev-parse", "feature/existing")
	for _, msg := range []string{"missing prefix", "KHJZ-123456:合规"} {
		workBranchGit(t, dir, "commit", "--allow-empty", "-m", msg)
	}
	if _, err := PushWorkBranch(context.Background(), dir, "feature/existing", "ok"); !errors.Is(err, ErrCommitSubject) {
		t.Fatal(err)
	}
	if workBranchGit(t, remote, "rev-parse", "feature/existing") != before {
		t.Fatal("remote advanced")
	}
}
