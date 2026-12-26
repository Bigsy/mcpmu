package config

import (
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/Bigsy/mcpmu/internal/flock"
)

const (
	configDir  = ".config/mcpmu"
	configFile = "config.json"
)

// ConfigPath returns the full path to the config file.
func ConfigPath() (string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", fmt.Errorf("get home dir: %w", err)
	}
	return filepath.Join(home, configDir, configFile), nil
}

// Load reads the configuration from the default path.
// Returns a new empty config if the file doesn't exist.
func Load() (*Config, error) {
	path, err := ConfigPath()
	if err != nil {
		return nil, err
	}
	return LoadFrom(path)
}

// LoadFrom reads the configuration from a specific path.
// Returns a new empty config if the file doesn't exist.
func LoadFrom(path string) (*Config, error) {
	// Expand ~ in path
	if strings.HasPrefix(path, "~/") {
		home, err := os.UserHomeDir()
		if err != nil {
			return nil, fmt.Errorf("get home dir: %w", err)
		}
		path = filepath.Join(home, path[2:])
	}

	data, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return NewConfig(), nil
		}
		return nil, fmt.Errorf("read config: %w", err)
	}

	return decodeConfig(data)
}

func decodeConfig(data []byte) (*Config, error) {
	var cfg Config
	if err := json.Unmarshal(data, &cfg); err != nil {
		return nil, fmt.Errorf("parse config: %w", err)
	}

	cfg.normalizeLoaded()

	// Validate all servers
	if err := cfg.Validate(); err != nil {
		return nil, fmt.Errorf("invalid config: %w", err)
	}

	return &cfg, nil
}

// Save writes the configuration to the default path atomically.
func Save(cfg *Config) error {
	path, err := ConfigPath()
	if err != nil {
		return err
	}
	return SaveTo(cfg, path)
}

// ResolvePath expands a leading ~ and resolves symlinks best-effort, the
// same way SaveTo prepares the config path. Anything deriving companion
// files from a data path (e.g. a lock file) must go through this so every
// process — however it spelled the path — lands on the same name.
func ResolvePath(path string) (string, error) {
	if strings.HasPrefix(path, "~/") {
		home, err := os.UserHomeDir()
		if err != nil {
			return "", fmt.Errorf("get home dir: %w", err)
		}
		path = filepath.Join(home, path[2:])
	}
	if resolved, err := filepath.EvalSymlinks(path); err == nil {
		path = resolved
	}
	return path, nil
}

// SaveTo writes the configuration to a specific path atomically.
// Uses a temp file + rename pattern for atomic writes.
func SaveTo(cfg *Config, path string) error {
	path, err := ResolvePath(path)
	if err != nil {
		return err
	}

	// Ensure config directory exists
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0700); err != nil {
		return fmt.Errorf("create config dir: %w", err)
	}

	// Update timestamp
	cfg.LastModified = time.Now()

	// Marshal with indentation for readability
	data, err := json.MarshalIndent(cfg, "", "  ")
	if err != nil {
		return fmt.Errorf("marshal config: %w", err)
	}

	// Install atomically (temp file + fsync + rename). Callers that need the
	// whole read-modify-write cycle protected — e.g. the web UI's
	// mutateConfig — hold flock.WithLock around reload and save; a lock held
	// only here would fix torn files but still lose concurrent updates.
	if err := flock.WriteAtomic(path, data); err != nil {
		return fmt.Errorf("write config: %w", err)
	}

	return nil
}

// ReservedServerName is the one server name that cannot be used, because the
// serve-mode aggregator gives it a different meaning.
//
// Tools are exposed to clients as "<server>.<tool>", and anything under the
// "mcpmu." prefix is claimed by the built-in manager tools. A server called
// mcpmu therefore lands in a state with no way out: its tools are listed, they
// skip the permission filter that would let a deny rule hide them, and calling
// one resolves to a manager tool that does not exist, so it always fails with
// "tool not found".
const ReservedServerName = "mcpmu"

// ValidateName checks if a server or namespace name is valid.
// Names cannot be empty or contain '.' or ':'.
func ValidateName(name string) error {
	if name == "" {
		return errors.New("name cannot be empty")
	}
	if strings.Contains(name, ".") {
		return errors.New("name cannot contain '.'")
	}
	if strings.Contains(name, ":") {
		return errors.New("name cannot contain ':'")
	}
	return nil
}

