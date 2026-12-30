package daemon

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime"

	"github.com/Bigsy/mcpmu/internal/config"
)

const maxUnixSocketPath = 103

// Paths contains every per-config daemon rendezvous artifact.
type Paths struct {
	RuntimeDir string
	Socket     string
	SpawnLock  string
	RunLock    string
	PIDFile    string
	LogFile    string
}

// CanonicalConfigPath resolves all existing symlink components while keeping
// a not-yet-created config path usable.
func CanonicalConfigPath(path string) (string, error) {
	return config.CanonicalPath(path)
}

// RuntimePaths derives short rendezvous names from the canonical config path.
// The short hash is only a filename hint; handshakes and pidfiles retain the
// complete path as the authoritative identity.
func RuntimePaths(canonicalConfigPath string) (Paths, error) {
	paths, err := ExistingRuntimePaths(canonicalConfigPath)
	if err != nil {
		return Paths{}, err
	}
	if err := ensurePrivateRuntimeDir(paths.RuntimeDir); err != nil {
		return Paths{}, err
	}
	return paths, nil
}

// ExistingRuntimePaths derives rendezvous names without creating or changing files.
// Read-only diagnostics must use this instead of preparing a runtime directory.
func ExistingRuntimePaths(canonicalConfigPath string) (Paths, error) {
	if runtime.GOOS == "windows" {
		return Paths{}, fmt.Errorf("shared daemon transport is unsupported on windows")
	}
	dir := ""
	if xdg := os.Getenv("XDG_RUNTIME_DIR"); xdg != "" {
		dir = filepath.Join(xdg, "mcpmu")
	} else {
		home, err := os.UserHomeDir()
		if err != nil {
			return Paths{}, fmt.Errorf("get home directory: %w", err)
		}
		dir = filepath.Join(home, ".local", "state", "mcpmu")
	}
	name := config.StateKey(canonicalConfigPath)
	paths := Paths{
		RuntimeDir: dir,
		Socket:     filepath.Join(dir, name+".sock"),
		SpawnLock:  filepath.Join(dir, name+".spawn.lock"),
		RunLock:    filepath.Join(dir, name+".run.lock"),
		PIDFile:    filepath.Join(dir, name+".pid"),
		LogFile:    filepath.Join(dir, name+".log"),
	}
	if len(paths.Socket) > maxUnixSocketPath {
		return Paths{}, fmt.Errorf("daemon socket path is too long (%d > %d): %s", len(paths.Socket), maxUnixSocketPath, paths.Socket)
	}
	return paths, nil
}
