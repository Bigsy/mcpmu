package main

import (
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Bigsy/mcpmu/internal/config"
	"github.com/Bigsy/mcpmu/internal/testutil"
)

// testBinary is the path to the pre-built binary, set by TestMain.
var testBinary string

// TestMain builds the binary once before all tests run.
func TestMain(m *testing.M) {
	// Find module root
	moduleRoot, err := findModuleRoot()
	if err != nil {
		fmt.Fprintf(os.Stderr, "failed to find module root: %v\n", err)
		os.Exit(1)
	}

	// Create temp dir for binary
	tmpDir, err := os.MkdirTemp("", "mcpmu-test-*")
	if err != nil {
		fmt.Fprintf(os.Stderr, "failed to create temp dir: %v\n", err)
		os.Exit(1)
	}

	// Build binary once
	testBinary = filepath.Join(tmpDir, "mcpmu")
	cmd := exec.Command("go", "build", "-o", testBinary, ".")
	cmd.Dir = filepath.Join(moduleRoot, "cmd", "mcpmu")
	if out, err := cmd.CombinedOutput(); err != nil {
		fmt.Fprintf(os.Stderr, "failed to build binary: %v\n%s\n", err, out)
		os.Exit(1)
	}

	// Run tests
	code := testutil.RunWithIsolatedState(m)

	// Cleanup
	_ = os.RemoveAll(tmpDir)

	os.Exit(code)
}

// findModuleRoot returns the root of the Go module.
func findModuleRoot() (string, error) {
	dir, err := os.Getwd()
	if err != nil {
		return "", err
	}

	for {
		if _, err := os.Stat(filepath.Join(dir, "go.mod")); err == nil {
			return dir, nil
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return "", fmt.Errorf("could not find module root")
		}
		dir = parent
	}
}

// setupTestConfig creates an empty config file and returns its path.
func setupTestConfig(t *testing.T) string {
	t.Helper()

	configPath := filepath.Join(t.TempDir(), "config.json")
	config := `{"schemaVersion": 1, "servers": {}, "namespaces": {}}`
	if err := os.WriteFile(configPath, []byte(config), 0644); err != nil {
		t.Fatalf("failed to write test config: %v", err)
	}
	return configPath
}

// runCLI runs the mcpmu binary with the given args.
// Returns stdout, stderr, and any error.
func runCLI(binary, configPath string, args ...string) (string, string, error) {
	fullArgs := append([]string{"--config", configPath}, args...)
	cmd := exec.Command(binary, fullArgs...)

	var stdout, stderr strings.Builder
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr

	err := cmd.Run()
	return stdout.String(), stderr.String(), err
}

// getServerName verifies the server exists and returns its name (which is also the ID now)
func getServerName(t *testing.T, configPath, name string) string {
	t.Helper()
	cfg, err := config.LoadFrom(configPath)
	if err != nil {
		t.Fatalf("failed to load config: %v", err)
	}
	if _, ok := cfg.GetServer(name); !ok {
		t.Fatalf("server %q not found in config", name)
	}
	return name
}

func TestParseEnvFlags(t *testing.T) {
	tests := []struct {
		name    string
		input   []string
		want    map[string]string
		wantErr bool
	}{
		{
			name:  "nil input",
			input: nil,
			want:  nil,
		},
		{
			name:  "empty input",
			input: []string{},
			want:  nil,
		},
		{
			name:  "single valid",
			input: []string{"FOO=bar"},
			want:  map[string]string{"FOO": "bar"},
		},
		{
			name:  "multiple valid",
			input: []string{"FOO=bar", "BAZ=qux"},
			want:  map[string]string{"FOO": "bar", "BAZ": "qux"},
		},
		{
			name:  "empty value",
			input: []string{"FOO="},
			want:  map[string]string{"FOO": ""},
		},
		{
			name:  "value with equals",
			input: []string{"FOO=bar=baz"},
			want:  map[string]string{"FOO": "bar=baz"},
		},
		{
			name:    "missing equals",
			input:   []string{"INVALID"},
			wantErr: true,
		},
		{
			name:    "empty key",
			input:   []string{"=value"},
			wantErr: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := parseEnvFlags(tt.input)
			if (err != nil) != tt.wantErr {
				t.Errorf("parseEnvFlags() error = %v, wantErr %v", err, tt.wantErr)
				return
			}
			if !tt.wantErr {
				if len(got) != len(tt.want) {
					t.Errorf("parseEnvFlags() got %v, want %v", got, tt.want)
					return
				}
				for k, v := range tt.want {
					if got[k] != v {
						t.Errorf("parseEnvFlags()[%q] = %q, want %q", k, got[k], v)
					}
				}
			}
		})
	}
}

func TestCLI_Add(t *testing.T) {
	t.Parallel()
	configPath := setupTestConfig(t)

	// Add a server
	stdout, stderr, err := runCLI(testBinary, configPath, "add", "my-server", "--", "echo", "hello")
	if err != nil {
		t.Fatalf("add failed: %v\nstdout: %s\nstderr: %s", err, stdout, stderr)
	}

	if !strings.Contains(stdout, `Added server "my-server"`) {
		t.Errorf("expected success message, got: %s", stdout)
	}

	// Verify config file
	data, err := os.ReadFile(configPath)
	if err != nil {
		t.Fatalf("failed to read config: %v", err)
	}

	var config map[string]any
	if err := json.Unmarshal(data, &config); err != nil {
		t.Fatalf("failed to parse config: %v", err)
	}

	servers := config["servers"].(map[string]any)
	if len(servers) != 1 {
		t.Errorf("expected 1 server, got %d", len(servers))
	}

	// Server name is now the map key
	srv, exists := servers["my-server"].(map[string]any)
	if !exists {
		t.Fatal("expected server 'my-server' to exist")
	}

	if srv["command"] != "echo" {
		t.Errorf("expected command 'echo', got %v", srv["command"])
	}
}

func TestCLI_Add_WithEnv(t *testing.T) {
	t.Parallel()
	configPath := setupTestConfig(t)

	stdout, stderr, err := runCLI(testBinary, configPath,
		"add", "my-server",
		"--env", "FOO=bar",
		"--env", "BAZ=qux",
		"--", "echo", "hello")
	if err != nil {
		t.Fatalf("add failed: %v\nstdout: %s\nstderr: %s", err, stdout, stderr)
	}

	// Verify env in config
	data, _ := os.ReadFile(configPath)
	var config map[string]any
	_ = json.Unmarshal(data, &config)

	servers := config["servers"].(map[string]any)
	var srv map[string]any
	for _, s := range servers {
		srv = s.(map[string]any)
		break
	}

	env := srv["env"].(map[string]any)
	if env["FOO"] != "bar" || env["BAZ"] != "qux" {
		t.Errorf("expected env FOO=bar BAZ=qux, got %v", env)
	}
}

func TestCLI_Add_DuplicateName(t *testing.T) {
	t.Parallel()
	configPath := setupTestConfig(t)

	// Add first server
	_, _, err := runCLI(testBinary, configPath, "add", "my-server", "--", "echo", "hello")
	if err != nil {
		t.Fatalf("first add failed: %v", err)
	}

	// Try to add duplicate
	stdout, stderr, err := runCLI(testBinary, configPath, "add", "my-server", "--", "cat")
	if err == nil {
		t.Fatal("expected error for duplicate name")
	}

	output := stdout + stderr
	if !strings.Contains(output, "already exists") {
		t.Errorf("expected 'already exists' error, got: %s", output)
	}
}

func TestCLI_Add_MissingSeparator(t *testing.T) {
	t.Parallel()
	configPath := setupTestConfig(t)

	stdout, stderr, err := runCLI(testBinary, configPath, "add", "my-server", "echo", "hello")
	if err == nil {
		t.Fatal("expected error for missing separator")
	}

	output := stdout + stderr
	if !strings.Contains(output, "missing --") {
		t.Errorf("expected 'missing --' error, got: %s", output)
	}
}

func TestCLI_Add_MissingCommand(t *testing.T) {
	t.Parallel()
	configPath := setupTestConfig(t)

	stdout, stderr, err := runCLI(testBinary, configPath, "add", "my-server", "--")
	if err == nil {
		t.Fatal("expected error for missing command")
	}

	output := stdout + stderr
	if !strings.Contains(output, "missing command") {
		t.Errorf("expected 'missing command' error, got: %s", output)
	}
}

