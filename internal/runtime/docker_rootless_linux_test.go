package runtime

import (
	"context"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"testing"
)

func TestDockerWorkspaceUser(t *testing.T) {
	dir := t.TempDir()
	socket := filepath.Join(dir, "docker.sock")
	l, err := net.Listen("unix", socket)
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	if err := os.WriteFile(filepath.Join(dir, "docker"), []byte("#!/bin/sh\necho name=seccomp\necho \"$SECURITY_OPTION\"\n"), 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir)
	fallback := fmt.Sprintf("%d:%d", os.Geteuid(), os.Getegid())
	for _, tc := range []struct{ host, context, option, want string }{
		{"unix://" + socket, "", "name=rootless", "0:0"},
		{"unix://" + socket, "", "name=seccomp", fallback},
		{"unix://" + socket, "other", "name=rootless", fallback},
		{"tcp://example.invalid", "", "name=rootless", fallback},
		{"unix://" + socket + "missing", "", "name=rootless", fallback},
	} {
		t.Setenv("DOCKER_HOST", tc.host)
		t.Setenv("DOCKER_CONTEXT", tc.context)
		t.Setenv("SECURITY_OPTION", tc.option)
		if got := dockerWorkspaceUser(context.Background()); got != tc.want {
			t.Errorf("%+v: got %q", tc, got)
		}
	}
}
