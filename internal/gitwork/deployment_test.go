package gitwork

import (
	"context"
	"os"
	"path/filepath"
	"testing"
)

func TestDeploymentChangesAndPush(t *testing.T) {
	remote, dir := workBranchFixture(t)
	ctx := context.Background()
	if _, err := DeploymentChanges(ctx, dir); err == nil {
		t.Fatal("missing baseline accepted")
	}
	if err := RecordBaseline(dir, "main"); err != nil {
		t.Fatal(err)
	}
	if dirty, err := DeploymentChanges(ctx, dir); err != nil || dirty {
		t.Fatal(dirty, err)
	}
	if err := os.WriteFile(filepath.Join(dir, "feature.txt"), []byte("new"), 0600); err != nil {
		t.Fatal(err)
	}
	if dirty, err := DeploymentChanges(ctx, dir); err != nil || !dirty {
		t.Fatal(dirty, err)
	}
	if _, err := PushForDeployment(ctx, dir, remote, "wrong", "deploy", false); err == nil {
		t.Fatal("wrong branch accepted")
	}
	if _, err := PushForDeployment(ctx, dir, remote+"other", "feature/existing", "deploy", false); err == nil {
		t.Fatal("wrong remote accepted")
	}
	head, err := PushForDeployment(ctx, dir, remote, "feature/existing", "deploy", true)
	if err != nil || head != workBranchGit(t, remote, "rev-parse", "feature/existing") {
		t.Fatal(head, err)
	}
	if dirty, err := DeploymentChanges(ctx, dir); err != nil || !dirty {
		t.Fatal("lost committed change", err)
	}
}
