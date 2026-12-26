package web

import (
	"context"
	"net/http"
	"runtime"
	"time"

	"github.com/Bigsy/mcpmu/internal/daemon"
	"github.com/Bigsy/mcpmu/internal/server"
)

type sessionsPage struct {
	Page, ConfigPath string
	Snapshot         sessionsSnapshot
}

type sessionsSnapshot struct {
	CheckedAt time.Time
	PID       int
	State     string
	Notice    string
	Clients   int
	Active    int64
	Calls     uint64
	Runtime   *server.RuntimeStatus
}

func (s *Server) handleSessions(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	s.render(w, "sessions.html", sessionsPage{Page: "sessions", ConfigPath: s.configPathDisplay(), Snapshot: s.sessionsSnapshot(r.Context())})
}

func (s *Server) handleSessionsFragment(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	s.renderFragment(w, "session_snapshot", s.sessionsSnapshot(r.Context()))
}

// Use the same bounded, read-only control request as the CLI. The manager's
// supervisor has its own instances and cannot describe connected agents.
func (s *Server) sessionsSnapshot(ctx context.Context) sessionsSnapshot {
	view := sessionsSnapshot{CheckedAt: time.Now(), State: "Unavailable"}
	if runtime.GOOS == "windows" {
		view.Notice = "The shared stdio daemon is unavailable on Windows."
		return view
	}
	ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	status, fallback, err := daemon.Inspect(ctx, s.configPathDisplay())
	if err != nil {
		view.Notice = "No shared daemon could be reached for this config. Connect an agent with mcpmu serve --stdio to start one."
		if !s.configSnapshot().IsDaemonModeEnabled() {
			view.State = "Disabled"
			view.Notice = "This configuration disables the shared daemon."
		}
		return view
	}
	view.PID = status.PID
	if fallback {
		view.Notice = "The daemon process exists but its control socket is unavailable. Session data could not be read."
		return view
	}
	view.State = "Running"
	if status.Stopping {
		view.State = "Stopping"
	}
	view.Clients = status.Sessions
	switch {
	case status.Truncated:
		view.Notice = "The daemon truncated this large status report. Detailed counts are unavailable."
	case status.Runtime == nil:
		view.Notice = "This daemon version does not report session details. Restart it after your agents disconnect to use the current version."
	default:
		view.Runtime = status.Runtime
		for _, client := range status.Runtime.Clients {
			view.Active += client.ActiveCalls
			view.Calls += client.TotalCalls
		}
	}
	return view
}
