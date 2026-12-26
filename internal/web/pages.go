package web

import (
	"log"
	"net/http"
	"slices"
	"time"

	"github.com/Bigsy/mcpmu/internal/config"
	"github.com/Bigsy/mcpmu/internal/events"
	"github.com/Bigsy/mcpmu/internal/mcp"
)

// serverRow is the template data for a single server in the list.
type serverRow struct {
	Name       string
	Config     config.ServerConfig
	Status     events.ServerStatus
	ToolCount  int
	Cached     bool
	Uptime     time.Duration
	Namespaces []string
}

// serversPageData is the template data for the servers list page.
type serversPageData struct {
	Page         string
	ConfigPath   string
	Servers      []serverRow
	TotalCount   int
	RunningCount int
	TotalTools   int
}

// buildServerRow builds a serverRow with status, tool counts, and uptime.
// This is the single source of truth for server row data across all pages.
func (s *Server) buildServerRow(name string, srv config.ServerConfig, statuses map[string]events.ServerStatus) serverRow {
	row := serverRow{
		Name:   name,
		Config: srv,
	}

	// Get runtime status
	if st, ok := statuses[name]; ok {
		row.Status = st
		row.ToolCount = st.ToolCount
		if st.State == events.StateRunning && st.StartedAt != nil {
			row.Uptime = time.Since(*st.StartedAt)
		}
	}

	// If not running, check tool cache for cached tools
	if row.Status.State != events.StateRunning && s.toolCache != nil {
		if cached, ok := s.toolCache.Get(name); ok {
			row.ToolCount = len(cached)
			row.Cached = true
		}
	}

	// Live tools from status tracker override cache count
	if liveTools, ok := s.status.Tools(name); ok && len(liveTools) > 0 {
		row.ToolCount = len(liveTools)
		row.Cached = false
	}

	return row
}

func (s *Server) handleServersPage(w http.ResponseWriter, r *http.Request) {
	cfg := s.configSnapshot()
	entries := cfg.ServerEntries()
	statuses := s.status.All()

	var rows []serverRow
	var runningCount, totalTools int

	for _, entry := range entries {
		row := s.buildServerRow(entry.Name, entry.Config, statuses)

		if row.Status.State == events.StateRunning {
			runningCount++
		}
		totalTools += row.ToolCount

		// Find which namespaces this server belongs to
		for nsName, nsCfg := range cfg.Namespaces {
			if slices.Contains(nsCfg.ServerIDs, entry.Name) {
				row.Namespaces = append(row.Namespaces, nsName)
			}
		}

		rows = append(rows, row)
	}

	data := serversPageData{
		Page:         "servers",
		ConfigPath:   s.configPathDisplay(),
		Servers:      rows,
		TotalCount:   len(entries),
		RunningCount: runningCount,
		TotalTools:   totalTools,
	}

	s.render(w, "servers.html", data)
}

// serverDetailData is the template data for the server detail page.
type serverDetailData struct {
	Page       string
	ConfigPath string
	Name       string
	Config     config.ServerConfig
	Status     events.ServerStatus
	Tools      []toolDisplay
	Uptime     time.Duration
	Namespaces []string
	CachedAt   *time.Time
	IsLoggedIn bool // true if HTTP server has stored OAuth credentials
	Usage      serverUsageVM
}

type toolDisplay struct {
	Name        string
	Description string
	Denied      bool
	Explicit    bool
	Allowed     bool
	TokenCount  int
}

func (s *Server) handleServerDetailPage(w http.ResponseWriter, r *http.Request) {
	cfg := s.configSnapshot()
	name := r.PathValue("name")

	srv, ok := cfg.GetServer(name)
	if !ok {
		http.NotFound(w, r)
		return
	}

	data := serverDetailData{
		Page:       "servers",
		ConfigPath: s.configPathDisplay(),
		Name:       name,
		Config:     srv,
	}

	// Get status
	if st, ok := s.status.Get(name); ok {
		data.Status = st
		if st.State == events.StateRunning && st.StartedAt != nil {
			data.Uptime = time.Since(*st.StartedAt)
		}
	}

	data.Tools, data.CachedAt = s.displayTools(name, srv)

	// Check OAuth login status for HTTP servers.
	// Check both the live handle (if running) and the credential store (if stopped).
	if srv.IsHTTP() {
		if handle := s.supervisor.Get(name); handle != nil {
			data.IsLoggedIn = handle.AuthStatus() == mcp.AuthStatusOAuthOK
		}
		if !data.IsLoggedIn {
			// Also check credential store for stopped servers with stored tokens
			if credStore := s.supervisor.CredentialStore(); credStore != nil {
				if cred, err := credStore.Get(srv.URL); err == nil && cred != nil {
					data.IsLoggedIn = true
				}
			}
		}
	}

	// Namespaces
	for nsName, nsCfg := range cfg.Namespaces {
		if slices.Contains(nsCfg.ServerIDs, name) {
			data.Namespaces = append(data.Namespaces, nsName)
		}
	}

	// Usage metrics (last 30 days)
	data.Usage = s.buildServerUsage(cfg, name)

	s.render(w, "server_detail.html", data)
}

