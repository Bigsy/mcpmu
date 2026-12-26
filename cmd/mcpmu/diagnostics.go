package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/signal"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"text/tabwriter"
	"time"

	"github.com/Bigsy/mcpmu/internal/config"
	"github.com/Bigsy/mcpmu/internal/daemon"
	"github.com/Bigsy/mcpmu/internal/process"
	"github.com/charmbracelet/x/term"
	"github.com/spf13/cobra"
)

type diagnosticCheck struct {
	Server string `json:"server,omitempty"`
	Kind   string `json:"kind"`
	Name   string `json:"name,omitempty"`
	OK     bool   `json:"ok"`
}

// diagnosticClientFeatures lists the client features one server opted in to
// and how its requests can be routed: a private (shared: false) instance has
// one owning session, a shared one relies on weaker evidence.
type diagnosticClientFeatures struct {
	Server   string   `json:"server"`
	Features []string `json:"features"`
	Shared   bool     `json:"shared"`
	// Roots are the server's configured roots, answered by mcpmu.
	Roots []string `json:"roots,omitempty"`
}

type diagnosticReport struct {
	ConfigPath      string                 `json:"configPath"`
	DefaultsUsed    bool                   `json:"defaultsUsed"`
	ConfigValid     bool                   `json:"configValid"`
	Scope           string                 `json:"scope"`
	DaemonEnabled   *bool                  `json:"daemonEnabled"`
	DaemonState     string                 `json:"daemonState"`
	BuildCompatible *bool                  `json:"buildCompatible,omitempty"`
	Daemon          *daemon.StatusResponse `json:"daemon,omitempty"`
	Checks          []diagnosticCheck      `json:"checks"`
	// ClientFeatures lists servers opted in to relayed client features.
	ClientFeatures []diagnosticClientFeatures `json:"clientFeatures,omitempty"`
}

func init() {
	for _, kind := range []string{"status", "doctor"} {
		doctor := kind == "doctor"
		cmd := &cobra.Command{Use: kind, Short: "Show config and shared daemon status (read-only)", Args: cobra.NoArgs}
		var watch, asJSON bool
		if doctor {
			cmd.Short = "Check local configuration and prerequisites (read-only)"
		} else {
			cmd.Flags().BoolVar(&watch, "watch", false, "Refresh every two seconds until interrupted (newline-delimited JSON with --json)")
		}
		cmd.Flags().BoolVar(&asJSON, "json", false, "Output diagnostics as JSON")
		cmd.RunE = func(cmd *cobra.Command, _ []string) error {
			ctx := cmd.Context()
			if watch {
				var stop context.CancelFunc
				ctx, stop = signal.NotifyContext(ctx, os.Interrupt, syscall.SIGTERM)
				defer stop()
			}
			return runDiagnostics(ctx, cmd.OutOrStdout(), doctor, asJSON, watch, 2*time.Second)
		}
		rootCmd.AddCommand(cmd)
	}
}

func runDiagnostics(ctx context.Context, out io.Writer, doctor, asJSON, watch bool, interval time.Duration) error {
	file, ok := out.(*os.File)
	interactive := watch && !asJSON && ok && term.IsTerminal(file.Fd())
	for {
		report, err := collectDiagnostics(ctx, doctor)
		if ctx.Err() != nil {
			return nil
		}
		if asJSON {
			if e := json.NewEncoder(out).Encode(report); e != nil {
				return e
			}
		} else {
			var buf strings.Builder
			if interactive {
				buf.WriteString("\033[H\033[2J")
			}
			if watch {
				fmt.Fprintf(&buf, "mcpmu status   %s   Ctrl+C to stop\n", time.Now().Format(time.RFC3339))
			}
			report.writeText(&buf)
			if watch && err != nil {
				fmt.Fprintln(&buf, err)
			}
			if _, e := io.WriteString(out, buf.String()); e != nil {
				return e
			}
		}
		if !watch {
			return err
		}
		select {
		case <-ctx.Done():
			return nil
		case <-time.After(interval):
		}
	}
}