// ValidateServerName checks a server name. Server names have one restriction
// beyond ValidateName's: ReservedServerName is not allowed. Namespace names are
// unaffected — they never appear in a qualified tool name — so they keep using
// ValidateName.
func ValidateServerName(name string) error {
	if err := ValidateName(name); err != nil {
		return err
	}
	if name == ReservedServerName {
		return fmt.Errorf("name %q is reserved for mcpmu's own manager tools", ReservedServerName)
	}
	return nil
}

// ReservedNameConflicts reports server names in this config that
// ValidateServerName would now reject. Configs written before the name was
// reserved, or edited by hand, can still contain one; loading deliberately does
// not fail on it, since refusing the whole file would take every other server
// down with it.
func (c *Config) ReservedNameConflicts() []string {
	var conflicts []string
	for name := range c.Servers {
		if ValidateServerName(name) != nil {
			conflicts = append(conflicts, name)
		}
	}
	slices.Sort(conflicts)
	return conflicts
}

// AddServer adds a new server to the config with the given name.
// Returns an error if a server with that name already exists or if the config is invalid.
func (c *Config) AddServer(name string, srv ServerConfig) error {
	// Validate name
	if err := ValidateServerName(name); err != nil {
		return Errorf(ErrInvalidInput, "invalid name: %w", err)
	}

	// Validate server config
	if err := srv.Validate(); err != nil {
		return Errorf(ErrInvalidInput, "invalid server config: %w", err)
	}

	// Check for duplicate name
	if _, exists := c.Servers[name]; exists {
		return Errorf(ErrAlreadyExists, "server %q already exists", name)
	}

	c.Servers[name] = srv
	return nil
}

// UpdateServer updates an existing server configuration.
func (c *Config) UpdateServer(name string, srv ServerConfig) error {
	if _, exists := c.Servers[name]; !exists {
		return Errorf(ErrNotFound, "server %q not found", name)
	}

	// Validate server config
	if err := srv.Validate(); err != nil {
		return Errorf(ErrInvalidInput, "invalid server config: %w", err)
	}

	if toolSetChanged(c.Servers[name], srv) {
		c.noteToolCacheDelete(name)
	}
	c.Servers[name] = srv
	return nil
}

// DeleteServer removes a server from the config by name.
// Also cleans up namespace references and tool permissions.
func (c *Config) DeleteServer(name string) error {
	if _, exists := c.Servers[name]; !exists {
		return Errorf(ErrNotFound, "server %q not found", name)
	}
	delete(c.Servers, name)
	c.noteToolCacheDelete(name)

	// Clean up namespace references and server defaults
	for nsName, ns := range c.Namespaces {
		ns.ServerIDs = slices.DeleteFunc(slices.Clone(ns.ServerIDs), func(item string) bool { return item == name })
		if ns.ServerDefaults != nil {
			delete(ns.ServerDefaults, name)
			if len(ns.ServerDefaults) == 0 {
				ns.ServerDefaults = nil
			}
		}
		c.Namespaces[nsName] = ns
	}

	// Clean up tool permissions
	filtered := make([]ToolPermission, 0, len(c.ToolPermissions))
	for _, tp := range c.ToolPermissions {
		if tp.Server != name {
			filtered = append(filtered, tp)
		}
	}
	c.ToolPermissions = filtered

	return nil
}

// RenameServer renames a server, updating all references atomically.
func (c *Config) RenameServer(oldName, newName string) error {
	srv, exists := c.Servers[oldName]
	if !exists {
		return Errorf(ErrNotFound, "server %q not found", oldName)
	}
	if _, exists := c.Servers[newName]; exists {
		return Errorf(ErrAlreadyExists, "server %q already exists", newName)
	}
	if err := ValidateServerName(newName); err != nil {
		return Errorf(ErrInvalidInput, "invalid name: %w", err)
	}

	// Move in servers map
	delete(c.Servers, oldName)
	c.Servers[newName] = srv
	c.noteToolCacheRename(oldName, newName)

	// Update namespace references and server defaults
	for nsName, ns := range c.Namespaces {
		for i, sid := range ns.ServerIDs {
			if sid == oldName {
				ns.ServerIDs[i] = newName
			}
		}
		if ns.ServerDefaults != nil {
			if val, ok := ns.ServerDefaults[oldName]; ok {
				delete(ns.ServerDefaults, oldName)
				ns.ServerDefaults[newName] = val
			}
		}
		c.Namespaces[nsName] = ns
	}

	// Update tool permissions
	for i, tp := range c.ToolPermissions {
		if tp.Server == oldName {
			c.ToolPermissions[i].Server = newName
		}
	}

	return nil
}

