package main

import (
	"maps"
	"slices"

	"github.com/Bigsy/mcpmu/internal/config"
	"github.com/spf13/cobra"
)

func init() {
	// Server commands
	removeCmd.ValidArgsFunction = completeServerNames
	renameCmd.ValidArgsFunction = completeServerNames

	// MCP commands (only HTTP servers are valid)
	mcpLoginCmd.ValidArgsFunction = completeHTTPServerNames
	mcpLogoutCmd.ValidArgsFunction = completeHTTPServerNames

	// Namespace commands (single arg: namespace name)
	namespaceRemoveCmd.ValidArgsFunction = completeNamespaceNames
	namespaceDefaultCmd.ValidArgsFunction = completeNamespaceNames
	namespaceRenameCmd.ValidArgsFunction = completeNamespaceNames

	// Namespace commands (namespace + server)
	namespaceAssignCmd.ValidArgsFunction = completeNamespaceThenServer
	namespaceUnassignCmd.ValidArgsFunction = completeNamespaceThenServer

	namespaceSetDenyDefaultCmd.ValidArgsFunction = completeNamespaceThen([]string{"true", "false", "deny", "allow"})
	namespaceSetCompressionCmd.ValidArgsFunction = completeNamespaceThen(compressionChoices())

	// Permission commands
	permissionListCmd.ValidArgsFunction = completeNamespaceNames
	permissionSetCmd.ValidArgsFunction = completePermissionSetArgs
	permissionUnsetCmd.ValidArgsFunction = completeNamespaceThenServer
	permissionSetServerDefaultCmd.ValidArgsFunction = completePermissionServerDefaultArgs
	permissionUnsetServerDefaultCmd.ValidArgsFunction = completeNamespaceThenServer
}

// Register only after the command defines its flags. Cobra rejects unknown
// flags, so doing this in completion.go's init silently lost serve completions.
func registerCompressionCompletion(cmd *cobra.Command) {
	cobra.CheckErr(cmd.RegisterFlagCompletionFunc("compress", cobra.FixedCompletions(compressionChoices(), cobra.ShellCompDirectiveNoFileComp)))
}

func compressionChoices() []string {
	choices := []string{"off"}
	for _, level := range config.CompressionLevels {
		choices = append(choices, string(level))
	}
	return choices
}

// loadConfigForCompletion loads config silently for shell completion.
func loadConfigForCompletion(cmd *cobra.Command) *config.Config {
	cfgPath, _ := cmd.Root().PersistentFlags().GetString("config")
	cfg, _ := loadConfig(cfgPath)
	return cfg
}

func serverNames(cmd *cobra.Command) []string {
	cfg := loadConfigForCompletion(cmd)
	if cfg == nil {
		return nil
	}
	return slices.Sorted(maps.Keys(cfg.Servers))
}

func httpServerNames(cmd *cobra.Command) []string {
	cfg := loadConfigForCompletion(cmd)
	if cfg == nil {
		return nil
	}
	var names []string
	for name, srv := range cfg.Servers {
		if srv.IsHTTP() {
			names = append(names, name)
		}
	}
	slices.Sort(names)
	return names
}

func namespaceNames(cmd *cobra.Command) []string {
	cfg := loadConfigForCompletion(cmd)
	if cfg == nil {
		return nil
	}
	return slices.Sorted(maps.Keys(cfg.Namespaces))
}

// completeServerNames completes server names for the first argument.
func completeServerNames(cmd *cobra.Command, args []string, toComplete string) ([]string, cobra.ShellCompDirective) {
	if len(args) != 0 {
		return nil, cobra.ShellCompDirectiveNoFileComp
	}
	return serverNames(cmd), cobra.ShellCompDirectiveNoFileComp
}

// completeHTTPServerNames completes only HTTP server names (for OAuth commands).
func completeHTTPServerNames(cmd *cobra.Command, args []string, toComplete string) ([]string, cobra.ShellCompDirective) {
	if len(args) != 0 {
		return nil, cobra.ShellCompDirectiveNoFileComp
	}
	return httpServerNames(cmd), cobra.ShellCompDirectiveNoFileComp
}

// completeNamespaceNames completes namespace names for the first argument.
func completeNamespaceNames(cmd *cobra.Command, args []string, toComplete string) ([]string, cobra.ShellCompDirective) {
	if len(args) != 0 {
		return nil, cobra.ShellCompDirectiveNoFileComp
	}
	return namespaceNames(cmd), cobra.ShellCompDirectiveNoFileComp
}

// completeNamespaceThenServer completes namespace (arg 0) then server (arg 1).
func completeNamespaceThenServer(cmd *cobra.Command, args []string, toComplete string) ([]string, cobra.ShellCompDirective) {
	switch len(args) {
	case 0:
		return namespaceNames(cmd), cobra.ShellCompDirectiveNoFileComp
	case 1:
		return serverNames(cmd), cobra.ShellCompDirectiveNoFileComp
	default:
		return nil, cobra.ShellCompDirectiveNoFileComp
	}
}

func completeNamespaceThen(choices []string) cobra.CompletionFunc {
	return func(cmd *cobra.Command, args []string, toComplete string) ([]string, cobra.ShellCompDirective) {
		if len(args) == 1 {
			return choices, cobra.ShellCompDirectiveNoFileComp
		}
		return completeNamespaceNames(cmd, args, toComplete)
	}
}

func completePermissionSetArgs(cmd *cobra.Command, args []string, toComplete string) ([]string, cobra.ShellCompDirective) {
	if len(args) == 3 {
		return []string{"allow", "deny"}, cobra.ShellCompDirectiveNoFileComp
	}
	return completeNamespaceThenServer(cmd, args, toComplete)
}

func completePermissionServerDefaultArgs(cmd *cobra.Command, args []string, toComplete string) ([]string, cobra.ShellCompDirective) {
	if len(args) == 2 {
		return []string{"deny", "allow"}, cobra.ShellCompDirectiveNoFileComp
	}
	return completeNamespaceThenServer(cmd, args, toComplete)
}
