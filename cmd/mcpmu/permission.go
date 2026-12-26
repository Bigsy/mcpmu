package main

import (
	"encoding/json"
	"fmt"
	"sort"
	"strings"

	"github.com/Bigsy/mcpmu/internal/config"
	"github.com/Bigsy/mcpmu/internal/server"
	"github.com/spf13/cobra"
)

var permissionCmd = &cobra.Command{
	Use:   "permission",
	Short: "Manage tool permissions",
	Long: `Manage tool permissions within namespaces.

Tool permissions control which tools can be called when using a namespace.
Permissions are specified per namespace, per server, per tool.

Examples:
  mcpmu permission set production api-server create_user deny
  mcpmu permission list production
  mcpmu permission unset production api-server create_user`,
}

func init() {
	rootCmd.AddCommand(permissionCmd)

	// Add subcommands
	permissionCmd.AddCommand(permissionSetCmd)
	permissionCmd.AddCommand(permissionUnsetCmd)
	permissionCmd.AddCommand(permissionListCmd)
	permissionCmd.AddCommand(permissionSetServerDefaultCmd)
	permissionCmd.AddCommand(permissionUnsetServerDefaultCmd)
}

// ============================================================================
// permission set
// ============================================================================

var permissionSetCmd = &cobra.Command{
	Use:   "set <namespace> <server> <tool> <allow|deny>",
	Short: "Set a tool permission",
	Long: `Set an explicit permission for a tool within a namespace.

The namespace and server are specified by name.
The tool name should be unqualified (e.g., "read_file").
Qualified names like "<server-id>.read_file" are accepted for convenience.
Tool names that include dots are allowed (e.g., "fs.read_file").

Examples:
  mcpmu permission set production api-server create_user deny
  mcpmu permission set development filesystem read_file allow`,
	Args: cobra.ExactArgs(4),
	RunE: runPermissionSet,
}

func init() {
}

func runPermissionSet(cmd *cobra.Command, args []string) error {
	namespaceName := args[0]
	serverName := args[1]
	toolNameRaw := strings.TrimSpace(args[2])
	// "allow"/true enables the tool.
	enabled, err := parseBool(args[3])
	if err != nil {
		return err
	}

	toolName := normalizeToolName(toolNameRaw, serverName)
	var override string

	if err := mutateConfig(configPath, func(cfg *config.Config) error {
		// Lookup namespace by name
		if err := requireNamespace(cfg, namespaceName); err != nil {
			return err
		}

		// Lookup server by name
		if err := requireServer(cfg, serverName); err != nil {
			return err
		}

		if err := cfg.SetToolPermission(namespaceName, serverName, toolName, enabled); err != nil {
			return err
		}
		if enabled {
			_, override = server.IsToolAllowed(cfg, namespaceName, serverName, toolName)
		}

		return nil
	}); err != nil {
		return err
	}

	if override != "" {
		fmt.Printf("Saved allow rule for %s.%s in namespace %q. The tool remains denied (%s).\n", serverName, toolName, namespaceName, override)
		return nil
	}
	permission := "allowed"
	if !enabled {
		permission = "denied"
	}
	fmt.Printf("Set %s.%s to %s in namespace %q\n", serverName, toolName, permission, namespaceName)
	return nil
}

// ============================================================================
// permission unset
// ============================================================================

var permissionUnsetCmd = &cobra.Command{
	Use:   "unset <namespace> <server> <tool>",
	Short: "Remove a tool permission",
	Long: `Remove an explicit permission for a tool, reverting to namespace default.

The namespace and server are specified by name.
The tool name should be unqualified (e.g., "read_file").
Qualified names like "<server-id>.read_file" are accepted for convenience.
Tool names that include dots are allowed (e.g., "fs.read_file").

Examples:
  mcpmu permission unset production api-server create_user`,
	Args: cobra.ExactArgs(3),
	RunE: runPermissionUnset,
}

func init() {
}

func runPermissionUnset(cmd *cobra.Command, args []string) error {
	namespaceName := args[0]
	serverName := args[1]
	toolNameRaw := strings.TrimSpace(args[2])

	toolName := normalizeToolName(toolNameRaw, serverName)

	if err := mutateConfig(configPath, func(cfg *config.Config) error {
		// Lookup namespace by name
		if err := requireNamespace(cfg, namespaceName); err != nil {
			return err
		}

		// Lookup server by name
		if err := requireServer(cfg, serverName); err != nil {
			return err
		}

		if err := cfg.UnsetToolPermission(namespaceName, serverName, toolName); err != nil {
			return err
		}

		return nil
	}); err != nil {
		return err
	}

	fmt.Printf("Removed permission for %s.%s in namespace %q\n", serverName, toolName, namespaceName)
	return nil
}

