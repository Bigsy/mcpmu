package server

import "github.com/Bigsy/mcpmu/internal/config"

// IsToolAllowed evaluates the active namespace's rules. Global denies apply
// even when there is no active namespace.
func IsToolAllowed(cfg *config.Config, namespaceName, serverName, toolName string) (bool, string) {
	rule := config.ToolRule{GloballyDenied: cfg.Servers[serverName].IsToolDenied(toolName)}
	ns, ok := cfg.GetNamespace(namespaceName)
	if !ok || namespaceName == "" {
		return (config.NamespaceConfig{}).ResolveTool(serverName, rule)
	}
	if !rule.GloballyDenied {
		rule.Enabled, rule.Explicit = cfg.GetToolPermission(namespaceName, serverName, toolName)
	}
	return ns.ResolveTool(serverName, rule)
}