func TestCLI_Add_InvalidEnv(t *testing.T) {
	t.Parallel()
	configPath := setupTestConfig(t)

	stdout, stderr, err := runCLI(testBinary, configPath, "add", "my-server", "--env", "INVALID", "--", "echo")
	if err == nil {
		t.Fatal("expected error for invalid env")
	}

	output := stdout + stderr
	if !strings.Contains(output, "KEY=VALUE") {
		t.Errorf("expected KEY=VALUE error, got: %s", output)
	}
}

func TestCLI_Add_HTTP_PositionalURL(t *testing.T) {
	t.Parallel()
	configPath := setupTestConfig(t)

	// Add HTTP server with URL as positional arg (no --url flag)
	stdout, stderr, err := runCLI(testBinary, configPath, "add", "my-api", "https://example.com/mcp")
	if err != nil {
		t.Fatalf("add failed: %v\nstdout: %s\nstderr: %s", err, stdout, stderr)
	}

	if !strings.Contains(stdout, `Added HTTP server "my-api"`) {
		t.Errorf("expected success message, got: %s", stdout)
	}

	// Verify config file
	data, err := os.ReadFile(configPath)
	if err != nil {
		t.Fatalf("failed to read config: %v", err)
	}

	var cfg map[string]any
	if err := json.Unmarshal(data, &cfg); err != nil {
		t.Fatalf("failed to parse config: %v", err)
	}

	servers := cfg["servers"].(map[string]any)
	if len(servers) != 1 {
		t.Errorf("expected 1 server, got %d", len(servers))
	}

	// Server name is now the map key
	srv, exists := servers["my-api"].(map[string]any)
	if !exists {
		t.Fatal("expected server 'my-api' to exist")
	}

	// Kind may be omitted when inferred from URL
	if srv["url"] != "https://example.com/mcp" {
		t.Errorf("expected url 'https://example.com/mcp', got %v", srv["url"])
	}
}

func TestCLI_Add_HTTP_PositionalURL_WithBearerEnv(t *testing.T) {
	t.Parallel()
	configPath := setupTestConfig(t)

	stdout, stderr, err := runCLI(testBinary, configPath, "add", "figma", "https://mcp.figma.com/mcp", "--bearer-env", "FIGMA_TOKEN")
	if err != nil {
		t.Fatalf("add failed: %v\nstdout: %s\nstderr: %s", err, stdout, stderr)
	}

	if !strings.Contains(stdout, `Added HTTP server "figma"`) {
		t.Errorf("expected success message, got: %s", stdout)
	}

	// Verify bearer env in config
	data, _ := os.ReadFile(configPath)
	var cfg map[string]any
	_ = json.Unmarshal(data, &cfg)

	servers := cfg["servers"].(map[string]any)
	var srv map[string]any
	for _, s := range servers {
		srv = s.(map[string]any)
		break
	}

	if srv["bearer_token_env_var"] != "FIGMA_TOKEN" {
		t.Errorf("expected bearer_token_env_var 'FIGMA_TOKEN', got %v", srv["bearer_token_env_var"])
	}
}

func TestCLI_Add_HTTP_WithOAuthFlags(t *testing.T) {
	t.Parallel()
	configPath := setupTestConfig(t)

	stdout, stderr, err := runCLI(testBinary, configPath, "add", "slack",
		"https://mcp.slack.com/mcp",
		"--oauth-client-id", "12345.67890",
		"--oauth-callback-port", "3118",
		"--scopes", "channels:read",
	)
	if err != nil {
		t.Fatalf("add failed: %v\nstdout: %s\nstderr: %s", err, stdout, stderr)
	}

	if !strings.Contains(stdout, `Added HTTP server "slack"`) {
		t.Errorf("expected success message, got: %s", stdout)
	}

	// Verify OAuth config in saved JSON
	data, _ := os.ReadFile(configPath)
	var cfg map[string]any
	_ = json.Unmarshal(data, &cfg)

	servers := cfg["servers"].(map[string]any)
	srv := servers["slack"].(map[string]any)

	oauthBlock, ok := srv["oauth"].(map[string]any)
	if !ok {
		t.Fatal("expected oauth block in config")
	}
	if oauthBlock["client_id"] != "12345.67890" {
		t.Errorf("expected client_id '12345.67890', got %v", oauthBlock["client_id"])
	}
	if oauthBlock["callback_port"] != float64(3118) {
		t.Errorf("expected callback_port 3118, got %v", oauthBlock["callback_port"])
	}
	scopes, _ := oauthBlock["scopes"].([]any)
	if len(scopes) != 1 || scopes[0] != "channels:read" {
		t.Errorf("expected scopes [channels:read], got %v", oauthBlock["scopes"])
	}

	// bearer_token_env_var should not be set
	if _, exists := srv["bearer_token_env_var"]; exists {
		t.Error("expected no bearer_token_env_var when OAuth is configured")
	}
}

func TestCLI_Add_HTTP_BearerAndOAuth_MutuallyExclusive(t *testing.T) {
	t.Parallel()
	configPath := setupTestConfig(t)

	_, _, err := runCLI(testBinary, configPath, "add", "conflict",
		"https://example.com/mcp",
		"--bearer-env", "TOKEN",
		"--oauth-client-id", "my-id",
	)
	if err == nil {
		t.Fatal("expected error for mutually exclusive bearer + oauth flags")
	}
}

func TestCLI_Add_HTTP_WithHeaders(t *testing.T) {
	t.Parallel()
	configPath := setupTestConfig(t)

	stdout, stderr, err := runCLI(testBinary, configPath, "add", "searxng",
		"https://searxng-mcp.example.com/mcp",
		"--header", "CF-Access-Client-Id: my-id",
		"--header", "CF-Access-Client-Secret: my-secret",
	)
	if err != nil {
		t.Fatalf("add failed: %v\nstdout: %s\nstderr: %s", err, stdout, stderr)
	}

	data, _ := os.ReadFile(configPath)
	var cfg map[string]any
	_ = json.Unmarshal(data, &cfg)
	servers := cfg["servers"].(map[string]any)
	srv := servers["searxng"].(map[string]any)

	headers, ok := srv["http_headers"].(map[string]any)
	if !ok {
		t.Fatalf("expected http_headers map, got %v", srv["http_headers"])
	}
	if headers["CF-Access-Client-Id"] != "my-id" {
		t.Errorf("expected CF-Access-Client-Id=my-id, got %v", headers["CF-Access-Client-Id"])
	}
	if headers["CF-Access-Client-Secret"] != "my-secret" {
		t.Errorf("expected CF-Access-Client-Secret=my-secret, got %v", headers["CF-Access-Client-Secret"])
	}
}

func TestCLI_Add_HTTP_WithHeaders_NoSpaceAfterColon(t *testing.T) {
	t.Parallel()
	configPath := setupTestConfig(t)

	stdout, stderr, err := runCLI(testBinary, configPath, "add", "s",
		"https://example.com/mcp",
		"--header", "X-Foo:bar",
	)
	if err != nil {
		t.Fatalf("add failed: %v\nstdout: %s\nstderr: %s", err, stdout, stderr)
	}

	data, _ := os.ReadFile(configPath)
	var cfg map[string]any
	_ = json.Unmarshal(data, &cfg)
	srv := cfg["servers"].(map[string]any)["s"].(map[string]any)
	headers := srv["http_headers"].(map[string]any)
	if headers["X-Foo"] != "bar" {
		t.Errorf("expected X-Foo=bar, got %v", headers["X-Foo"])
	}
}

func TestCLI_Add_HTTP_WithHeaders_ColonInValue(t *testing.T) {
	t.Parallel()
	configPath := setupTestConfig(t)

	_, stderr, err := runCLI(testBinary, configPath, "add", "s",
		"https://example.com/mcp",
		"--header", "Authorization: Bearer abc:def",
	)
	if err != nil {
		t.Fatalf("add failed: %v\nstderr: %s", err, stderr)
	}

	data, _ := os.ReadFile(configPath)
	var cfg map[string]any
	_ = json.Unmarshal(data, &cfg)
	srv := cfg["servers"].(map[string]any)["s"].(map[string]any)
	headers := srv["http_headers"].(map[string]any)
	if headers["Authorization"] != "Bearer abc:def" {
		t.Errorf("expected Authorization='Bearer abc:def', got %v", headers["Authorization"])
	}
}

