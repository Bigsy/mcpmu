package main

import (
	"encoding/json"
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/Bigsy/mcpmu/internal/config"
	"github.com/Bigsy/mcpmu/internal/metrics"
	"github.com/Bigsy/mcpmu/internal/server"
)

func TestNamespacePreview(t *testing.T) {
	path := setupTestConfig(t)
	cfg := config.NewConfig()
	cfg.Namespaces["work"] = config.NamespaceConfig{ServerIDs: []string{"a", "disabled", "cold"}, Compression: "medium", DenyByDefault: true}
	cfg.Servers["a"] = config.ServerConfig{Command: "must-never-run", DeniedTools: []string{"delete"}}
	cfg.Servers["disabled"] = config.ServerConfig{Command: "must-never-run", Enabled: new(false)}
	cfg.Servers["cold"] = config.ServerConfig{Command: "must-never-run"}
	for _, name := range []string{"read", "delete"} {
		if err := cfg.SetToolPermission("work", "a", name, true); err != nil {
			t.Fatal(err)
		}
	}
	if err := config.SaveTo(cfg, path); err != nil {
		t.Fatal(err)
	}
	cache, err := config.NewToolCache(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := cache.Update("a", []config.CachedToolInput{
		{Name: "write", Description: "hidden schema"},
		{Name: "read", Description: "Read a document. Second sentence.", InputSchema: json.RawMessage(`{"type":"object","properties":{"id":{"type":"string"}}}`)},
		{Name: "delete", Description: "hidden schema"},
	}); err != nil {
		t.Fatal(err)
	}
	before, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	for _, off := range []bool{false, true} {
		args := []string{"ns", "preview", "work", "--json"}
		if off {
			args = append(args, "--compress", "off")
		}
		out, stderr, err := runCLI(testBinary, path, args...)
		if err != nil {
			t.Fatalf("%s: %v", stderr, err)
		}
		var p server.NamespacePreview
		if err := json.Unmarshal([]byte(out), &p); err != nil {
			t.Fatal(err)
		}
		if !p.Partial || !slices.Equal(p.Available, []string{"a.read"}) || len(p.Denied) != 2 || strings.Contains(out, "hidden schema") ||
			len(p.Servers) != 3 || p.Servers[0].DiscoveredAt == nil || p.Servers[1].State != "disabled" || p.Servers[2].State != "uncached" || p.FullTokens <= 0 || p.ExposedTokens <= 0 {
			t.Fatalf("unexpected preview %s", out)
		}
		if off {
			if len(p.Tools) != 1 || p.Tools[0].Name != "a.read" || p.FullTokens != p.ExposedTokens || p.Compression != "off" {
				t.Fatal(out)
			}
		} else if len(p.Tools) != 3 || p.Tools[2].Name != "invoke_tool" || !strings.Contains(p.Tools[2].Description, "a.read(id?)") || strings.Contains(out, "Second sentence") {
			t.Fatal(out)
		}
	}
	for _, args := range [][]string{{"preview", "work", "--compress", "bad"}, {"preview", "absent"}} {
		if _, _, err := runCLI(testBinary, path, append([]string{"namespace"}, args...)...); err == nil {
			t.Fatalf("accepted %v", args)
		}
	}
	after, err := os.ReadFile(path)
	if err != nil || string(after) != string(before) {
		t.Fatal("preview modified config")
	}
	metricsPath, err := metrics.MetricsPath(path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(metricsPath); !os.IsNotExist(err) {
		t.Fatal("preview created metrics")
	}
}
