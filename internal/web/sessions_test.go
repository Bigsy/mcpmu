package web

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/Bigsy/mcpmu/internal/process"
	"github.com/Bigsy/mcpmu/internal/server"
)

func TestSessionsUnavailable(t *testing.T) {
	s := newTestServer(t)
	t.Setenv("XDG_RUNTIME_DIR", t.TempDir())
	for _, path := range []string{"/sessions", "/fragments/sessions"} {
		rec := httptest.NewRecorder()
		s.httpServer.Handler.ServeHTTP(rec, newRequest(http.MethodGet, path, nil))
		body := rec.Body.String()
		if rec.Code != 200 || rec.Header().Get("Cache-Control") != "no-store" || !strings.Contains(body, "Unavailable") || strings.Contains(body, "Running instances") {
			t.Fatalf("unexpected unavailable response: %d %s", rec.Code, body)
		}
		if strings.Contains(body, "hx-get=\"/fragments/sessions\"") != (path == "/sessions") {
			t.Errorf("polling container for %s", path)
		}
	}
}

func TestSessionsFragmentEscapesNamesAndShowsOwners(t *testing.T) {
	s := newTestServer(t)
	now := time.Now()
	snapshot := sessionsSnapshot{CheckedAt: now, State: "Running", PID: 100, Clients: 1, Active: 2, Calls: 7, Runtime: &server.RuntimeStatus{
		Reload:    server.ReloadHealth{AppliedAt: now.Add(-time.Hour), FailedAt: &now, Error: "previous config retained"},
		Clients:   []server.ClientStatus{{ID: "session-7", Client: "<b>agent</b>", Initialized: true, Namespace: "work", ConnectedAt: now.Add(-time.Minute), TotalCalls: 7, ActiveCalls: 2}},
		Instances: []process.InstanceID{process.SharedInstanceID("docs"), process.PrivateInstanceID("browser", "session-7")},
		Discovery: []server.DiscoveryIssue{{Server: "broken", Reason: "executable not found", LastGood: true}},
	}}
	rec := httptest.NewRecorder()
	s.renderFragment(rec, "session_snapshot", snapshot)
	got := rec.Body.String()
	for _, want := range []string{"session-7", "&lt;b&gt;agent&lt;/b&gt;", "work", "Shared", "Private", "previous config retained", "executable not found", "Last verified tools retained"} {
		if !strings.Contains(got, want) {
			t.Errorf("missing %q in %s", want, got)
		}
	}
	if strings.Contains(got, "<b>agent") {
		t.Error("raw client name rendered")
	}
}
