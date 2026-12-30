// Package testutil provides common test utilities.
package testutil

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"
)

// RunWithIsolatedState runs a package's tests with XDG_STATE_HOME pointing at a
// temp directory. Any test that opens a tool cache, metrics recorder or
// Supervisor for a config path writes to that config's state directory, so
// packages doing so call this from TestMain to stay out of the real one.
func RunWithIsolatedState(m *testing.M) int {
	dir, err := os.MkdirTemp("", "mcpmu-test-state-*")
	if err != nil {
		fmt.Fprintf(os.Stderr, "create test state dir: %v\n", err)
		return 1
	}
	defer func() { _ = os.RemoveAll(dir) }()
	if err := os.Setenv("XDG_STATE_HOME", dir); err != nil {
		fmt.Fprintf(os.Stderr, "set XDG_STATE_HOME: %v\n", err)
		return 1
	}
	return m.Run()
}

// SetupTestHome creates an isolated $HOME directory for tests.
// This is critical because:
// - PIDTracker reads/writes per-owner registries under ~/.local/state/mcpmu/
// - Config reads/writes ~/.config/mcpmu/config.json
// - Orphan cleanup runs on NewSupervisor() and could kill real processes
//
// The temp directory is automatically cleaned up when the test ends.
func SetupTestHome(t *testing.T) string {
	t.Helper()

	tmpHome := t.TempDir()
	t.Setenv("HOME", tmpHome)
	// Also set XDG_CONFIG_HOME to be safe
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(tmpHome, ".config"))
	// Outranks any package-wide RunWithIsolatedState directory, so each test
	// gets its own PID registries.
	t.Setenv("XDG_STATE_HOME", filepath.Join(tmpHome, ".local", "state"))
	// TMPDIR for macOS
	t.Setenv("TMPDIR", tmpHome)

	// Create the config directory
	configDir := filepath.Join(tmpHome, ".config", "mcpmu")
	if err := os.MkdirAll(configDir, 0755); err != nil {
		t.Fatalf("create test config dir: %v", err)
	}

	return tmpHome
}

// WriteTestConfig writes a test configuration file to the isolated $HOME.
func WriteTestConfig(t *testing.T, configJSON string) string {
	t.Helper()

	home := os.Getenv("HOME")
	if home == "" {
		t.Fatal("HOME not set - call SetupTestHome first")
	}

	configPath := filepath.Join(home, ".config", "mcpmu", "config.json")
	if err := os.WriteFile(configPath, []byte(configJSON), 0644); err != nil {
		t.Fatalf("write test config: %v", err)
	}

	return configPath
}