// ============================================================================
// permission list
// ============================================================================

var (
	permissionListJSON bool
)

var permissionListCmd = &cobra.Command{
	Use:   "list <namespace>",
	Short: "List tool permissions for a namespace",
	Long: `Show namespace rules and their effective permissions after global denies.

By default, outputs a human-readable table. Use --json for machine-readable output.

Examples:
  mcpmu permission list production
  mcpmu permission list production --json`,
	Args: cobra.ExactArgs(1),
	RunE: runPermissionList,
}

func init() {
	permissionListCmd.Flags().BoolVar(&permissionListJSON, "json", false, "Output as JSON")
}

func runPermissionList(cmd *cobra.Command, args []string) error {
	namespaceName := args[0]

	cfg, err := loadConfig(configPath)
	if err != nil {
		return err
	}

	// Lookup namespace by name
	ns, ok := cfg.GetNamespace(namespaceName)
	if !ok {
		return fmt.Errorf("namespace %q not found", namespaceName)
	}

	permissions := cfg.GetToolPermissionsForNamespace(namespaceName)

	// Sort by server, then tool
	sort.Slice(permissions, func(i, j int) bool {
		if permissions[i].Server != permissions[j].Server {
			return permissions[i].Server < permissions[j].Server
		}
		return permissions[i].ToolName < permissions[j].ToolName
	})

	views := make([]permissionView, 0, len(permissions))
	for _, p := range permissions {
		allowed, reason := server.IsToolAllowed(cfg, namespaceName, p.Server, p.ToolName)
		views = append(views, permissionView{
			Server: p.Server, Tool: p.ToolName, Permission: permissionLabel(p.Enabled),
			EffectivePermission: permissionLabel(allowed), Reason: reason,
		})
	}
	if permissionListJSON {
		return outputPermissionsJSON(namespaceName, &ns, views)
	}
	return outputPermissionsTable(namespaceName, &ns, views)
}

type permissionView struct {
	Server              string `json:"server"`
	Tool                string `json:"tool"`
	Permission          string `json:"permission"` // configured namespace rule, retained for existing clients
	EffectivePermission string `json:"effectivePermission"`
	Reason              string `json:"reason,omitempty"`
}

func permissionLabel(allowed bool) string {
	if allowed {
		return "allow"
	}
	return "deny"
}

func outputPermissionsJSON(namespaceName string, ns *config.NamespaceConfig, permissions []permissionView) error {
	type resultView struct {
		Namespace      string            `json:"namespace"`
		DenyByDefault  bool              `json:"denyByDefault"`
		ServerDefaults map[string]string `json:"serverDefaults,omitempty"`
		Permissions    []permissionView  `json:"permissions"`
	}

	var serverDefaults map[string]string
	if len(ns.ServerDefaults) > 0 {
		serverDefaults = make(map[string]string, len(ns.ServerDefaults))
		for srv, deny := range ns.ServerDefaults {
			if deny {
				serverDefaults[srv] = "deny"
			} else {
				serverDefaults[srv] = "allow"
			}
		}
	}

	result := resultView{
		Namespace:      namespaceName,
		DenyByDefault:  ns.DenyByDefault,
		ServerDefaults: serverDefaults,
		Permissions:    permissions,
	}

	data, err := json.MarshalIndent(result, "", "  ")
	if err != nil {
		return err
	}
	fmt.Println(string(data))
	return nil
}