// AddNamespace adds a new namespace to the config with the given name.
// Returns an error if a namespace with that name already exists.
func (c *Config) AddNamespace(name string, ns NamespaceConfig) error {
	// Validate name
	if err := ValidateName(name); err != nil {
		return Errorf(ErrInvalidInput, "invalid name: %w", err)
	}

	// Check for duplicate name
	if _, exists := c.Namespaces[name]; exists {
		return Errorf(ErrAlreadyExists, "namespace %q already exists", name)
	}

	// Canonicalize, then validate the namespace config
	ns.Compression = NormalizeCompressionLevel(ns.Compression)
	if err := ns.Validate(); err != nil {
		return Errorf(ErrInvalidInput, "%w", err)
	}

	// Initialize ServerIDs if nil
	if ns.ServerIDs == nil {
		ns.ServerIDs = []string{}
	}

	c.Namespaces[name] = ns
	return nil
}

// UpdateNamespace updates an existing namespace configuration.
func (c *Config) UpdateNamespace(name string, ns NamespaceConfig) error {
	if _, exists := c.Namespaces[name]; !exists {
		return Errorf(ErrNotFound, "namespace %q not found", name)
	}
	ns.Compression = NormalizeCompressionLevel(ns.Compression)
	if err := ns.Validate(); err != nil {
		return Errorf(ErrInvalidInput, "%w", err)
	}
	c.Namespaces[name] = ns
	return nil
}

// DeleteNamespace removes a namespace by name.
// Also cleans up tool permissions and default namespace reference.
func (c *Config) DeleteNamespace(name string) error {
	if _, exists := c.Namespaces[name]; !exists {
		return Errorf(ErrNotFound, "namespace %q not found", name)
	}

	delete(c.Namespaces, name)

	// Clean up tool permissions
	filtered := make([]ToolPermission, 0, len(c.ToolPermissions))
	for _, tp := range c.ToolPermissions {
		if tp.Namespace != name {
			filtered = append(filtered, tp)
		}
	}
	c.ToolPermissions = filtered

	// Clear default namespace if it was this one
	if c.DefaultNamespace == name {
		c.DefaultNamespace = ""
	}

	return nil
}

// RenameNamespace renames a namespace, updating all references atomically.
func (c *Config) RenameNamespace(oldName, newName string) error {
	ns, exists := c.Namespaces[oldName]
	if !exists {
		return Errorf(ErrNotFound, "namespace %q not found", oldName)
	}
	if _, exists := c.Namespaces[newName]; exists {
		return Errorf(ErrAlreadyExists, "namespace %q already exists", newName)
	}
	if err := ValidateName(newName); err != nil {
		return Errorf(ErrInvalidInput, "invalid name: %w", err)
	}

	// Move in namespaces map
	delete(c.Namespaces, oldName)
	c.Namespaces[newName] = ns

	// Update default namespace reference
	if c.DefaultNamespace == oldName {
		c.DefaultNamespace = newName
	}

	// Update tool permissions
	for i, tp := range c.ToolPermissions {
		if tp.Namespace == oldName {
			c.ToolPermissions[i].Namespace = newName
		}
	}

	return nil
}

