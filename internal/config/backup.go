package config

import (
	"bytes"
	"errors"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"time"

	"github.com/Bigsy/mcpmu/internal/flock"
)

const backupLimit = 5
const backupLayout = "20060102T150405.000000000Z"

type Backup struct {
	ID        string    `json:"id"`
	CreatedAt time.Time `json:"createdAt"`
}

func resolvedConfig(path string) (string, error) {
	if path == "" {
		var err error
		path, err = ConfigPath()
		if err != nil {
			return "", err
		}
	}
	return ResolvePath(path)
}

// Backups contain the entire config, including any inline secrets. Never follow
// a symlink in place of the private history directory or one of its entries.
func backupDirectory(path string, create bool) (string, error) {
	dir := path + ".backups"
	if create {
		if err := os.Mkdir(dir, 0700); err != nil && !os.IsExist(err) {
			return "", err
		}
	}
	info, err := os.Lstat(dir)
	if err != nil {
		return "", err
	}
	if !info.IsDir() || (runtime.GOOS != "windows" && info.Mode().Perm()&0077 != 0) {
		return "", fmt.Errorf("expected a private backup directory (0700) at %s", dir)
	}
	return dir, nil
}

func ListBackups(path string) ([]Backup, error) {
	resolved, err := resolvedConfig(path)
	if err != nil {
		return nil, err
	}
	dir, err := backupDirectory(resolved, false)
	if os.IsNotExist(err) {
		return []Backup{}, nil
	}
	if err != nil {
		return nil, err
	}
	return readBackups(dir)
}

// ReadDir sorts filenames. The timestamp ID also fixes the ordering.
func readBackups(dir string) ([]Backup, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}
	backups := []Backup{}
	for _, entry := range entries {
		id, ok := strings.CutSuffix(entry.Name(), ".json")
		if !ok || !entry.Type().IsRegular() {
			continue
		}
		stamp, err := time.Parse(backupLayout, id)
		if err == nil && stamp.Format(backupLayout) == id {
			backups = append(backups, Backup{id, stamp})
		}
	}
	slices.Reverse(backups)
	return backups, nil
}

// saveWithBackup runs under the same lock as reload, validation and replacement.
// Install the previous bytes first. Rotate only after a successful commit.
func saveWithBackup(path string, previous []byte, save func() error) error {
	if previous == nil || !bytes.HasPrefix(bytes.TrimSpace(previous), []byte("{")) {
		return save()
	}
	dir, err := backupDirectory(path, true)
	if err != nil {
		return fmt.Errorf("prepare backup: %w", err)
	}
	history, err := readBackups(dir)
	if err != nil {
		return fmt.Errorf("list backups: %w", err)
	}
	now := time.Now().UTC()
	if len(history) > 0 && !now.After(history[0].CreatedAt) {
		now = history[0].CreatedAt.Add(time.Nanosecond)
	}
	file := filepath.Join(dir, now.Format(backupLayout)+".json")
	if _, err := os.Lstat(file); !os.IsNotExist(err) {
		return errors.New("backup filename unavailable")
	}
	if err := flock.WriteAtomic(file, previous); err != nil {
		return fmt.Errorf("create backup: %w", err)
	}
	if err := save(); err != nil {
		_ = os.Remove(file)
		return err
	}
	for i := backupLimit - 1; i < len(history); i++ {
		if err := os.Remove(filepath.Join(dir, history[i].ID+".json")); err != nil {
			log.Printf("Could not prune config backup: %v", err)
		}
	}
	return nil
}

// RestoreBackup accepts only an ID from this config's own history. Validate
// before backing up the current config or making any change to disk.
func RestoreBackup(path, id string) error {
	resolved, err := resolvedConfig(path)
	if err != nil {
		return err
	}
	return flock.WithLock(resolved, func() error {
		dir, err := backupDirectory(resolved, false)
		if err != nil {
			return err
		}
		history, err := readBackups(dir)
		if err != nil {
			return err
		}
		if !slices.ContainsFunc(history, func(b Backup) bool { return b.ID == id }) {
			return fmt.Errorf("backup %q not found", id)
		}
		raw, err := os.ReadFile(filepath.Join(dir, id+".json"))
		if err != nil {
			return err
		}
		target, err := decodeConfig(raw)
		if err != nil || !bytes.HasPrefix(bytes.TrimSpace(raw), []byte("{")) {
			return errors.New("backup is not a valid config")
		}
		previous, err := os.ReadFile(resolved)
		if err != nil && !os.IsNotExist(err) {
			return err
		}
		if bytes.Equal(previous, raw) {
			return nil
		}
		current, err := decodeConfig(previous)
		if err != nil {
			// Recovery also works when the active file is invalid or missing.
			previous = nil
			current = NewConfig()
			for name := range target.Servers {
				current.noteToolCacheDelete(name)
			}
		}
		if err := current.Replace(target); err != nil {
			return err
		}
		if err := saveWithBackup(resolved, previous, func() error { return flock.WriteAtomic(resolved, raw) }); err != nil {
			return err
		}
		applyCacheOps(resolved, nil, current.toolCacheOps)
		return nil
	})
}
