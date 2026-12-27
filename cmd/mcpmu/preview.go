package main

import (
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/Bigsy/mcpmu/internal/config"
	"github.com/Bigsy/mcpmu/internal/server"
	"github.com/spf13/cobra"
)

func init() {
	var asJSON bool
	var compress string
	cmd := &cobra.Command{
		Use: "preview <namespace>", Short: "Preview tools, denials and schema costs from the local tool cache",
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			override, err := config.ParseCompressionOverride(compress, cmd.Flags().Changed("compress"))
			if err != nil {
				return err
			}
			cfg, err := loadConfig(configPath)
			if err != nil {
				return err
			}
			cache, err := config.NewToolCache(configPath)
			if err != nil {
				return err
			}
			preview, err := server.PreviewNamespace(cfg, cache, args[0], override)
			if err != nil {
				return err
			}
			if asJSON {
				return json.NewEncoder(cmd.OutOrStdout()).Encode(preview)
			}
			_, err = fmt.Fprint(cmd.OutOrStdout(), previewText(preview))
			return err
		},
	}
	cmd.Flags().BoolVar(&asJSON, "json", false, "Include the client-facing tool definitions in JSON")
	cmd.Flags().StringVar(&compress, "compress", "", "Preview a compression override (off, low, medium, high, max) without saving")
	cmd.ValidArgsFunction = completeNamespaceNames
	registerCompressionCompletion(cmd)
	namespaceCmd.AddCommand(cmd)
}

func previewText(p server.NamespacePreview) string {
	var b strings.Builder
	fmt.Fprintf(&b, "Namespace: %s (cached discovery)\n", displayName(p.Namespace))
	if p.Partial {
		fmt.Fprintln(&b, "Partial preview. Start uncached servers once to discover their tools.")
	}
	fmt.Fprintf(&b, "Servers: %d assigned\n", len(p.Servers))
	for _, srv := range p.Servers {
		state := srv.State
		if srv.DiscoveredAt != nil {
			age := time.Since(*srv.DiscoveredAt)
			when := srv.DiscoveredAt.Local().Format(time.RFC3339)
			state += ", discovered " + when
			if age >= 0 {
				state += fmt.Sprintf(", %s ago", age.Truncate(time.Second))
			}
		} else if state == "cached" {
			state += ", discovery time unknown"
		}
		fmt.Fprintf(&b, "  %s (%s)\n", displayName(srv.Name), state)
	}
	fmt.Fprintf(&b, "Tools: %d available, %d denied\n", len(p.Available), len(p.Denied))
	fmt.Fprintf(&b, "Compression: %s\n", p.Compression)
	fmt.Fprintf(&b, "Estimated schema tokens: %d full, %d exposed\n", p.FullTokens, p.ExposedTokens)
	if p.Compression != "off" {
		fmt.Fprint(&b, "Client tools:")
		for _, tool := range p.Tools {
			fmt.Fprintf(&b, " %s", tool.Name)
		}
		fmt.Fprintln(&b)
	}
	for _, name := range p.Available {
		fmt.Fprintf(&b, "  allow  %s\n", displayName(name))
	}
	for _, tool := range p.Denied {
		fmt.Fprintf(&b, "  deny   %s (%s)\n", displayName(tool.Name), tool.Reason)
	}
	return b.String()
}