func TestCLI_Add_HTTP_WithEnvHeader(t *testing.T) {
	t.Parallel()
	configPath := setupTestConfig(t)

	_, stderr, err := runCLI(testBinary, configPath, "add", "s",
		"https://example.com/mcp",
		"--env-header", "CF-Access-Client-Secret: CF_SECRET",
	)
	if err != nil {
		t.Fatalf("add failed: %v\nstderr: %s", err, stderr)
	}

	data, _ := os.ReadFile(configPath)
	var cfg map[string]any
	_ = json.Unmarshal(data, &cfg)
	srv := cfg["servers"].(map[string]any)["s"].(map[string]any)

	if _, set := srv["http_headers"]; set {
		t.Error("--env-header should not populate http_headers")
	}
	envHeaders, ok := srv["env_http_headers"].(map[string]any)
	if !ok {
		t.Fatalf("expected env_http_headers map, got %v", srv["env_http_headers"])
	}
	if envHeaders["CF-Access-Client-Secret"] != "CF_SECRET" {
		t.Errorf("expected CF-Access-Client-Secret=CF_SECRET, got %v", envHeaders["CF-Access-Client-Secret"])
	}
}

func TestCLI_Add_HTTP_DuplicateHeaderName(t *testing.T) {
	t.Parallel()
	configPath := setupTestConfig(t)

	_, _, err := runCLI(testBinary, configPath, "add", "s",
		"https://example.com/mcp",
		"--header", "X-Foo: a",
		"--header", "X-Foo: b",
	)
	if err == nil {
		t.Fatal("expected error for duplicate header name")
	}
}

func TestCLI_Add_HTTP_DuplicateAcrossHeaderFlags(t *testing.T) {
	t.Parallel()
	configPath := setupTestConfig(t)

	stdout, stderr, err := runCLI(testBinary, configPath, "add", "s",
		"https://example.com/mcp",
		"--header", "X-Foo: a",
		"--env-header", "X-Foo: SOME_ENV",
	)
	if err == nil {
		t.Fatalf("expected error for header set by both --header and --env-header\nstdout: %s\nstderr: %s", stdout, stderr)
	}
	output := stdout + stderr
	if !strings.Contains(output, "both") && !strings.Contains(output, "X-Foo") {
		t.Errorf("expected 'both' / 'X-Foo' in error, got: %s", output)
	}
}

func TestCLI_Add_HTTP_EmptyHeader(t *testing.T) {
	t.Parallel()
	configPath := setupTestConfig(t)

	_, _, err := runCLI(testBinary, configPath, "add", "s",
		"https://example.com/mcp",
		"--header", "",
	)
	if err == nil {
		t.Fatal("expected error for empty --header")
	}

	_, _, err = runCLI(testBinary, configPath, "add", "s",
		"https://example.com/mcp",
		"--header", ":foo",
	)
	if err == nil {
		t.Fatal("expected error for --header with empty name")
	}
}

func TestCLI_Add_Stdio_RejectsHeaderFlags(t *testing.T) {
	t.Parallel()
	configPath := setupTestConfig(t)

	_, _, err := runCLI(testBinary, configPath, "add", "bad-stdio",
		"--header", "X-Foo: bar",
		"--", "echo", "hello",
	)
	if err == nil {
		t.Fatal("expected error for --header on stdio server")
	}

	_, _, err = runCLI(testBinary, configPath, "add", "bad-stdio",
		"--env-header", "X-Foo: ENV",
		"--", "echo", "hello",
	)
	if err == nil {
		t.Fatal("expected error for --env-header on stdio server")
	}
}

func TestParseHeaderFlags(t *testing.T) {
	tests := []struct {
		name    string
		flags   []string
		want    map[string]string
		wantErr bool
	}{
		{name: "nil", flags: nil, want: nil},
		{name: "single", flags: []string{"X-Foo: bar"}, want: map[string]string{"X-Foo": "bar"}},
		{
			name:  "multiple",
			flags: []string{"X-Foo: a", "X-Bar: b"},
			want:  map[string]string{"X-Foo": "a", "X-Bar": "b"},
		},
		{name: "empty entry", flags: []string{""}, wantErr: true},
		{name: "whitespace entry", flags: []string{"   "}, wantErr: true},
		{name: "duplicate within flag", flags: []string{"X-Foo: a", "X-Foo: b"}, wantErr: true},
		{name: "invalid name", flags: []string{"X Foo: bar"}, wantErr: true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := parseHeaderFlags(tt.flags, "--header")
			if (err != nil) != tt.wantErr {
				t.Fatalf("err=%v wantErr=%v", err, tt.wantErr)
			}
			if tt.wantErr {
				return
			}
			if len(got) != len(tt.want) {
				t.Fatalf("got %v want %v", got, tt.want)
			}
			for k, v := range tt.want {
				if got[k] != v {
					t.Errorf("got[%q]=%q want %q", k, got[k], v)
				}
			}
		})
	}
}

func TestCLI_Add_Stdio_RejectsOAuthFlags(t *testing.T) {
	t.Parallel()
	configPath := setupTestConfig(t)

	_, _, err := runCLI(testBinary, configPath, "add", "bad-stdio",
		"--oauth-client-id", "my-id",
		"--", "echo", "hello",
	)
	if err == nil {
		t.Fatal("expected error for OAuth flags on stdio server")
	}
}

func TestCLI_Add_Stdio_WithTimeouts(t *testing.T) {
	t.Parallel()
	configPath := setupTestConfig(t)

	stdout, stderr, err := runCLI(testBinary, configPath, "add", "timed-server",
		"--startup-timeout", "30",
		"--tool-timeout", "120",
		"--", "echo", "hello",
	)
	if err != nil {
		t.Fatalf("add failed: %v\nstdout: %s\nstderr: %s", err, stdout, stderr)
	}

	data, _ := os.ReadFile(configPath)
	var cfg map[string]any
	_ = json.Unmarshal(data, &cfg)
	servers := cfg["servers"].(map[string]any)
	srv := servers["timed-server"].(map[string]any)

	if srv["startup_timeout_sec"] != float64(30) {
		t.Errorf("expected startup_timeout_sec 30, got %v", srv["startup_timeout_sec"])
	}
	if srv["tool_timeout_sec"] != float64(120) {
		t.Errorf("expected tool_timeout_sec 120, got %v", srv["tool_timeout_sec"])
	}
}

func TestCLI_Add_HTTP_WithTimeouts(t *testing.T) {
	t.Parallel()
	configPath := setupTestConfig(t)

	stdout, stderr, err := runCLI(testBinary, configPath, "add", "timed-http",
		"https://example.com/mcp",
		"--startup-timeout", "15",
		"--tool-timeout", "90",
	)
	if err != nil {
		t.Fatalf("add failed: %v\nstdout: %s\nstderr: %s", err, stdout, stderr)
	}

	data, _ := os.ReadFile(configPath)
	var cfg map[string]any
	_ = json.Unmarshal(data, &cfg)
	servers := cfg["servers"].(map[string]any)
	srv := servers["timed-http"].(map[string]any)

	if srv["startup_timeout_sec"] != float64(15) {
		t.Errorf("expected startup_timeout_sec 15, got %v", srv["startup_timeout_sec"])
	}
	if srv["tool_timeout_sec"] != float64(90) {
		t.Errorf("expected tool_timeout_sec 90, got %v", srv["tool_timeout_sec"])
	}
}

func TestCLI_Add_NegativeTimeout_Rejected(t *testing.T) {
	t.Parallel()
	configPath := setupTestConfig(t)

	_, _, err := runCLI(testBinary, configPath, "add", "bad-timeout",
		"--startup-timeout", "-5",
		"--", "echo", "hello",
	)
	if err == nil {
		t.Fatal("expected error for negative --startup-timeout")
	}

	_, _, err = runCLI(testBinary, configPath, "add", "bad-timeout",
		"--tool-timeout", "-1",
		"--", "echo", "hello",
	)
	if err == nil {
		t.Fatal("expected error for negative --tool-timeout")
	}
}

