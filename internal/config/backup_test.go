package config

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

func TestBackupRetentionAndRestore(t *testing.T) {
	path := filepath.Join(t.TempDir(), "custom.json")
	history, err := ListBackups(path)
	if err != nil || len(history) != 0 {
		t.Fatalf("fresh history: %v, %v", history, err)
	}
	for i := range 8 {
		_, err = Mutate(path, func(cfg *Config) error {
			cfg.Servers["demo"] = ServerConfig{Command: fmt.Sprintf("version%d", i)}
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	history, err = ListBackups(path)
	if err != nil || len(history) != 5 {
		t.Fatalf("history: %v, %v", history, err)
	}
	for i, b := range history {
		file := filepath.Join(path+".backups", b.ID+".json")
		past, err := LoadFrom(file)
		if err != nil || past.Servers["demo"].Command != fmt.Sprintf("version%d", 6-i) {
			t.Fatalf("wrong backup %d: %v %v", i, past, err)
		}
		if info, err := os.Stat(file); err != nil || runtime.GOOS != "windows" && info.Mode().Perm() != 0600 {
			t.Fatalf("backup mode: %v, %v", info, err)
		}
	}
	tc, err := NewToolCache(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := tc.Update("demo", sampleTools()); err != nil {
		t.Fatal(err)
	}
	// Restoring the oldest must read its bytes before rotation evicts it.
	if err := RestoreBackup(path, history[4].ID); err != nil {
		t.Fatal(err)
	}
	restored, err := LoadFrom(path)
	if err != nil || restored.Servers["demo"].Command != "version2" {
		t.Fatalf("restore failed: %v %v", restored, err)
	}
	fresh, err := NewToolCache(path)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := fresh.Get("demo"); ok {
		t.Error("stale discovery after restore")
	}
	history, err = ListBackups(path)
	if err != nil || len(history) != 5 {
		t.Fatalf("history after restore: %v %v", history, err)
	}
	if err := os.WriteFile(path, []byte("{"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := RestoreBackup(path, history[0].ID); err != nil {
		t.Fatal(err)
	}
	restored, err = LoadFrom(path)
	if err != nil || restored.Servers["demo"].Command != "version7" {
		t.Fatalf("invalid config recovery: %v %v", restored, err)
	}
	after, _ := ListBackups(path)
	if len(after) != 5 || after[0] != history[0] {
		t.Fatal("invalid current config rotated into history")
	}
}

func TestBackupFailureLeavesConfigAlone(t *testing.T) {
	path := writeTestConfig(t, NewConfig())
	original, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path+".backups", nil, 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := Mutate(path, func(c *Config) error { return c.AddServer("demo", ServerConfig{Command: "echo"}) }); err == nil {
		t.Fatal("expected backup failure")
	}
	if after, err := os.ReadFile(path); err != nil || !bytes.Equal(after, original) {
		t.Fatal("save overwrote config despite backup failure")
	}
}

func TestBackupPathAndValidation(t *testing.T) {
	path := writeTestConfig(t, NewConfig())
	link := path
	if runtime.GOOS != "windows" {
		link = filepath.Join(t.TempDir(), "alias")
		if err := os.Symlink(path, link); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := Mutate(link, func(c *Config) error { return c.AddServer("demo", ServerConfig{Command: "echo"}) }); err != nil {
		t.Fatal(err)
	}
	history, err := ListBackups(path)
	if err != nil || len(history) != 1 {
		t.Fatalf("history: %v %v", history, err)
	}
	original, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(path+".backups", history[0].ID+".json")
	if err := os.WriteFile(file, []byte(`{"servers":{"bad":{"url":"https://example.test","command":"oops"}}}`), 0600); err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{history[0].ID, "../custom", ""} {
		if err := RestoreBackup(link, id); err == nil {
			t.Errorf("restored invalid id or data %q", id)
		}
	}
	if after, err := os.ReadFile(path); err != nil || !bytes.Equal(after, original) {
		t.Error("restore changed active config")
	}
}

func TestRepeatedEditPreservesHistory(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.json")
	// Keep the original formatting and unknown fields when there is no change.
	data := []byte(`{"servers":{"demo":{"command":"echo","deniedTools":["delete"]}},"custom":true}`)
	if err := os.WriteFile(path, data, 0600); err != nil {
		t.Fatal(err)
	}
	deny := func(cfg *Config) error { return cfg.DenyTool("demo", "delete") }
	if _, err := Mutate(path, deny); err != nil {
		t.Fatal(err)
	}
	if got, err := os.ReadFile(path); err != nil || !bytes.Equal(data, got) {
		t.Fatalf("no-op edit rewrote config: %s, %v", got, err)
	}
	if _, err := Mutate(path, func(c *Config) error { return c.DenyTool("demo", "write") }); err != nil {
		t.Fatal(err)
	}
	for range backupLimit + 1 {
		if _, err := Mutate(path, deny); err != nil {
			t.Fatal(err)
		}
	}
	history, err := ListBackups(path)
	if err != nil || len(history) != 1 {
		t.Fatalf("wanted one real edit in history, got %v, %v", history, err)
	}
	if err := RestoreBackup(path, history[0].ID); err != nil {
		t.Fatal(err)
	}
	if got, err := os.ReadFile(path); err != nil || !bytes.Equal(data, got) {
		t.Fatalf("lost original snapshot: %s, %v", got, err)
	}
}