// Client names come from the wire. Escape controls before printing to a terminal.
func displayName(name string) string {
	return strings.TrimSuffix(strings.TrimPrefix(strconv.QuoteToGraphic(name), `"`), `"`)
}

func (r diagnosticReport) writeText(w *strings.Builder) {
	enabled := "unknown"
	if r.DaemonEnabled != nil {
		enabled = strconv.FormatBool(*r.DaemonEnabled)
	}
	fmt.Fprintf(w, "Config: %s (valid: %t, defaults used: %t)\nDaemon: %s (enabled: %s)\nScope: %s\n", displayName(r.ConfigPath), r.ConfigValid, r.DefaultsUsed, r.DaemonState, enabled, r.Scope)
	if d := r.Daemon; d != nil {
		if r.DaemonState == "control_unavailable" {
			fmt.Fprintf(w, "PID: %d (session and upstream details unavailable)\n", d.PID)
		} else {
			fmt.Fprintf(w, "PID: %d; sessions: %d", d.PID, d.Sessions)
			if d.Runtime == nil || d.Truncated {
				fmt.Fprintf(w, "; running instances: %s", displayName(strings.Join(d.RunningUpstreams, ", ")))
			} else {
				fmt.Fprintf(w, "; running instances: %d", len(d.Runtime.Instances))
			}
			fmt.Fprintln(w)
			writeRuntime(w, d)
		}
	}
	for _, f := range r.ClientFeatures {
		routing := "private instance: routed to its session"
		if f.Shared {
			routing = "shared instance: routed only when a request can be tied to one session"
		}
		if len(f.Features) > 0 {
			fmt.Fprintf(w, "Client features: %s: %s (%s)\n", displayName(f.Server), strings.Join(f.Features, ", "), routing)
		}
		if len(f.Roots) > 0 {
			fmt.Fprintf(w, "Roots: %s: %s\n", displayName(f.Server), displayName(strings.Join(f.Roots, ", ")))
		}
	}
	for _, c := range r.Checks {
		fmt.Fprintf(w, "%s: %s %s (ok: %t)\n", displayName(c.Server), c.Kind, displayName(c.Name), c.OK)
	}
}

func writeRuntime(w *strings.Builder, d *daemon.StatusResponse) {
	if d.Truncated {
		fmt.Fprintln(w, "Details truncated to fit the daemon control response.")
	}
	rt := d.Runtime
	if rt == nil {
		return
	}
	fmt.Fprintf(w, "Config applied: %s\n", rt.Reload.AppliedAt.Format(time.RFC3339))
	if t := rt.Reload.FailedAt; t != nil {
		fmt.Fprintf(w, "Reload warning (%s): %s\n", t.Format(time.RFC3339), displayName(rt.Reload.Error))
	}
	if len(rt.Clients) > 0 {
		table := tabwriter.NewWriter(w, 0, 0, 2, ' ', 0)
		_, _ = fmt.Fprintln(table, "SESSION\tCLIENT\tNAMESPACE\tCONNECTED\tACTIVE\tCALLS")
		for _, c := range rt.Clients {
			name, ns := c.Client, c.Namespace
			if name == "" {
				name = "(unknown)"
			}
			if ns == "" {
				ns = "(all)"
			}
			if !c.Initialized {
				ns = "(initializing)"
			}
			_, _ = fmt.Fprintf(table, "%s\t%s\t%s\t%s\t%d\t%d\n", displayName(c.ID), displayName(name), displayName(ns), time.Since(c.ConnectedAt).Truncate(time.Second), c.ActiveCalls, c.TotalCalls)
		}
		_ = table.Flush()
	}
	for _, id := range rt.Instances {
		owner := "shared"
		if !id.IsShared() {
			owner = "private to " + id.Session
		}
		fmt.Fprintf(w, "Upstream: %s (%s)\n", displayName(id.Server), displayName(owner))
	}
	for _, issue := range rt.Discovery {
		name := issue.Server
		if issue.Session != "" {
			name += "@" + issue.Session
		}
		hint := ""
		if issue.LastGood {
			hint = " (last verified catalog retained)"
		}
		fmt.Fprintf(w, "Discovery: %s: %s%s\n", displayName(name), displayName(issue.Reason), hint)
	}
}