func TestCLI_List(t *testing.T) {
	t.Parallel()
	configPath := setupTestConfig(t)

	// Add servers
	_, _, _ = runCLI(testBinary, configPath, "add", "alpha", "--", "echo", "a")
	_, _, _ = runCLI(testBinary, configPath, "add", "beta", "--", "echo", "b")

	// List
	stdout, stderr, err := runCLI(testBinary, configPath, "list")
	if err != nil {
		t.Fatalf("list failed: %v\nstdout: %s\nstderr: %s", err, stdout, stderr)
	}

	if !strings.Contains(stdout, "alpha") || !strings.Contains(stdout, "beta") {
		t.Errorf("expected both servers in output, got: %s", stdout)
	}

	if !strings.Contains(stdout, "NAME") || !strings.Contains(stdout, "COMMAND") {
		t.Errorf("expected table headers, got: %s", stdout)
	}
}

func TestCLI_List_JSON(t *testing.T) {
	t.Parallel()
	configPath := setupTestConfig(t)

	// Add a server
	_, _, _ = runCLI(testBinary, configPath, "add", "my-server", "--", "echo", "hello")

	// List as JSON
	stdout, stderr, err := runCLI(testBinary, configPath, "list", "--json")
	if err != nil {
		t.Fatalf("list --json failed: %v\nstdout: %s\nstderr: %s", err, stdout, stderr)
	}

	var servers []map[string]any
	if err := json.Unmarshal([]byte(stdout), &servers); err != nil {
		t.Fatalf("failed to parse JSON: %v\noutput: %s", err, stdout)
	}

	if len(servers) != 1 {
		t.Errorf("expected 1 server, got %d", len(servers))
	}

	if servers[0]["name"] != "my-server" {
		t.Errorf("expected name 'my-server', got %v", servers[0]["name"])
	}

	// Verify ID is not in JSON output
	if _, hasID := servers[0]["id"]; hasID {
		t.Error("ID should not be exposed in JSON output")
	}
}

func TestCLI_List_Empty(t *testing.T) {
	t.Parallel()
	configPath := setupTestConfig(t)

	stdout, stderr, err := runCLI(testBinary, configPath, "list")
	if err != nil {
		t.Fatalf("list failed: %v\nstdout: %s\nstderr: %s", err, stdout, stderr)
	}

	if !strings.Contains(stdout, "No servers configured") {
		t.Errorf("expected 'No servers configured', got: %s", stdout)
	}
}

func TestCLI_Remove(t *testing.T) {
	t.Parallel()
	configPath := setupTestConfig(t)

	// Add a server
	_, _, _ = runCLI(testBinary, configPath, "add", "my-server", "--", "echo", "hello")

	// Remove with --yes
	stdout, stderr, err := runCLI(testBinary, configPath, "remove", "my-server", "--yes")
	if err != nil {
		t.Fatalf("remove failed: %v\nstdout: %s\nstderr: %s", err, stdout, stderr)
	}

	if !strings.Contains(stdout, `Removed server "my-server"`) {
		t.Errorf("expected success message, got: %s", stdout)
	}

	// Verify server is gone
	listOut, _, _ := runCLI(testBinary, configPath, "list")
	if strings.Contains(listOut, "my-server") {
		t.Error("server should have been removed")
	}
}

func TestCLI_Remove_NotFound(t *testing.T) {
	t.Parallel()
	configPath := setupTestConfig(t)

	stdout, stderr, err := runCLI(testBinary, configPath, "remove", "nonexistent", "--yes")
	if err == nil {
		t.Fatal("expected error for non-existent server")
	}

	output := stdout + stderr
	if !strings.Contains(output, "not found") {
		t.Errorf("expected 'not found' error, got: %s", output)
	}
}

// ============================================================================
// Namespace CLI Tests
// ============================================================================

func TestCLI_Namespace_Add(t *testing.T) {
	t.Parallel()
	configPath := setupTestConfig(t)

	stdout, stderr, err := runCLI(testBinary, configPath, "namespace", "add", "dev", "--description", "Development")
	if err != nil {
		t.Fatalf("namespace add failed: %v\nstdout: %s\nstderr: %s", err, stdout, stderr)
	}

	if !strings.Contains(stdout, `Added namespace "dev"`) {
		t.Errorf("expected success message, got: %s", stdout)
	}

	// Verify in config
	data, _ := os.ReadFile(configPath)
	var config map[string]any
	_ = json.Unmarshal(data, &config)

	namespaces := config["namespaces"].(map[string]any)
	if len(namespaces) != 1 {
		t.Errorf("expected 1 namespace, got %d", len(namespaces))
	}

	// Namespace name is now the map key
	ns, exists := namespaces["dev"].(map[string]any)
	if !exists {
		t.Fatal("expected namespace 'dev' to exist")
	}
	if ns["description"] != "Development" {
		t.Errorf("expected description 'Development', got %v", ns["description"])
	}
}

func TestCLI_Namespace_Add_DuplicateName(t *testing.T) {
	t.Parallel()
	configPath := setupTestConfig(t)

	_, _, _ = runCLI(testBinary, configPath, "namespace", "add", "dev")

	stdout, stderr, err := runCLI(testBinary, configPath, "namespace", "add", "dev")
	if err == nil {
		t.Fatal("expected error for duplicate name")
	}

	output := stdout + stderr
	if !strings.Contains(output, "already exists") {
		t.Errorf("expected 'already exists' error, got: %s", output)
	}
}

func TestCLI_Namespace_List(t *testing.T) {
	t.Parallel()
	configPath := setupTestConfig(t)

	_, _, _ = runCLI(testBinary, configPath, "namespace", "add", "dev", "--description", "Development")
	_, _, _ = runCLI(testBinary, configPath, "namespace", "add", "prod", "--description", "Production")

	stdout, stderr, err := runCLI(testBinary, configPath, "namespace", "list")
	if err != nil {
		t.Fatalf("namespace list failed: %v\nstdout: %s\nstderr: %s", err, stdout, stderr)
	}

	if !strings.Contains(stdout, "dev") || !strings.Contains(stdout, "prod") {
		t.Errorf("expected both namespaces in output, got: %s", stdout)
	}

	if !strings.Contains(stdout, "NAME") || !strings.Contains(stdout, "DESCRIPTION") {
		t.Errorf("expected table headers, got: %s", stdout)
	}
}

func TestCLI_Namespace_List_JSON(t *testing.T) {
	t.Parallel()
	configPath := setupTestConfig(t)

	_, _, _ = runCLI(testBinary, configPath, "namespace", "add", "dev")

	stdout, stderr, err := runCLI(testBinary, configPath, "namespace", "list", "--json")
	if err != nil {
		t.Fatalf("namespace list --json failed: %v\nstdout: %s\nstderr: %s", err, stdout, stderr)
	}

	var namespaces []map[string]any
	if err := json.Unmarshal([]byte(stdout), &namespaces); err != nil {
		t.Fatalf("failed to parse JSON: %v\noutput: %s", err, stdout)
	}

	if len(namespaces) != 1 {
		t.Errorf("expected 1 namespace, got %d", len(namespaces))
	}

	if namespaces[0]["name"] != "dev" {
		t.Errorf("expected name 'dev', got %v", namespaces[0]["name"])
	}
}

func TestCLI_Namespace_List_Empty(t *testing.T) {
	t.Parallel()
	configPath := setupTestConfig(t)

	stdout, stderr, err := runCLI(testBinary, configPath, "namespace", "list")
	if err != nil {
		t.Fatalf("namespace list failed: %v\nstdout: %s\nstderr: %s", err, stdout, stderr)
	}

	if !strings.Contains(stdout, "No namespaces configured") {
		t.Errorf("expected 'No namespaces configured', got: %s", stdout)
	}
}

