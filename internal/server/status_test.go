package server

import (
	"encoding/json"
	"errors"
	"io"
	"strings"
	"testing"

	"github.com/Bigsy/mcpmu/internal/config"
	"github.com/Bigsy/mcpmu/internal/process"
)

func TestStatusIsolatesPrivateDiscoveryAndClearsRecoveredFailures(t *testing.T) {
	cfg := config.NewConfig()
	cfg.MCPOAuthCredentialStore = "file"
	cfg.Servers["private"] = config.ServerConfig{Command: "unused", Shared: new(false)}
	opts := Options{Config: cfg, PIDTrackerDir: t.TempDir(), Stdin: strings.NewReader(""), Stdout: io.Discard}
	core, err := NewCore(opts)
	if err != nil {
		t.Fatal(err)
	}
	defer core.Close()
	newSession := func() *Session {
		s, err := NewSession(core, opts)
		if err != nil {
			t.Fatal(err)
		}
		return s
	}
	first, other := newSession(), newSession()
	defer first.Close()
	defer other.Close()
	id := first.instanceID("private")
	core.OnDiscoveryResult(process.DiscoveryResult{Instance: id, Generation: 1, Initialized: true})
	core.OnDiscoveryResult(process.DiscoveryResult{Instance: id, Generation: 2, Err: errors.New("sensitive detail")})
	status := core.RuntimeStatus()
	if len(status.Discovery) != 1 || status.Discovery[0].Session != first.id || !status.Discovery[0].LastGood {
		t.Fatalf("status=%+v", status)
	}
	data, _ := json.Marshal(status)
	meta := string(first.discoveryMeta([]string{"private"}))
	if strings.Contains(string(data), "sensitive") || strings.Contains(meta, "sensitive") || strings.Contains(meta, first.id) || !strings.Contains(meta, "lastGood") {
		t.Fatalf("unsafe or missing metadata: %s, %s", data, meta)
	}
	if got := other.discoveryMeta(other.pendingServers([]string{"private"})); strings.Contains(string(got), "failed") {
		t.Fatalf("another session saw the failure: %s", got)
	}
	core.OnDiscoveryResult(process.DiscoveryResult{Instance: id, Generation: 3, Initialized: true})
	if len(core.RuntimeStatus().Discovery) != 0 || first.discoveryMeta([]string{"private"}) != nil {
		t.Fatal("recovered failure still visible")
	}
}