// Hash this CLI once per process, not once per watch refresh.
var diagnosticBuild = sync.OnceValues(func() (string, error) {
	_, build, err := daemon.ExecutableIdentity()
	return build, err
})

func collectDiagnostics(ctx context.Context, doctor bool) (diagnosticReport, error) {
	r := diagnosticReport{Scope: "Current CLI environment plus per-server overrides; the daemon may have inherited a different environment.", DaemonState: "unavailable", Checks: []diagnosticCheck{}}
	path, err := daemonConfigPath(false)
	if err != nil {
		return r, errors.New("cannot resolve config path")
	}
	r.ConfigPath = path
	_, statErr := os.Stat(path)
	r.DefaultsUsed = os.IsNotExist(statErr)
	if runtime.GOOS == "windows" {
		r.DaemonState = "unsupported"
	} else {
		bounded, cancel := context.WithTimeout(ctx, 2*time.Second)
		defer cancel()
		status, fallback, inspectErr := daemon.Inspect(bounded, path)
		if inspectErr == nil {
			r.Daemon = &status
			r.DaemonState = "running"
			if fallback {
				r.DaemonState = "control_unavailable"
			} else if build, e := diagnosticBuild(); e == nil {
				compatible := build == status.Build
				r.BuildCompatible = &compatible
				if !compatible {
					r.DaemonState = "incompatible"
				}
			}
		} else if paths, e := daemon.ExistingRuntimePaths(path); e == nil {
			_, socketErr := os.Stat(paths.Socket)
			_, pidErr := os.Stat(paths.PIDFile)
			if os.IsNotExist(socketErr) && os.IsNotExist(pidErr) {
				r.DaemonState = "not_running"
			}
		}
	}
	cfg, err := config.LoadFrom(path)
	if err != nil {
		return r, errors.New("configuration is invalid or unreadable; check the config file")
	}
	r.ConfigValid = true
	enabled := cfg.IsDaemonModeEnabled()
	r.DaemonEnabled = &enabled
	if !enabled && r.DaemonState == "not_running" {
		r.DaemonState = "disabled"
	}
	for _, entry := range cfg.ServerEntries() {
		features := entry.Config.EnabledClientFeatures()
		if len(features) > 0 || len(entry.Config.Roots) > 0 {
			r.ClientFeatures = append(r.ClientFeatures, diagnosticClientFeatures{
				Server: entry.Name, Features: features, Shared: entry.Config.IsShared(),
				Roots: entry.Config.Roots,
			})
		}
	}
	if !doctor {
		return r, nil
	}
	failed := false
	for _, entry := range cfg.ServerEntries() {
		srv := entry.Config
		if !srv.IsEnabled() {
			continue
		}
		check := func(kind, name string, ok bool) {
			r.Checks = append(r.Checks, diagnosticCheck{entry.Name, kind, name, ok})
			failed = failed || !ok
		}
		cwd := srv.Cwd
		if cwd == "" {
			cwd, _ = os.Getwd()
		}
		if !srv.IsHTTP() {
			info, e := os.Stat(cwd)
			check("working_directory", "", e == nil && info.IsDir())
			_, err := process.ResolveExecutable(srv)
			check("executable", "", err == nil)
		}
		names := []string{}
		if srv.BearerTokenEnvVar != "" {
			names = append(names, srv.BearerTokenEnvVar)
		}
		for _, name := range srv.EnvHTTPHeaders {
			names = append(names, name)
		}
		slices.Sort(names)
		names = slices.Compact(names)
		for _, name := range names {
			check("environment", name, process.ServerEnv(srv, name) != "")
		}
	}
	if failed {
		return r, errors.New("local prerequisite checks failed; correct the failed checks above")
	}
	return r, nil
}