func TestCLI_Namespace_SetCompression(t *testing.T) {
	t.Parallel()
	configPath := setupTestConfig(t)

	_, _, _ = runCLI(testBinary, configPath, "namespace", "add", "work")

	stdout, stderr, err := runCLI(testBinary, configPath, "namespace", "set-compression", "work", "medium")
	if err != nil {
		t.Fatalf("set-compression failed: %v\nstdout: %s\nstderr: %s", err, stdout, stderr)
	}
	if !strings.Contains(stdout, `Compression set to "medium" for namespace "work"`) {
		t.Errorf("expected success message, got: %s", stdout)
	}

	cfg, err := config.LoadFrom(configPath)
	if err != nil {
		t.Fatalf("load config: %v", err)
	}
	if ns, _ := cfg.GetNamespace("work"); ns.Compression != "medium" {
		t.Errorf("compression = %q, want %q", ns.Compression, "medium")
	}

	// Shown in list --json.
	stdout, stderr, err = runCLI(testBinary, configPath, "namespace", "list", "--json")
	if err != nil {
		t.Fatalf("namespace list --json failed: %v\nstdout: %s\nstderr: %s", err, stdout, stderr)
	}
	var namespaces []map[string]any
	if err := json.Unmarshal([]byte(stdout), &namespaces); err != nil {
		t.Fatalf("failed to parse JSON: %v\noutput: %s", err, stdout)
	}
	if len(namespaces) != 1 || namespaces[0]["compression"] != "medium" {
		t.Errorf("expected compression 'medium' in JSON output, got: %s", stdout)
	}

	// "off" clears the setting (stored as absent, not "off").
	stdout, stderr, err = runCLI(testBinary, configPath, "namespace", "set-compression", "work", "off")
	if err != nil {
		t.Fatalf("set-compression off failed: %v\nstdout: %s\nstderr: %s", err, stdout, stderr)
	}
	if !strings.Contains(stdout, `Compression disabled for namespace "work"`) {
		t.Errorf("expected disabled message, got: %s", stdout)
	}
	data, _ := os.ReadFile(configPath)
	if strings.Contains(string(data), `"compression"`) {
		t.Errorf("expected compression key removed from config, got: %s", data)
	}
}

func TestCLI_Namespace_SetCompression_Invalid(t *testing.T) {
	t.Parallel()
	configPath := setupTestConfig(t)

	_, _, _ = runCLI(testBinary, configPath, "namespace", "add", "work")

	stdout, stderr, err := runCLI(testBinary, configPath, "namespace", "set-compression", "work", "bogus")
	if err == nil {
		t.Fatal("expected error for invalid level")
	}
	if output := stdout + stderr; !strings.Contains(output, "invalid compression level") {
		t.Errorf("expected 'invalid compression level' error, got: %s", output)
	}

	stdout, stderr, err = runCLI(testBinary, configPath, "namespace", "set-compression", "missing", "medium")
	if err == nil {
		t.Fatal("expected error for missing namespace")
	}
	if output := stdout + stderr; !strings.Contains(output, "not found") {
		t.Errorf("expected 'not found' error, got: %s", output)
	}
}

func TestCLI_Namespace_Remove(t *testing.T) {
	t.Parallel()
	configPath := setupTestConfig(t)

	_, _, _ = runCLI(testBinary, configPath, "namespace", "add", "dev")

	stdout, stderr, err := runCLI(testBinary, configPath, "namespace", "remove", "dev", "--yes")
	if err != nil {
		t.Fatalf("namespace remove failed: %v\nstdout: %s\nstderr: %s", err, stdout, stderr)
	}

	if !strings.Contains(stdout, `Removed namespace "dev"`) {
		t.Errorf("expected success message, got: %s", stdout)
	}

	// Verify namespace is gone
	listOut, _, _ := runCLI(testBinary, configPath, "namespace", "list")
	if strings.Contains(listOut, "dev") && !strings.Contains(listOut, "No namespaces") {
		t.Error("namespace should have been removed")
	}
}

func TestCLI_Namespace_Remove_NotFound(t *testing.T) {
	t.Parallel()
	configPath := setupTestConfig(t)

	stdout, stderr, err := runCLI(testBinary, configPath, "namespace", "remove", "nonexistent", "--yes")
	if err == nil {
		t.Fatal("expected error for non-existent namespace")
	}

	output := stdout + stderr
	if !strings.Contains(output, "not found") {
		t.Errorf("expected 'not found' error, got: %s", output)
	}
}

func TestCLI_Namespace_Assign(t *testing.T) {
	t.Parallel()
	configPath := setupTestConfig(t)

	// Add server and namespace
	_, _, _ = runCLI(testBinary, configPath, "add", "my-server", "--", "echo", "hello")
	_, _, _ = runCLI(testBinary, configPath, "namespace", "add", "dev")

	stdout, stderr, err := runCLI(testBinary, configPath, "namespace", "assign", "dev", "my-server")
	if err != nil {
		t.Fatalf("namespace assign failed: %v\nstdout: %s\nstderr: %s", err, stdout, stderr)
	}

	if !strings.Contains(stdout, `Assigned server "my-server" to namespace "dev"`) {
		t.Errorf("expected success message, got: %s", stdout)
	}

	// Verify in list
	listOut, _, _ := runCLI(testBinary, configPath, "namespace", "list")
	if !strings.Contains(listOut, "1") { // 1 server assigned
		t.Errorf("expected 1 server count, got: %s", listOut)
	}
}

func TestCLI_Namespace_Assign_NotFound(t *testing.T) {
	t.Parallel()
	configPath := setupTestConfig(t)

	_, _, _ = runCLI(testBinary, configPath, "namespace", "add", "dev")

	stdout, stderr, err := runCLI(testBinary, configPath, "namespace", "assign", "dev", "nonexistent")
	if err == nil {
		t.Fatal("expected error for non-existent server")
	}

	output := stdout + stderr
	if !strings.Contains(output, "not found") {
		t.Errorf("expected 'not found' error, got: %s", output)
	}
}

func TestCLI_Namespace_Unassign(t *testing.T) {
	t.Parallel()
	configPath := setupTestConfig(t)

	_, _, _ = runCLI(testBinary, configPath, "add", "my-server", "--", "echo", "hello")
	_, _, _ = runCLI(testBinary, configPath, "namespace", "add", "dev")
	_, _, _ = runCLI(testBinary, configPath, "namespace", "assign", "dev", "my-server")

	stdout, stderr, err := runCLI(testBinary, configPath, "namespace", "unassign", "dev", "my-server")
	if err != nil {
		t.Fatalf("namespace unassign failed: %v\nstdout: %s\nstderr: %s", err, stdout, stderr)
	}

	if !strings.Contains(stdout, `Unassigned server "my-server" from namespace "dev"`) {
		t.Errorf("expected success message, got: %s", stdout)
	}
}

func TestCLI_Namespace_Default(t *testing.T) {
	t.Parallel()
	configPath := setupTestConfig(t)

	_, _, _ = runCLI(testBinary, configPath, "namespace", "add", "dev")

	stdout, stderr, err := runCLI(testBinary, configPath, "namespace", "default", "dev")
	if err != nil {
		t.Fatalf("namespace default failed: %v\nstdout: %s\nstderr: %s", err, stdout, stderr)
	}

	if !strings.Contains(stdout, `Set default namespace to "dev"`) {
		t.Errorf("expected success message, got: %s", stdout)
	}

	// Verify in list output (should show *)
	listOut, _, _ := runCLI(testBinary, configPath, "namespace", "list")
	if !strings.Contains(listOut, "*") {
		t.Errorf("expected default indicator (*), got: %s", listOut)
	}
}

func TestCLI_Namespace_SetDenyDefault(t *testing.T) {
	t.Parallel()
	configPath := setupTestConfig(t)

	_, _, _ = runCLI(testBinary, configPath, "namespace", "add", "prod")

	stdout, stderr, err := runCLI(testBinary, configPath, "namespace", "set-deny-default", "prod", "true")
	if err != nil {
		t.Fatalf("namespace set-deny-default failed: %v\nstdout: %s\nstderr: %s", err, stdout, stderr)
	}

	if !strings.Contains(stdout, `Deny-by-default enabled for namespace "prod"`) {
		t.Errorf("expected success message, got: %s", stdout)
	}

	// Verify in list
	listOut, _, _ := runCLI(testBinary, configPath, "namespace", "list")
	if !strings.Contains(listOut, "yes") { // deny-default column shows "yes"
		t.Errorf("expected deny-default 'yes', got: %s", listOut)
	}
}

// ============================================================================
// Permission CLI Tests
// ============================================================================