func outputPermissionsTable(namespaceName string, ns *config.NamespaceConfig, permissions []permissionView) error {
	// Print namespace info
	denyDefault := "no"
	if ns.DenyByDefault {
		denyDefault = "yes"
	}
	fmt.Printf("Namespace: %s (deny-by-default: %s)\n\n", namespaceName, denyDefault)

	// Print server defaults if any
	if len(ns.ServerDefaults) > 0 {
		fmt.Println("Server defaults:")
		// Sort by server name for stable output
		serverNames := make([]string, 0, len(ns.ServerDefaults))
		for srv := range ns.ServerDefaults {
			serverNames = append(serverNames, srv)
		}
		sort.Strings(serverNames)
		for _, srv := range serverNames {
			policy := "allow"
			if ns.ServerDefaults[srv] {
				policy = "deny"
			}
			fmt.Printf("  %s: %s by default\n", srv, policy)
		}
		fmt.Println()
	}

	if len(permissions) == 0 {
		fmt.Println("No explicit permissions configured")
		return nil
	}

	// Calculate column widths
	serverWidth := 6
	toolWidth := 4

	for _, p := range permissions {
		if len(p.Server) > serverWidth {
			serverWidth = len(p.Server)
		}
		if len(p.Tool) > toolWidth {
			toolWidth = len(p.Tool)
		}
	}

	fmt.Printf("%-*s  %-*s  %-10s  %s\n", serverWidth, "SERVER", toolWidth, "TOOL", "CONFIGURED", "EFFECTIVE")
	for _, p := range permissions {
		effective := p.EffectivePermission
		if p.Reason != "" {
			effective += " (" + p.Reason + ")"
		}
		fmt.Printf("%-*s  %-*s  %-10s  %s\n", serverWidth, p.Server, toolWidth, p.Tool, p.Permission, effective)
	}
	return nil
}

// ============================================================================
// permission set-server-default
// ============================================================================

var permissionSetServerDefaultCmd = &cobra.Command{
	Use:   "set-server-default <namespace> <server> <deny|allow>",
	Short: "Set per-server default policy in a namespace",
	Long: `Set a per-server deny-default override within a namespace.

When set, this overrides the namespace's deny-by-default setting for tools
from the specified server. Explicit tool permissions still take priority.

Resolution order: global deny > explicit tool permission > server default > namespace default > allow

Examples:
  mcpmu permission set-server-default work grafana deny
  mcpmu permission set-server-default work filesystem allow`,
	Args: cobra.ExactArgs(3),
	RunE: runPermissionSetServerDefault,
}

func init() {
}

func runPermissionSetServerDefault(cmd *cobra.Command, args []string) error {
	namespaceName := args[0]
	serverName := args[1]
	// The value is a policy, as for `permission set`: "allow"/true permits
	// tools from this server by default, "deny"/false blocks them.
	allow, err := parseBool(args[2])
	if err != nil {
		return err
	}
	denyByDefault := !allow

	if err := mutateConfig(configPath, func(cfg *config.Config) error {
		if err := cfg.SetServerDefault(namespaceName, serverName, denyByDefault); err != nil {
			return err
		}

		return nil
	}); err != nil {
		return err
	}

	policy := "allow"
	if denyByDefault {
		policy = "deny"
	}
	fmt.Printf("Set server default for %s in namespace %q to %s\n", serverName, namespaceName, policy)
	return nil
}

// ============================================================================
// permission unset-server-default
// ============================================================================

var permissionUnsetServerDefaultCmd = &cobra.Command{
	Use:   "unset-server-default <namespace> <server>",
	Short: "Remove per-server default policy",
	Long: `Remove a per-server deny-default override, reverting to the namespace default.

Examples:
  mcpmu permission unset-server-default work grafana`,
	Args: cobra.ExactArgs(2),
	RunE: runPermissionUnsetServerDefault,
}

func init() {
}

func runPermissionUnsetServerDefault(cmd *cobra.Command, args []string) error {
	namespaceName := args[0]
	serverName := args[1]

	if err := mutateConfig(configPath, func(cfg *config.Config) error {
		if err := requireNamespace(cfg, namespaceName); err != nil {
			return err
		}

		if err := requireServer(cfg, serverName); err != nil {
			return err
		}

		if err := cfg.UnsetServerDefault(namespaceName, serverName); err != nil {
			return err
		}

		return nil
	}); err != nil {
		return err
	}

	fmt.Printf("Removed server default for %s in namespace %q\n", serverName, namespaceName)
	return nil
}

// normalizeToolName strips a qualified server prefix when it matches the
// selected server. This allows users to paste tools/list output (serverName.tool)
// while preserving legitimate tool names that include dots.
func normalizeToolName(toolName, serverName string) string {
	toolName = strings.TrimSpace(toolName)
	if toolName == "" {
		return toolName
	}

	parts := strings.SplitN(toolName, ".", 2)
	if len(parts) != 2 {
		return toolName
	}

	prefix := parts[0]
	if serverName != "" && prefix == serverName {
		return parts[1]
	}

	return toolName
}
