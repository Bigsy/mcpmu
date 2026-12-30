package config

import (
	"os"
	"path/filepath"
	"testing"
)

func mustStateDir(t *testing.T, configPath string) string {
	t.Helper()
	dir, err := StateDir(configPath)
	if err != nil {
		t.Fatalf("StateDir(%q): %v", configPath, err)
	}
	return dir
}

func TestStateDir_Root(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	configPath := filepath.Join(t.TempDir(), "config.json")
	canonical, err := CanonicalPath(configPath)
	if err != nil {
		t.Fatal(err)
	}
	xdg := t.TempDir()
	fallback := filepath.Join(home, ".local", "state")
	for value, root := range map[string]string{xdg: xdg, "": fallback, "relative/state": fallback} {
		t.Setenv("XDG_STATE_HOME", value)
		want := filepath.Join(root, "mcpmu", StateKey(canonical))
		if got := mustStateDir(t, configPath); got != want {
			t.Errorf("XDG_STATE_HOME=%q: got %q, want %q", value, got, want)
		}
	}
}

func TestStateDir_OnePerConfig(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	synced := t.TempDir()
	realConfig := filepath.Join(synced, "config.json")
	link := filepath.Join(home, ".config", "mcpmu", "config.json")
	if err := os.MkdirAll(filepath.Dir(link), 0700); err != nil {
		t.Fatal(err)
	}

	// A config that does not exist yet must keep its directory once created.
	want := mustStateDir(t, realConfig)
	if err := os.WriteFile(realConfig, []byte("{}"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(realConfig, link); err != nil {
		t.Skipf("symlinks not supported here: %v", err)
	}
	for _, spelling := range []string{realConfig, link, "~/.config/mcpmu/config.json", ""} {
		if got := mustStateDir(t, spelling); got != want {
			t.Errorf("StateDir(%q) = %q, want %q", spelling, got, want)
		}
	}
	if other := mustStateDir(t, filepath.Join(synced, "other.json")); other == want {
		t.Error("two configs in one directory share a state directory")
	}
}

func TestStateFile_AdoptsLegacyFileOnce(t *testing.T) {
	dir := t.TempDir()
	configPath := filepath.Join(dir, "config.json")
	legacy := filepath.Join(dir, "metrics.json")
	if err := os.WriteFile(legacy, []byte("history"), 0600); err != nil {
		t.Fatal(err)
	}
	read := func(path string) string {
		t.Helper()
		data, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		return string(data)
	}

	path, err := StateFile(configPath, "metrics.json")
	if err != nil {
		t.Fatal(err)
	}
	if got := read(path); got != "history" {
		t.Fatalf("adopted %q, want the legacy contents", got)
	}
	if got := read(legacy); got != "history" {
		t.Fatalf("legacy file changed to %q", got)
	}

	// An older mcpmu on another machine may keep writing the legacy file. That
	// must never replace this machine's own data.
	if err := os.WriteFile(path, []byte("local"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(legacy, []byte("from elsewhere"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := StateFile(configPath, "metrics.json"); err != nil {
		t.Fatal(err)
	}
	if got := read(path); got != "local" {
		t.Fatalf("state file overwritten with %q", got)
	}
}

func TestStateFile_NothingToAdopt(t *testing.T) {
	path, err := StateFile(filepath.Join(t.TempDir(), "config.json"), "toolcache.json")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Dir(path)); !os.IsNotExist(err) {
		t.Fatalf("resolving a path created its directory: %v", err)
	}
}