// displayTools prefers live discovery and falls back to the shared cache.
func (s *Server) displayTools(name string, srv config.ServerConfig) ([]toolDisplay, *time.Time) {
	var tools []toolDisplay
	if live, ok := s.status.Tools(name); ok && len(live) > 0 {
		for _, t := range live {
			tools = append(tools, toolDisplay{Name: t.Name, Description: t.Description, Denied: srv.IsToolDenied(t.Name)})
		}
		return tools, nil
	}
	if s.toolCache != nil {
		if cached, ok := s.toolCache.Entry(name); ok {
			for _, t := range cached.Tools {
				tools = append(tools, toolDisplay{Name: t.Name, Description: t.Description, Denied: srv.IsToolDenied(t.Name), TokenCount: t.TokenCount})
			}
			return tools, &cached.UpdatedAt
		}
	}
	return nil, nil
}

// namespacesPageData is the template data for the namespaces list page.
type namespacesPageData struct {
	Page             string
	ConfigPath       string
	Namespaces       []namespaceRow
	TotalCount       int
	TotalAssigned    int
	DefaultNamespace string
}

type namespaceRow struct {
	Name        string
	Config      config.NamespaceConfig
	ServerCount int
	PermCount   int
	IsDefault   bool
}

func (s *Server) handleNamespacesPage(w http.ResponseWriter, r *http.Request) {
	cfg := s.configSnapshot()
	entries := cfg.NamespaceEntries()

	var rows []namespaceRow
	var totalAssigned int

	for _, entry := range entries {
		perms := cfg.NamespaceRules(entry.Name)
		row := namespaceRow{
			Name:        entry.Name,
			Config:      entry.Config,
			ServerCount: len(entry.Config.ServerIDs),
			PermCount:   len(perms),
			IsDefault:   entry.Name == cfg.DefaultNamespace,
		}
		totalAssigned += row.ServerCount
		rows = append(rows, row)
	}

	data := namespacesPageData{
		Page:             "namespaces",
		ConfigPath:       s.configPathDisplay(),
		Namespaces:       rows,
		TotalCount:       len(entries),
		TotalAssigned:    totalAssigned,
		DefaultNamespace: cfg.DefaultNamespace,
	}

	s.render(w, "namespaces.html", data)
}

// namespaceDetailData is the template data for the namespace detail page.
type namespaceDetailData struct {
	Page              string
	ConfigPath        string
	Name              string
	Config            config.NamespaceConfig
	IsDefault         bool
	DefaultNamespace  string
	Servers           []serverRow
	Permissions       []namespaceRule
	ServerTools       map[string][]toolDisplay
	EffectiveDefaults map[string]bool // true means deny
}

type namespaceRule struct {
	config.ToolPermission
	GloballyDenied bool
}

func (s *Server) handleNamespaceDetailPage(w http.ResponseWriter, r *http.Request) {
	cfg := s.configSnapshot()
	name := r.PathValue("name")

	ns, ok := cfg.GetNamespace(name)
	if !ok {
		http.NotFound(w, r)
		return
	}

	statuses := s.status.All()

	data := namespaceDetailData{
		Page:              "namespaces",
		ConfigPath:        s.configPathDisplay(),
		Name:              name,
		Config:            ns,
		IsDefault:         name == cfg.DefaultNamespace,
		DefaultNamespace:  cfg.DefaultNamespace,
		ServerTools:       make(map[string][]toolDisplay),
		EffectiveDefaults: make(map[string]bool),
	}
	explicit := make(map[[2]string]bool)
	for _, p := range cfg.NamespaceRules(name) {
		explicit[[2]string{p.Server, p.ToolName}] = p.Enabled
		data.Permissions = append(data.Permissions, namespaceRule{p, cfg.Servers[p.Server].IsToolDenied(p.ToolName)})
	}
	for _, sid := range ns.ServerIDs {
		srv, ok := cfg.GetServer(sid)
		if !ok {
			continue
		}
		data.Servers = append(data.Servers, s.buildServerRow(sid, srv, statuses))
		allowed, _ := ns.ResolveTool(sid, config.ToolRule{})
		data.EffectiveDefaults[sid] = !allowed
		tools, _ := s.displayTools(sid, srv)
		for i := range tools {
			t := &tools[i]
			enabled, found := explicit[[2]string{sid, t.Name}]
			t.Explicit = found
			t.Allowed, _ = ns.ResolveTool(sid, config.ToolRule{GloballyDenied: t.Denied, Enabled: enabled, Explicit: found})
		}
		if len(tools) > 0 {
			data.ServerTools[sid] = tools
		}
	}

	s.render(w, "namespace_detail.html", data)
}

// render executes a page template by name (e.g., "servers.html").
// Each page template has its own clone of the layout, so block definitions
// don't collide across pages.
func (s *Server) render(w http.ResponseWriter, name string, data any) {
	tmpl, ok := s.templates[name]
	if !ok {
		log.Printf("template %q not found", name)
		http.Error(w, "Internal Server Error", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	if err := tmpl.ExecuteTemplate(w, "layout", data); err != nil {
		log.Printf("template %s: %v", name, err)
		http.Error(w, "Internal Server Error", http.StatusInternalServerError)
	}
}

// handleConfigImportPage renders the config import page.
func (s *Server) handleConfigImportPage(w http.ResponseWriter, _ *http.Request) {
	data := struct {
		Page       string
		ConfigPath string
	}{
		Page:       "",
		ConfigPath: s.configPathDisplay(),
	}
	s.render(w, "config_import.html", data)
}

// configPathDisplay returns a display-friendly config path.
func (s *Server) configPathDisplay() string {
	if s.configPath != "" {
		return s.configPath
	}
	return "~/.config/mcpmu/config.json"
}