func TestCLI_Permission_Set(t *testing.T) {
	t.Parallel()
	configPath := setupTestConfig(t)

	_, _, _ = runCLI(testBinary, configPath, "add", "api-server", "--", "echo", "hello")
	_, _, _ = runCLI(testBinary, configPath, "namespace", "add", "prod")

	stdout, stderr, err := runCLI(testBinary, configPath, "permission", "set", "prod", "api-server", "create_user", "deny")
	if err != nil {
		t.Fatalf("permission set failed: %v\nstdout: %s\nstderr: %s", err, stdout, stderr)
	}

	if !strings.Contains(stdout, "denied") {
		t.Errorf("expected 'denied' in output, got: %s", stdout)
	}
}

func TestCLI_Permission_Set_NotFound(t *testing.T) {
	t.Parallel()
	configPath := setupTestConfig(t)

	_, _, _ = runCLI(testBinary, configPath, "namespace", "add", "prod")

	stdout, stderr, err := runCLI(testBinary, configPath, "permission", "set", "prod", "nonexistent", "tool", "allow")
	if err == nil {
		t.Fatal("expected error for non-existent server")
	}

	output := stdout + stderr
	if !strings.Contains(output, "not found") {
		t.Errorf("expected 'not found' error, got: %s", output)
	}
}

func TestCLI_Permission_List(t *testing.T) {
	t.Parallel()
	configPath := setupTestConfig(t)

	_, _, _ = runCLI(testBinary, configPath, "add", "api-server", "--", "echo", "hello")
	_, _, _ = runCLI(testBinary, configPath, "namespace", "add", "prod")
	_, _, _ = runCLI(testBinary, configPath, "permission", "set", "prod", "api-server", "create_user", "deny")
	_, _, _ = runCLI(testBinary, configPath, "permission", "set", "prod", "api-server", "read_user", "allow")

	stdout, stderr, err := runCLI(testBinary, configPath, "permission", "list", "prod")
	if err != nil {
		t.Fatalf("permission list failed: %v\nstdout: %s\nstderr: %s", err, stdout, stderr)
	}

	if !strings.Contains(stdout, "create_user") || !strings.Contains(stdout, "read_user") {
		t.Errorf("expected both permissions in output, got: %s", stdout)
	}

	if !strings.Contains(stdout, "deny") || !strings.Contains(stdout, "allow") {
		t.Errorf("expected permission values, got: %s", stdout)
	}
}

func TestCLI_Permission_List_JSON(t *testing.T) {
	t.Parallel()
	configPath := setupTestConfig(t)

	_, _, _ = runCLI(testBinary, configPath, "add", "api-server", "--", "echo", "hello")
	_, _, _ = runCLI(testBinary, configPath, "namespace", "add", "prod")
	_, _, _ = runCLI(testBinary, configPath, "permission", "set", "prod", "api-server", "create_user", "deny")

	stdout, stderr, err := runCLI(testBinary, configPath, "permission", "list", "prod", "--json")
	if err != nil {
		t.Fatalf("permission list --json failed: %v\nstdout: %s\nstderr: %s", err, stdout, stderr)
	}

	var result map[string]any
	if err := json.Unmarshal([]byte(stdout), &result); err != nil {
		t.Fatalf("failed to parse JSON: %v\noutput: %s", err, stdout)
	}

	if result["namespace"] != "prod" {
		t.Errorf("expected namespace 'prod', got %v", result["namespace"])
	}

	permissions := result["permissions"].([]any)
	if len(permissions) != 1 {
		t.Errorf("expected 1 permission, got %d", len(permissions))
	}
}

func TestCLI_Permission_List_Empty(t *testing.T) {
	t.Parallel()
	configPath := setupTestConfig(t)

	_, _, _ = runCLI(testBinary, configPath, "namespace", "add", "prod")

	stdout, stderr, err := runCLI(testBinary, configPath, "permission", "list", "prod")
	if err != nil {
		t.Fatalf("permission list failed: %v\nstdout: %s\nstderr: %s", err, stdout, stderr)
	}

	if !strings.Contains(stdout, "No explicit permissions") {
		t.Errorf("expected 'No explicit permissions', got: %s", stdout)
	}
}

func TestCLI_Permission_Unset(t *testing.T) {
	t.Parallel()
	configPath := setupTestConfig(t)

	_, _, _ = runCLI(testBinary, configPath, "add", "api-server", "--", "echo", "hello")
	_, _, _ = runCLI(testBinary, configPath, "namespace", "add", "prod")
	_, _, _ = runCLI(testBinary, configPath, "permission", "set", "prod", "api-server", "create_user", "deny")

	stdout, stderr, err := runCLI(testBinary, configPath, "permission", "unset", "prod", "api-server", "create_user")
	if err != nil {
		t.Fatalf("permission unset failed: %v\nstdout: %s\nstderr: %s", err, stdout, stderr)
	}

	if !strings.Contains(stdout, "Removed permission") {
		t.Errorf("expected success message, got: %s", stdout)
	}

	// Verify permission is gone
	listOut, _, _ := runCLI(testBinary, configPath, "permission", "list", "prod")
	if strings.Contains(listOut, "create_user") {
		t.Error("permission should have been removed")
	}
}

func TestCLI_Permission_Set_NormalizesQualifiedName(t *testing.T) {
	t.Parallel()
	configPath := setupTestConfig(t)

	_, _, _ = runCLI(testBinary, configPath, "add", "api-server", "--", "echo", "hello")
	_, _, _ = runCLI(testBinary, configPath, "namespace", "add", "prod")

	serverID := getServerName(t, configPath, "api-server")

	// Use a qualified name like "<serverID>.create_user" - should be normalized to "create_user"
	stdout, stderr, err := runCLI(testBinary, configPath, "permission", "set", "prod", "api-server", serverID+".create_user", "deny")
	if err != nil {
		t.Fatalf("permission set failed: %v\nstdout: %s\nstderr: %s", err, stdout, stderr)
	}

	// List should show "create_user" not "srv.create_user"
	listOut, _, _ := runCLI(testBinary, configPath, "permission", "list", "prod")
	if strings.Contains(listOut, "srv.create_user") {
		t.Error("qualified name should have been normalized")
	}
	if !strings.Contains(listOut, "create_user") {
		t.Error("expected normalized tool name 'create_user'")
	}
}

func TestCLI_Permission_Unset_NormalizesQualifiedName(t *testing.T) {
	t.Parallel()
	configPath := setupTestConfig(t)

	_, _, _ = runCLI(testBinary, configPath, "add", "api-server", "--", "echo", "hello")
	_, _, _ = runCLI(testBinary, configPath, "namespace", "add", "prod")
	_, _, _ = runCLI(testBinary, configPath, "permission", "set", "prod", "api-server", "create_user", "deny")

	serverID := getServerName(t, configPath, "api-server")

	// Unset with a qualified name - should still work
	stdout, stderr, err := runCLI(testBinary, configPath, "permission", "unset", "prod", "api-server", serverID+".create_user")
	if err != nil {
		t.Fatalf("permission unset failed: %v\nstdout: %s\nstderr: %s", err, stdout, stderr)
	}

	if !strings.Contains(stdout, "Removed permission") {
		t.Errorf("expected success message, got: %s", stdout)
	}

	// Verify permission is gone
	listOut, _, _ := runCLI(testBinary, configPath, "permission", "list", "prod")
	if strings.Contains(listOut, "create_user") {
		t.Error("permission should have been removed")
	}
}

func TestCLI_Permission_DoesNotStripDotsInToolNames(t *testing.T) {
	t.Parallel()
	configPath := setupTestConfig(t)

	_, _, _ = runCLI(testBinary, configPath, "add", "api-server", "--", "echo", "hello")
	_, _, _ = runCLI(testBinary, configPath, "namespace", "add", "prod")

	stdout, stderr, err := runCLI(testBinary, configPath, "permission", "set", "prod", "api-server", "fs.read_file", "deny")
	if err != nil {
		t.Fatalf("permission set failed: %v\nstdout: %s\nstderr: %s", err, stdout, stderr)
	}

	listOut, _, _ := runCLI(testBinary, configPath, "permission", "list", "prod")
	if !strings.Contains(listOut, "fs.read_file") {
		t.Error("expected tool name with dots to be preserved")
	}
	if strings.Contains(stdout, "Removed permission") || strings.Contains(stderr, "invalid") {
		t.Logf("unexpected output while setting permission: stdout=%q stderr=%q", stdout, stderr)
	}
}

// ============================================================================
// Server Default CLI Tests
// ============================================================================

