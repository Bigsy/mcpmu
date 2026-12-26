package main

import (
	"encoding/json"
	"fmt"
	"slices"
	"time"

	"github.com/Bigsy/mcpmu/internal/config"
	"github.com/spf13/cobra"
)

func init() {
	backup := &cobra.Command{Use: "backup", Short: "Inspect and restore the five previous configurations"}
	var asJSON, yes bool
	list := &cobra.Command{Use: "list", Short: "List saved configurations, newest first", Args: cobra.NoArgs, RunE: func(cmd *cobra.Command, _ []string) error {
		backups, err := config.ListBackups(configPath)
		if err != nil {
			return err
		}
		if asJSON {
			return json.NewEncoder(cmd.OutOrStdout()).Encode(backups)
		}
		if len(backups) == 0 {
			_, _ = fmt.Fprintln(cmd.OutOrStdout(), "No config backups yet.")
			return nil
		}
		_, _ = fmt.Fprintln(cmd.OutOrStdout(), "Backup ID                      Saved")
		for _, b := range backups {
			_, _ = fmt.Fprintf(cmd.OutOrStdout(), "%-30s %s\n", b.ID, b.CreatedAt.Local().Format(time.RFC3339))
		}
		return nil
	}}
	list.Flags().BoolVar(&asJSON, "json", false, "Output backup IDs and timestamps as JSON")
	restore := &cobra.Command{Use: "restore <id|latest>", Short: "Replace the active config with a validated backup", Args: cobra.ExactArgs(1), RunE: func(cmd *cobra.Command, args []string) error {
		backups, err := config.ListBackups(configPath)
		if err != nil {
			return err
		}
		if len(backups) == 0 {
			return fmt.Errorf("no config backups available")
		}
		id := args[0]
		if id == "latest" {
			id = backups[0].ID
		}
		if !slices.ContainsFunc(backups, func(b config.Backup) bool { return b.ID == id }) {
			return fmt.Errorf("backup %q not found", id)
		}
		if !yes {
			ok, err := confirmAction(fmt.Sprintf("Replace the active config with %s? Only a valid current config will be backed up.", id))
			if err != nil || !ok {
				return err
			}
		}
		if err := config.RestoreBackup(configPath, id); err != nil {
			return err
		}
		_, _ = fmt.Fprintf(cmd.OutOrStdout(), "Restored config from %s\n", id)
		return nil
	}}
	restore.Flags().BoolVar(&yes, "yes", false, "Skip confirmation")
	backup.AddCommand(list, restore)
	rootCmd.AddCommand(backup)
}
