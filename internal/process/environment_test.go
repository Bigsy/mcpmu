package process

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/Bigsy/mcpmu/internal/config"
)

func TestResolveExecutableOverride(t *testing.T) {
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	dir, name := filepath.Dir(exe), filepath.Base(exe)
	t.Setenv("PATH", dir)
	srv := config.ServerConfig{Command: name, Cwd: dir}
	if _, err := ResolveExecutable(srv); err != nil {
		t.Fatalf("inherited PATH: %v", err)
	}

	// Empty and relative entries must neither fall back to the parent
	// PATH nor implicitly launch a binary from the working directory.
	for _, path := range []string{"", ".", "bin", t.TempDir()} {
		srv.Env = map[string]string{"PATH": path}
		if _, err := ResolveExecutable(srv); !errors.Is(err, exec.ErrNotFound) {
			t.Errorf("PATH=%q: got %v, want executable not found", path, err)
		}
	}
	srv.Command = "." + string(os.PathSeparator) + name
	if _, err := ResolveExecutable(srv); err != nil {
		t.Fatalf("explicit path relative to cwd: %v", err)
	}
}

func TestServerEnv(t *testing.T) {
	const key = "MCPMU_TEST_ENV"
	t.Setenv(key, "inherited")
	srv := config.ServerConfig{}
	if ServerEnv(srv, key) != "inherited" {
		t.Fatal("missing inherited value")
	}
	for _, value := range []string{"override", ""} {
		srv.Env = map[string]string{key: value}
		if ServerEnv(srv, key) != value {
			t.Fatal("server override ignored")
		}
	}
}