func TestCLI_Permission_SetServerDefault(t *testing.T) {
	t.Parallel()
	configPath := setupTestConfig(t)

	_, _, _ = runCLI(testBinary, configPath, "add", "grafana", "--", "echo", "hello")
	_, _, _ = runCLI(testBinary, configPath, "namespace", "add", "work")

	stdout, stderr, err := runCLI(testBinary, configPath, "permission", "set-server-default", "work", "grafana", "deny")
	if err != nil {
		t.Fatalf("set-server-default failed: %v\nstdout: %s\nstderr: %s", err, stdout, stderr)
	}

	if !strings.Contains(stdout, "deny") {
		t.Errorf("expected 'deny' in output, got: %s", stdout)
	}
}

func TestCLI_Permission_UnsetServerDefault(t *testing.T) {
	t.Parallel()
	configPath := setupTestConfig(t)

	_, _, _ = runCLI(testBinary, configPath, "add", "grafana", "--", "echo", "hello")
	_, _, _ = runCLI(testBinary, configPath, "namespace", "add", "work")
	_, _, _ = runCLI(testBinary, configPath, "permission", "set-server-default", "work", "grafana", "deny")

	stdout, stderr, err := runCLI(testBinary, configPath, "permission", "unset-server-default", "work", "grafana")
	if err != nil {
		t.Fatalf("unset-server-default failed: %v\nstdout: %s\nstderr: %s", err, stdout, stderr)
	}

	if !strings.Contains(stdout, "Removed server default") {
		t.Errorf("expected success message, got: %s", stdout)
	}

	// Verify it's gone from list output
	listOut, _, _ := runCLI(testBinary, configPath, "permission", "list", "work")
	if strings.Contains(listOut, "grafana") && strings.Contains(listOut, "deny by default") {
		t.Error("server default should have been removed from list output")
	}
}

func TestCLI_Permission_SetServerDefault_NotFound(t *testing.T) {
	t.Parallel()
	configPath := setupTestConfig(t)

	_, _, _ = runCLI(testBinary, configPath, "namespace", "add", "work")

	// Non-existent server
	stdout, stderr, err := runCLI(testBinary, configPath, "permission", "set-server-default", "work", "nonexistent", "deny")
	if err == nil {
		t.Fatal("expected error for non-existent server")
	}
	output := stdout + stderr
	if !strings.Contains(output, "not found") {
		t.Errorf("expected 'not found' error, got: %s", output)
	}

	// Non-existent namespace
	_, _, _ = runCLI(testBinary, configPath, "add", "grafana", "--", "echo", "hello")
	stdout, stderr, err = runCLI(testBinary, configPath, "permission", "set-server-default", "nonexistent", "grafana", "deny")
	if err == nil {
		t.Fatal("expected error for non-existent namespace")
	}
	output = stdout + stderr
	if !strings.Contains(output, "not found") {
		t.Errorf("expected 'not found' error, got: %s", output)
	}
}

func TestCLI_Permission_List_WithServerDefaults(t *testing.T) {
	t.Parallel()
	configPath := setupTestConfig(t)

	_, _, _ = runCLI(testBinary, configPath, "add", "grafana", "--", "echo", "hello")
	_, _, _ = runCLI(testBinary, configPath, "namespace", "add", "work")
	_, _, _ = runCLI(testBinary, configPath, "permission", "set-server-default", "work", "grafana", "deny")

	// Table output - with server defaults but no explicit tool permissions
	stdout, stderr, err := runCLI(testBinary, configPath, "permission", "list", "work")
	if err != nil {
		t.Fatalf("permission list failed: %v\nstdout: %s\nstderr: %s", err, stdout, stderr)
	}
	if !strings.Contains(stdout, "Server defaults:") {
		t.Errorf("expected 'Server defaults:' section, got: %s", stdout)
	}
	if !strings.Contains(stdout, "grafana") || !strings.Contains(stdout, "deny") {
		t.Errorf("expected both grafana and deny in output, got: %s", stdout)
	}

	// JSON output
	stdout, stderr, err = runCLI(testBinary, configPath, "permission", "list", "work", "--json")
	if err != nil {
		t.Fatalf("permission list --json failed: %v\nstdout: %s\nstderr: %s", err, stdout, stderr)
	}

	var result map[string]any
	if err := json.Unmarshal([]byte(stdout), &result); err != nil {
		t.Fatalf("failed to parse JSON: %v\noutput: %s", err, stdout)
	}

	sd, ok := result["serverDefaults"]
	if !ok {
		t.Fatal("expected 'serverDefaults' field in JSON output")
	}
	sdMap, ok := sd.(map[string]any)
	if !ok {
		t.Fatalf("expected serverDefaults to be a map, got %T", sd)
	}
	if sdMap["grafana"] != "deny" {
		t.Errorf("expected grafana=deny, got %v", sdMap["grafana"])
	}
}

func TestCLI_Permission_List_WithServerDefaults_AndToolPermissions(t *testing.T) {
	t.Parallel()
	configPath := setupTestConfig(t)

	_, _, _ = runCLI(testBinary, configPath, "add", "grafana", "--", "echo", "hello")
	_, _, _ = runCLI(testBinary, configPath, "namespace", "add", "work")
	_, _, _ = runCLI(testBinary, configPath, "permission", "set-server-default", "work", "grafana", "deny")
	_, _, _ = runCLI(testBinary, configPath, "permission", "set", "work", "grafana", "query_loki_logs", "allow")

	stdout, stderr, err := runCLI(testBinary, configPath, "permission", "list", "work")
	if err != nil {
		t.Fatalf("permission list failed: %v\nstdout: %s\nstderr: %s", err, stdout, stderr)
	}

	// Should show both server defaults section and tool permissions
	if !strings.Contains(stdout, "Server defaults:") {
		t.Errorf("expected 'Server defaults:' section, got: %s", stdout)
	}
	if !strings.Contains(stdout, "query_loki_logs") {
		t.Errorf("expected tool permission in output, got: %s", stdout)
	}
}

// ============================================================================
// Server Deny Tool CLI Tests
// ============================================================================

func TestCLI_Server_DenyTool(t *testing.T) {
	t.Parallel()
	configPath := setupTestConfig(t)

	// Add a server first
	_, _, err := runCLI(testBinary, configPath, "add", "my-server", "--", "echo", "hello")
	if err != nil {
		t.Fatalf("add failed: %v", err)
	}

	// Deny a tool
	stdout, stderr, err := runCLI(testBinary, configPath, "server", "deny-tool", "my-server", "delete_file")
	if err != nil {
		t.Fatalf("server deny-tool failed: %v\nstdout: %s\nstderr: %s", err, stdout, stderr)
	}

	// Verify config
	cfg, err := config.LoadFrom(configPath)
	if err != nil {
		t.Fatalf("load config: %v", err)
	}
	srv, _ := cfg.GetServer("my-server")
	if !srv.IsToolDenied("delete_file") {
		t.Error("expected delete_file to be denied")
	}

	// Deny same tool again (idempotent)
	_, _, err = runCLI(testBinary, configPath, "server", "deny-tool", "my-server", "delete_file")
	if err != nil {
		t.Fatalf("idempotent deny-tool failed: %v", err)
	}
	cfg, _ = config.LoadFrom(configPath)
	srv, _ = cfg.GetServer("my-server")
	if len(srv.DeniedTools) != 1 {
		t.Errorf("expected 1 denied tool (idempotent), got %d", len(srv.DeniedTools))
	}
}

func TestCLI_Server_DenyTool_Multiple(t *testing.T) {
	t.Parallel()
	configPath := setupTestConfig(t)

	_, _, _ = runCLI(testBinary, configPath, "add", "my-server", "--", "echo", "hello")

	// Deny multiple tools in one call
	stdout, stderr, err := runCLI(testBinary, configPath, "server", "deny-tool", "my-server", "delete_file", "move_file")
	if err != nil {
		t.Fatalf("server deny-tool multiple failed: %v\nstdout: %s\nstderr: %s", err, stdout, stderr)
	}

	cfg, _ := config.LoadFrom(configPath)
	srv, _ := cfg.GetServer("my-server")
	if len(srv.DeniedTools) != 2 {
		t.Errorf("expected 2 denied tools, got %d: %v", len(srv.DeniedTools), srv.DeniedTools)
	}
}