// DuplicateNamespace deep-copies a namespace and its tool permissions under a new name.
func (c *Config) DuplicateNamespace(oldName, newName string) error {
	ns, exists := c.Namespaces[oldName]
	if !exists {
		return Errorf(ErrNotFound, "namespace %q not found", oldName)
	}
	if err := ValidateName(newName); err != nil {
		return Errorf(ErrInvalidInput, "invalid name: %w", err)
	}
	if _, exists := c.Namespaces[newName]; exists {
		return Errorf(ErrAlreadyExists, "namespace %q already exists", newName)
	}

	// Deep copy the namespace config: struct copy carries every scalar field
	// (so a newly added one cannot be silently dropped here), then re-clone
	// the reference fields.
	newNS := ns
	newNS.ServerIDs = append([]string{}, ns.ServerIDs...)
	newNS.ServerDefaults = nil
	if len(ns.ServerDefaults) > 0 {
		newNS.ServerDefaults = make(map[string]bool, len(ns.ServerDefaults))
		maps.Copy(newNS.ServerDefaults, ns.ServerDefaults)
	}
	c.Namespaces[newName] = newNS

	// Copy tool permissions
	for _, tp := range c.ToolPermissions {
		if tp.Namespace == oldName {
			c.ToolPermissions = append(c.ToolPermissions, ToolPermission{
				Namespace: newName,
				Server:    tp.Server,
				ToolName:  tp.ToolName,
				Enabled:   tp.Enabled,
			})
		}
	}

	return nil
}

// AssignServerToNamespace adds a server to a namespace's server list.
func (c *Config) AssignServerToNamespace(namespaceName, serverName string) error {
	ns, exists := c.Namespaces[namespaceName]
	if !exists {
		return Errorf(ErrNotFound, "namespace %q not found", namespaceName)
	}

	// Check server exists
	if _, ok := c.GetServer(serverName); !ok {
		return Errorf(ErrNotFound, "server %q not found", serverName)
	}

	// Check if already assigned
	if slices.Contains(ns.ServerIDs, serverName) {
		return nil // Already assigned, no-op
	}

	ns.ServerIDs = append(ns.ServerIDs, serverName)
	c.Namespaces[namespaceName] = ns
	return nil
}

// UnassignServerFromNamespace removes a server from a namespace's server list.
// Also removes any per-server default for the unassigned server.
func (c *Config) UnassignServerFromNamespace(namespaceName, serverName string) error {
	ns, exists := c.Namespaces[namespaceName]
	if !exists {
		return Errorf(ErrNotFound, "namespace %q not found", namespaceName)
	}

	ns.ServerIDs = slices.DeleteFunc(slices.Clone(ns.ServerIDs), func(item string) bool { return item == serverName })
	if ns.ServerDefaults != nil {
		delete(ns.ServerDefaults, serverName)
		if len(ns.ServerDefaults) == 0 {
			ns.ServerDefaults = nil
		}
	}
	c.Namespaces[namespaceName] = ns
	return nil
}

// SetToolPermission sets a permission for a tool in a namespace.
// If a permission already exists, it is updated.
func (c *Config) SetToolPermission(namespaceName, serverName, toolName string, enabled bool) error {
	if err := c.validatePermission(namespaceName, serverName, toolName); err != nil {
		return err
	}

	// Check if permission already exists
	for i := range c.ToolPermissions {
		tp := &c.ToolPermissions[i]
		if tp.Namespace == namespaceName && tp.Server == serverName && tp.ToolName == toolName {
			tp.Enabled = enabled
			return nil
		}
	}

	// Add new permission
	c.ToolPermissions = append(c.ToolPermissions, ToolPermission{
		Namespace: namespaceName,
		Server:    serverName,
		ToolName:  toolName,
		Enabled:   enabled,
	})
	return nil
}

// UnsetToolPermission removes a permission for a tool, reverting to namespace default.
func (c *Config) UnsetToolPermission(namespaceName, serverName, toolName string) error {
	// Clearing an override must not reveal a shadowed duplicate.
	c.ToolPermissions = slices.DeleteFunc(c.ToolPermissions, func(tp ToolPermission) bool {
		return tp.Namespace == namespaceName && tp.Server == serverName && tp.ToolName == toolName
	})
	return nil
}

// GetToolPermission returns the explicit permission for a tool, if any.
// Returns (permission, found).
func (c *Config) GetToolPermission(namespaceName, serverName, toolName string) (bool, bool) {
	for _, tp := range c.ToolPermissions {
		if tp.Namespace == namespaceName && tp.Server == serverName && tp.ToolName == toolName {
			return tp.Enabled, true
		}
	}
	return false, false
}

