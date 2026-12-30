package config

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/Bigsy/mcpmu/internal/flock"
)

// CanonicalPath resolves all existing symlink components while keeping
// a not-yet-created config path usable.
func CanonicalPath(path string) (string, error) {
	if path == "" {
		return "", fmt.Errorf("config path is required")
	}
	if path == "~" || strings.HasPrefix(path, "~/") {
		home, err := os.UserHomeDir()
		if err != nil {
			return "", fmt.Errorf("get home directory: %w", err)
		}
		if path == "~" {
			path = home
		} else {
			path = filepath.Join(home, path[2:])
		}
	}
	abs, err := filepath.Abs(path)
	if err != nil {
		return "", fmt.Errorf("make config path absolute: %w", err)
	}
	abs = filepath.Clean(abs)
	if resolved, err := filepath.EvalSymlinks(abs); err == nil {
		return resolved, nil
	} else if !os.IsNotExist(err) {
		return "", fmt.Errorf("resolve config path: %w", err)
	}

	ancestor := abs
	var suffix []string
	for {
		if _, err := os.Stat(ancestor); err == nil {
			break
		} else if !os.IsNotExist(err) {
			return "", fmt.Errorf("inspect config path ancestor %q: %w", ancestor, err)
		}
		parent := filepath.Dir(ancestor)
		if parent == ancestor {
			return "", fmt.Errorf("no existing ancestor for config path %q", abs)
		}
		suffix = append(suffix, filepath.Base(ancestor))
		ancestor = parent
	}
	resolved, err := filepath.EvalSymlinks(ancestor)
	if err != nil {
		return "", fmt.Errorf("resolve config path ancestor %q: %w", ancestor, err)
	}
	for _, s := range slices.Backward(suffix) {
		resolved = filepath.Join(resolved, s)
	}
	return filepath.Clean(resolved), nil
}

// StateKey is the short per-config name for runtime files, derived from the
// canonical config path. The daemon's socket and pidfile use the same key, so
// everything belonging to one config is recognisable by name.
func StateKey(canonicalConfigPath string) string {
	sum := sha256.Sum256([]byte(canonicalConfigPath))
	return hex.EncodeToString(sum[:4])
}

// StateDir returns the machine-local directory for one config's runtime files:
// metrics.json, toolcache.json and the PID registries. It does not create it.
//
// These files must not live beside the config. Configs are often kept in a
// dotfiles repo or a synced folder, where a 30-second metrics flush becomes
// constant sync traffic, and where a second machine sees PID registries whose
// owners do not exist there and deletes them as stale.
//
// Every spelling of a config path (symlink, ~, relative) maps to the same
// directory, so the daemon, managers and embedded serves agree on it.
func StateDir(configPath string) (string, error) {
	canonical, err := canonicalOrDefault(configPath)
	if err != nil {
		return "", err
	}
	return stateDirFor(canonical)
}

// StateFile returns the path of a runtime file in StateDir. Older versions kept
// these files beside the config; the first call copies such a file across so
// history survives the upgrade.
func StateFile(configPath, name string) (string, error) {
	canonical, err := canonicalOrDefault(configPath)
	if err != nil {
		return "", err
	}
	dir, err := stateDirFor(canonical)
	if err != nil {
		return "", err
	}
	path := filepath.Join(dir, name)
	legacy := filepath.Join(filepath.Dir(canonical), name)
	if err := adoptLegacyFile(legacy, path); err != nil {
		log.Printf("Warning: failed to copy %s to %s: %v", legacy, path, err)
	}
	return path, nil
}

func canonicalOrDefault(configPath string) (string, error) {
	if configPath == "" {
		var err error
		configPath, err = ConfigPath()
		if err != nil {
			return "", err
		}
	}
	return CanonicalPath(configPath)
}

func stateDirFor(canonicalConfigPath string) (string, error) {
	// The XDG spec says to ignore a relative value.
	root := os.Getenv("XDG_STATE_HOME")
	if !filepath.IsAbs(root) {
		home, err := os.UserHomeDir()
		if err != nil {
			return "", fmt.Errorf("get home dir: %w", err)
		}
		root = filepath.Join(home, ".local", "state")
	}
	return filepath.Join(root, "mcpmu", StateKey(canonicalConfigPath)), nil
}

// adoptLegacyFile copies legacy to path unless path already exists. The
// original stays put: in a synced folder, removing it would also remove it from
// machines that have not upgraded yet.
func adoptLegacyFile(legacy, path string) error {
	if _, err := os.Lstat(path); err == nil {
		return nil
	}
	data, err := os.ReadFile(legacy)
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		return err
	}
	// Writers of these files hold the same lock, so a copy can never replace
	// data another process has already written.
	return flock.WithLock(path, func() error {
		if _, err := os.Lstat(path); err == nil {
			return nil
		}
		return flock.WriteAtomic(path, data)
	})
}