func TestCLI_Server_AllowTool(t *testing.T) {
	t.Parallel()
	configPath := setupTestConfig(t)

	_, _, _ = runCLI(testBinary, configPath, "add", "my-server", "--", "echo", "hello")
	_, _, _ = runCLI(testBinary, configPath, "server", "deny-tool", "my-server", "delete_file")

	// Allow the tool
	stdout, stderr, err := runCLI(testBinary, configPath, "server", "allow-tool", "my-server", "delete_file")
	if err != nil {
		t.Fatalf("server allow-tool failed: %v\nstdout: %s\nstderr: %s", err, stdout, stderr)
	}

	cfg, _ := config.LoadFrom(configPath)
	srv, _ := cfg.GetServer("my-server")
	if srv.IsToolDenied("delete_file") {
		t.Error("expected delete_file to no longer be denied")
	}
}

func TestCLI_Server_AllowTool_NotDenied(t *testing.T) {
	t.Parallel()
	configPath := setupTestConfig(t)

	_, _, _ = runCLI(testBinary, configPath, "add", "my-server", "--", "echo", "hello")

	// Allow a tool that isn't denied (no-op, no error)
	_, _, err := runCLI(testBinary, configPath, "server", "allow-tool", "my-server", "read_file")
	if err != nil {
		t.Fatalf("allow-tool on non-denied tool should not error: %v", err)
	}
}

func TestCLI_Server_DeniedTools(t *testing.T) {
	t.Parallel()
	configPath := setupTestConfig(t)

	_, _, _ = runCLI(testBinary, configPath, "add", "my-server", "--", "echo", "hello")
	_, _, _ = runCLI(testBinary, configPath, "server", "deny-tool", "my-server", "delete_file", "move_file")

	// List denied tools
	stdout, stderr, err := runCLI(testBinary, configPath, "server", "denied-tools", "my-server")
	if err != nil {
		t.Fatalf("server denied-tools failed: %v\nstdout: %s\nstderr: %s", err, stdout, stderr)
	}

	if !strings.Contains(stdout, "delete_file") {
		t.Errorf("expected delete_file in output, got: %s", stdout)
	}
	if !strings.Contains(stdout, "move_file") {
		t.Errorf("expected move_file in output, got: %s", stdout)
	}
}

func TestCLI_Server_DeniedTools_JSON(t *testing.T) {
	t.Parallel()
	configPath := setupTestConfig(t)

	_, _, _ = runCLI(testBinary, configPath, "add", "my-server", "--", "echo", "hello")
	_, _, _ = runCLI(testBinary, configPath, "server", "deny-tool", "my-server", "delete_file")

	stdout, stderr, err := runCLI(testBinary, configPath, "server", "denied-tools", "my-server", "--json")
	if err != nil {
		t.Fatalf("server denied-tools --json failed: %v\nstdout: %s\nstderr: %s", err, stdout, stderr)
	}

	var tools []string
	if err := json.Unmarshal([]byte(stdout), &tools); err != nil {
		t.Fatalf("invalid JSON output: %v\nraw: %s", err, stdout)
	}
	if len(tools) != 1 || tools[0] != "delete_file" {
		t.Errorf("expected [\"delete_file\"], got %v", tools)
	}
}

func TestCLI_Server_DeniedTools_Empty(t *testing.T) {
	t.Parallel()
	configPath := setupTestConfig(t)

	_, _, _ = runCLI(testBinary, configPath, "add", "my-server", "--", "echo", "hello")

	stdout, _, err := runCLI(testBinary, configPath, "server", "denied-tools", "my-server")
	if err != nil {
		t.Fatalf("server denied-tools (empty) failed: %v", err)
	}

	if !strings.Contains(stdout, "No denied tools") {
		t.Errorf("expected 'No denied tools' message, got: %s", stdout)
	}
}

func TestCLI_Server_DenyTool_NormalizesQualifiedName(t *testing.T) {
	t.Parallel()
	configPath := setupTestConfig(t)

	_, _, _ = runCLI(testBinary, configPath, "add", "filesystem", "--", "echo", "hello")

	// Deny using qualified name (as copied from tools/list)
	_, _, err := runCLI(testBinary, configPath, "server", "deny-tool", "filesystem", "filesystem.delete_file")
	if err != nil {
		t.Fatalf("deny-tool with qualified name failed: %v", err)
	}

	cfg, _ := config.LoadFrom(configPath)
	srv, _ := cfg.GetServer("filesystem")
	// Should be stored as unqualified "delete_file", not "filesystem.delete_file"
	if srv.IsToolDenied("filesystem.delete_file") {
		t.Error("should not store qualified name verbatim")
	}
	if !srv.IsToolDenied("delete_file") {
		t.Error("expected unqualified 'delete_file' to be denied after normalization")
	}
}

func TestCLI_Server_DenyTool_ServerNotFound(t *testing.T) {
	t.Parallel()
	configPath := setupTestConfig(t)

	_, _, err := runCLI(testBinary, configPath, "server", "deny-tool", "nonexistent", "tool")
	if err == nil {
		t.Fatal("expected error for non-existent server")
	}
}

func TestCLI_Permission_GlobalDenyOverridesAllow(t *testing.T) {
	t.Parallel()
	path := setupTestConfig(t)
	run := func(args ...string) string {
		t.Helper()
		out, stderr, err := runCLI(testBinary, path, args...)
		if err != nil {
			t.Fatalf("%v: %v, %s", args, err, stderr)
		}
		return out
	}
	run("add", "files", "--", "echo")
	run("namespace", "add", "work")
	run("namespace", "assign", "work", "files")
	run("server", "deny-tool", "files", "delete")
	out := run("permission", "set", "work", "files", "delete", "allow")
	if !strings.Contains(out, "globally denied") {
		t.Fatalf("missing override warning: %s", out)
	}
	table := run("permission", "list", "work")
	if !strings.Contains(strings.Join(strings.Fields(table), " "), "files delete allow deny (tool is globally denied") {
		t.Fatalf("expected configured allow and effective deny: %s", table)
	}
	check := func(effective string, global bool) {
		t.Helper()
		var result struct {
			Permissions []struct{ Permission, EffectivePermission, Reason string }
		}
		out := run("permission", "list", "work", "--json")
		if err := json.Unmarshal([]byte(out), &result); err != nil || len(result.Permissions) != 1 {
			t.Fatalf("permissions: %s, %v", out, err)
		}
		p := result.Permissions[0]
		if p.Permission != "allow" || p.EffectivePermission != effective || strings.Contains(p.Reason, "globally denied") != global {
			t.Fatalf("unexpected permission: %+v", p)
		}
	}
	check("deny", true)
	run("server", "allow-tool", "files", "delete")
	check("allow", false)
}

func TestCLI_Permission_FirstMatch(t *testing.T) {
	t.Parallel()
	path := setupTestConfig(t)
	cfg := config.NewConfig()
	cfg.Servers["s"] = config.ServerConfig{Command: "echo"}
	cfg.Namespaces["n"] = config.NamespaceConfig{ServerIDs: []string{"s"}}
	cfg.ToolPermissions = []config.ToolPermission{
		{Namespace: "n", Server: "s", ToolName: "read", Enabled: false},
		{Namespace: "n", Server: "s", ToolName: "read", Enabled: true},
	}
	if err := config.SaveTo(cfg, path); err != nil {
		t.Fatal(err)
	}
	out, stderr, err := runCLI(testBinary, path, "permission", "list", "n", "--json")
	if err != nil {
		t.Fatalf("list: %v, %s", err, stderr)
	}
	var result struct{ Permissions []permissionView }
	if err := json.Unmarshal([]byte(out), &result); err != nil || len(result.Permissions) != 1 ||
		result.Permissions[0].Permission != "deny" || result.Permissions[0].EffectivePermission != "deny" {
		t.Fatalf("expected only the first deny: %s, %v", out, err)
	}
	if _, stderr, err := runCLI(testBinary, path, "permission", "unset", "n", "s", "read"); err != nil {
		t.Fatalf("unset: %v, %s", err, stderr)
	}
	updated, err := config.LoadFrom(path)
	if err != nil || len(updated.ToolPermissions) != 0 {
		t.Fatalf("unset left shadowed rules: %v, %v", updated, err)
	}
}