// SetServerDefault sets a per-server deny-default override within a namespace.
// If denyByDefault is true, unconfigured tools from this server are denied.
func (c *Config) SetServerDefault(namespaceName, serverName string, denyByDefault bool) error {
	ns, exists := c.Namespaces[namespaceName]
	if !exists {
		return Errorf(ErrNotFound, "namespace %q not found", namespaceName)
	}

	if _, ok := c.GetServer(serverName); !ok {
		return Errorf(ErrNotFound, "server %q not found", serverName)
	}

	if ns.ServerDefaults == nil {
		ns.ServerDefaults = make(map[string]bool)
	}
	ns.ServerDefaults[serverName] = denyByDefault
	c.Namespaces[namespaceName] = ns
	return nil
}

// GetServerDefault returns the per-server deny-default override.
// Returns (denyByDefault, found).
func (c *Config) GetServerDefault(namespaceName, serverName string) (bool, bool) {
	ns, exists := c.Namespaces[namespaceName]
	if !exists {
		return false, false
	}
	if ns.ServerDefaults == nil {
		return false, false
	}
	val, found := ns.ServerDefaults[serverName]
	return val, found
}

// UnsetServerDefault removes a per-server deny-default override.
func (c *Config) UnsetServerDefault(namespaceName, serverName string) error {
	ns, exists := c.Namespaces[namespaceName]
	if !exists {
		return Errorf(ErrNotFound, "namespace %q not found", namespaceName)
	}

	if ns.ServerDefaults != nil {
		delete(ns.ServerDefaults, serverName)
		if len(ns.ServerDefaults) == 0 {
			ns.ServerDefaults = nil
		}
		c.Namespaces[namespaceName] = ns
	}
	return nil
}

// DenyTool adds a tool to a server's global deny list (idempotent).
func (c *Config) DenyTool(serverName, toolName string) error {
	srv, exists := c.Servers[serverName]
	if !exists {
		return Errorf(ErrNotFound, "server %q not found", serverName)
	}
	if srv.IsToolDenied(toolName) {
		return nil // Already denied, no-op
	}
	srv.DeniedTools = append(srv.DeniedTools, toolName)
	slices.Sort(srv.DeniedTools)
	c.Servers[serverName] = srv
	return nil
}

// AllowTool removes a tool from a server's global deny list (no-op if not denied).
func (c *Config) AllowTool(serverName, toolName string) error {
	srv, exists := c.Servers[serverName]
	if !exists {
		return Errorf(ErrNotFound, "server %q not found", serverName)
	}
	srv.DeniedTools = slices.DeleteFunc(slices.Clone(srv.DeniedTools), func(item string) bool { return item == toolName })
	if len(srv.DeniedTools) == 0 {
		srv.DeniedTools = nil
	}
	c.Servers[serverName] = srv
	return nil
}

// GetDeniedTools returns a sorted copy of a server's global deny list.
func (c *Config) GetDeniedTools(serverName string) ([]string, error) {
	srv, exists := c.Servers[serverName]
	if !exists {
		return nil, Errorf(ErrNotFound, "server %q not found", serverName)
	}
	result := append([]string{}, srv.DeniedTools...)
	slices.Sort(result)
	return result, nil
}

// GetToolPermissionsForNamespace returns all tool permissions for a namespace.
func (c *Config) GetToolPermissionsForNamespace(namespaceName string) []ToolPermission {
	result := []ToolPermission{}
	for _, tp := range c.ToolPermissions {
		if tp.Namespace == namespaceName {
			result = append(result, tp)
		}
	}
	return result
}

// normalizeLoaded initializes maps and tolerantly canonicalizes imported or loaded values.
func (c *Config) normalizeLoaded() {
	// Initialize maps if nil (for older configs)
	if c.Servers == nil {
		c.Servers = make(map[string]ServerConfig)
	}
	if c.Namespaces == nil {
		c.Namespaces = make(map[string]NamespaceConfig)
	}

	// Canonicalize hand-edited compression values ("OFF", " medium ") so every
	// display and edit surface can compare them literally — the same load-time
	// migration spirit as ServerConfig's legacy OAuth fields. Unknown levels
	// are kept as typed (visible in list/detail views) and degrade to off in
	// serve mode; they deliberately do not fail the load (see Config.Validate).
	for name, ns := range c.Namespaces {
		if normalized := NormalizeCompressionLevel(ns.Compression); normalized != ns.Compression {
			ns.Compression = normalized
			c.Namespaces[name] = ns
		}
	}
}
