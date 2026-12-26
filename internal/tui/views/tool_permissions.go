package views

import (
	"encoding/json"
	"fmt"
	"io"
	"maps"
	"strings"

	"github.com/Bigsy/mcpmu/internal/config"
	"github.com/Bigsy/mcpmu/internal/events"
	"github.com/Bigsy/mcpmu/internal/server"
	"github.com/Bigsy/mcpmu/internal/tui/theme"
	"github.com/charmbracelet/bubbles/key"
	"github.com/charmbracelet/bubbles/list"
	"github.com/charmbracelet/bubbles/textinput"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
)

// ToolPermissionsResult is sent when the user finishes editing permissions.
type ToolPermissionsResult struct {
	// Changes contains permission changes (tool name -> enabled)
	// Map key is "serverID:toolName"
	Changes map[string]bool
	// Deletions contains permissions to remove (revert to default)
	// Map key is "serverID:toolName"
	Deletions []string
	Submitted bool
	// AutoStartedServers contains IDs of servers that were auto-started for this session
	// The caller should stop these when the modal closes
	AutoStartedServers []string
}

// toolPermItem represents a tool in the permission editor.
type toolPermItem struct {
	serverID    string
	serverName  string
	toolName    string
	description string
	// annotations is the upstream `annotations` object, used by the bulk
	// "enable safe" action so it follows readOnlyHint rather than guessing
	// from the tool's name. Nil when the server declared none.
	annotations json.RawMessage
	isHeader    bool // True for server headers
}

func (i toolPermItem) Title() string {
	if i.isHeader {
		return i.serverName
	}
	return i.toolName
}
func (i toolPermItem) Description() string { return i.description }
func (i toolPermItem) FilterValue() string { return i.toolName }

// ToolPermissionsModel is a modal for editing tool permissions.
type ToolPermissionsModel struct {
	toolPermDelegate
	visible     bool
	list        list.Model
	width       int
	height      int
	namespaceID string

	// Original permissions for detecting changes
	originalPerms map[string]bool // "serverID:toolName" -> enabled
	// Filter
	filterInput   textinput.Model
	allItems      []list.Item // full unfiltered list
	filterFocused bool

	// Auto-start tracking
	autoStartedServers []string // Servers we started for this session
	discovering        bool     // True while waiting for tools
	discoveryTimeout   bool     // True if discovery timed out

	// Key bindings
	escKey        key.Binding
	enterKey      key.Binding
	spaceKey      key.Binding
	enableSafeKey key.Binding
	denyAllKey    key.Binding
}

// NewToolPermissions creates a new tool permissions editor.
func NewToolPermissions(th theme.Theme) ToolPermissionsModel {
	delegate := toolPermDelegate{theme: th}
	l := list.New([]list.Item{}, delegate, 0, 0)
	l.Title = "Tool Permissions"
	l.SetShowStatusBar(false)
	l.SetFilteringEnabled(false)
	l.SetShowHelp(false)
	l.Styles.Title = th.Title

	ti := textinput.New()
	ti.Placeholder = "/ to filter..."
	ti.CharLimit = 100

	return ToolPermissionsModel{
		toolPermDelegate: delegate,
		list:             l,
		filterInput:      ti,
		originalPerms:    make(map[string]bool),
		escKey: key.NewBinding(
			key.WithKeys("esc"),
			key.WithHelp("esc", "cancel"),
		),
		enterKey: key.NewBinding(
			key.WithKeys("enter"),
			key.WithHelp("enter", "save"),
		),
		spaceKey: key.NewBinding(
			key.WithKeys(" "),
			key.WithHelp("space", "toggle"),
		),
		enableSafeKey: key.NewBinding(
			key.WithKeys("a"),
			key.WithHelp("a", "enable-safe"),
		),
		denyAllKey: key.NewBinding(
			key.WithKeys("d"),
			key.WithHelp("d", "deny-all"),
		),
	}
}

// Show opens the editor when all tools are already known.
func (m *ToolPermissionsModel) Show(namespaceName string, serverTools map[string][]events.McpTool, cfg *config.Config) {
	m.visible = true
	m.namespaceID = namespaceName
	m.autoStartedServers = nil
	m.FinishDiscovery(serverTools, cfg)
}

// Hide hides the editor.
func (m *ToolPermissionsModel) Hide() {
	m.visible = false
	m.discovering = false
	m.discoveryTimeout = false
}

// IsVisible returns whether the editor is visible.
func (m ToolPermissionsModel) IsVisible() bool {
	return m.visible
}

// ShowDiscovering shows the discovering tools state.
// autoStartedServers contains IDs of servers that were started for this session.
func (m *ToolPermissionsModel) ShowDiscovering(namespaceID string, autoStartedServers []string) {
	m.visible = true
	m.discovering = true
	m.discoveryTimeout = false
	m.namespaceID = namespaceID
	m.autoStartedServers = autoStartedServers
	m.originalPerms = make(map[string]bool)
	m.currentPerms = make(map[string]bool)
	m.list.SetItems([]list.Item{})
}

// IsDiscovering returns whether the editor is in discovery mode.
func (m ToolPermissionsModel) IsDiscovering() bool {
	return m.discovering
}

// SetDiscoveryTimeout marks that discovery timed out.
func (m *ToolPermissionsModel) SetDiscoveryTimeout() {
	m.discoveryTimeout = true
}

// GetAutoStartedServers returns the list of servers that were auto-started.
func (m ToolPermissionsModel) GetAutoStartedServers() []string {
	return m.autoStartedServers
}

// ClearAutoStartedServers clears the list of auto-started servers.
func (m *ToolPermissionsModel) ClearAutoStartedServers() {
	m.autoStartedServers = nil
}

// FinishDiscovery transitions from discovery to editing mode.
func (m *ToolPermissionsModel) FinishDiscovery(serverTools map[string][]events.McpTool, cfg *config.Config) {
	m.discovering = false
	m.discoveryTimeout = false
	m.namespace = cfg.Namespaces[m.namespaceID]
	m.servers = cfg.Servers
	m.originalPerms = make(map[string]bool)
	for _, perm := range cfg.NamespaceRules(m.namespaceID) {
		m.originalPerms[perm.Server+":"+perm.ToolName] = perm.Enabled
	}
	m.currentPerms = maps.Clone(m.originalPerms)

	// Build list items
	var items []list.Item
	for serverName, tools := range serverTools {
		if len(tools) == 0 {
			continue
		}

		// Add server header
		items = append(items, toolPermItem{
			serverID:   serverName,
			serverName: serverName,
			isHeader:   true,
		})

		// Add tools
		for _, tool := range tools {
			items = append(items, toolPermItem{
				serverID:    serverName,
				serverName:  serverName,
				toolName:    tool.Name,
				description: tool.Description,
				annotations: tool.Annotations,
				isHeader:    false,
			})
		}
	}

	m.allItems = items
	m.filterInput.SetValue("")
	m.filterInput.Blur()
	m.filterFocused = false
	m.list.SetItems(items)
	m.list.SetDelegate(m.toolPermDelegate)
}

// SetSize sets the available size.
func (m *ToolPermissionsModel) SetSize(width, height int) {
	m.width = width
	m.height = height
	editorWidth := 70
	if width < 80 {
		editorWidth = width - 10
	}
	editorHeight := 25
	if height < 30 {
		editorHeight = height - 5
	}
	m.list.SetSize(editorWidth-6, editorHeight-8)
}

// applyFilter filters the list items based on the current filter input value.
// Headers are included only when they have matching children.
func (m *ToolPermissionsModel) applyFilter() {
	query := strings.ToLower(m.filterInput.Value())
	if query == "" {
		m.list.SetItems(m.allItems)
		return
	}
	var filtered []list.Item
	var pendingHeader list.Item
	for _, item := range m.allItems {
		ti := item.(toolPermItem)
		if ti.isHeader {
			pendingHeader = item
			continue
		}
		if strings.Contains(strings.ToLower(ti.toolName), query) {
			if pendingHeader != nil {
				filtered = append(filtered, pendingHeader)
				pendingHeader = nil
			}
			filtered = append(filtered, item)
		}
	}
	m.list.SetItems(filtered)
	// SetItems resets cursor to 0. If that's a header, advance to the first tool.
	if len(filtered) > 0 {
		if ti, ok := filtered[0].(toolPermItem); ok && ti.isHeader {
			m.list.Select(1)
		}
	}
}

// setAllowed stores only overrides that differ from the inherited default.
func (m *ToolPermissionsModel) setAllowed(ti toolPermItem, allowed bool) {
	if ti.isHeader || m.isGloballyDenied(ti.serverID, ti.toolName) {
		return
	}
	key := ti.serverID + ":" + ti.toolName
	if allowed == m.defaultAllowed(ti.serverID) {
		delete(m.currentPerms, key)
	} else {
		m.currentPerms[key] = allowed
	}
}

func (m *ToolPermissionsModel) toggleSelected() {
	if ti, ok := m.list.SelectedItem().(toolPermItem); ok {
		current, _ := m.resolve(ti.serverID, ti.toolName)
		m.setAllowed(ti, !current)
	}
}

// submitResult builds and returns the submit command.
func (m *ToolPermissionsModel) submitResult() tea.Cmd {
	autoStarted := m.autoStartedServers
	m.visible = false
	m.autoStartedServers = nil

	changes := make(map[string]bool)
	var deletions []string

	for key, enabled := range m.currentPerms {
		orig, hadOrig := m.originalPerms[key]
		if !hadOrig || orig != enabled {
			changes[key] = enabled
		}
	}
	for key := range m.originalPerms {
		if _, stillExists := m.currentPerms[key]; !stillExists {
			deletions = append(deletions, key)
		}
	}

	return func() tea.Msg {
		return ToolPermissionsResult{
			Changes:            changes,
			Deletions:          deletions,
			Submitted:          true,
			AutoStartedServers: autoStarted,
		}
	}
}

// Update handles messages.
func (m *ToolPermissionsModel) Update(msg tea.Msg) tea.Cmd {
	if !m.visible {
		return nil
	}

	// In discovering mode, only allow escape
	if m.discovering {
		if msg, ok := msg.(tea.KeyMsg); ok && key.Matches(msg, m.escKey) {
			autoStarted := m.autoStartedServers
			m.visible = false
			m.discovering = false
			m.autoStartedServers = nil
			return func() tea.Msg {
				return ToolPermissionsResult{
					Submitted:          false,
					AutoStartedServers: autoStarted,
				}
			}
		}
		return nil
	}

	kmsg, isKey := msg.(tea.KeyMsg)
	if !isKey {
		var cmd tea.Cmd
		m.list, cmd = m.list.Update(msg)
		return cmd
	}

	if m.filterFocused {
		switch {
		case key.Matches(kmsg, m.escKey):
			m.filterFocused = false
			m.filterInput.Blur()
			return nil
		case key.Matches(kmsg, m.enterKey):
			return m.submitResult()
		case key.Matches(kmsg, m.spaceKey):
			m.toggleSelected()
			return nil
		case kmsg.Type == tea.KeyUp || kmsg.Type == tea.KeyDown:
			var cmd tea.Cmd
			m.list, cmd = m.list.Update(msg)
			return cmd
		default:
			var cmd tea.Cmd
			m.filterInput, cmd = m.filterInput.Update(msg)
			m.applyFilter()
			return cmd
		}
	}

	// Action mode
	switch {
	case kmsg.Type == tea.KeyRunes && string(kmsg.Runes) == "/":
		m.filterFocused = true
		m.filterInput.Focus()
		return nil
	case key.Matches(kmsg, m.escKey):
		if m.filterInput.Value() != "" {
			m.filterInput.SetValue("")
			m.applyFilter()
			return nil
		}
		autoStarted := m.autoStartedServers
		m.visible = false
		m.autoStartedServers = nil
		return func() tea.Msg {
			return ToolPermissionsResult{
				Submitted:          false,
				AutoStartedServers: autoStarted,
			}
		}
	case key.Matches(kmsg, m.enterKey):
		return m.submitResult()
	case key.Matches(kmsg, m.spaceKey):
		m.toggleSelected()
		return nil
	case key.Matches(kmsg, m.enableSafeKey):
		m.applyBulkEnableSafe()
		return nil
	case key.Matches(kmsg, m.denyAllKey):
		m.applyBulkDenyAll()
		return nil
	}

	var cmd tea.Cmd
	m.list, cmd = m.list.Update(msg)
	return cmd
}

// applyBulkEnableSafe leaves unsafe and unknown tools unchanged.
func (m *ToolPermissionsModel) applyBulkEnableSafe() {
	for _, item := range m.allItems {
		ti := item.(toolPermItem)
		if !ti.isHeader && server.ClassifyToolWithAnnotations(ti.toolName, ti.annotations) == server.ToolSafe {
			m.setAllowed(ti, true)
		}
	}
}

func (m *ToolPermissionsModel) applyBulkDenyAll() {
	for _, item := range m.allItems {
		m.setAllowed(item.(toolPermItem), false)
	}
}

func (m ToolPermissionsModel) View() string {
	if !m.visible {
		return ""
	}

	// Don't show filter bar during discovery
	if m.discovering {
		return m.list.View()
	}

	filterLabel := m.theme.Faint.Render("Filter: ")
	filterView := m.filterInput.View()
	filterBar := filterLabel + filterView

	listView := m.list.View()
	if len(m.list.Items()) == 0 && m.filterInput.Value() != "" {
		listView = "\n" + m.theme.Faint.Render("  No matching tools") + "\n"
	}

	return filterBar + "\n\n" + listView
}

// RenderOverlay renders the editor as a centered overlay.
func (m ToolPermissionsModel) RenderOverlay(base string, width, height int) string {
	if !m.visible {
		return base
	}

	editorWidth := 70
	if width < 80 {
		editorWidth = width - 10
	}

	var contentStr string

	if m.discovering {
		// Show discovering state
		var msg string
		if m.discoveryTimeout {
			msg = m.theme.Warn.Render("Timeout waiting for tools.") + "\n\n" +
				m.theme.Muted.Render("Some servers may not have responded.\nPress esc to cancel.")
		} else {
			msg = m.theme.Primary.Render("Discovering tools...") + "\n\n" +
				m.theme.Muted.Render("Starting servers and waiting for tool discovery.\nThis may take a few seconds.\n\nPress esc to cancel.")
		}
		contentStr = lipgloss.NewStyle().
			Border(lipgloss.RoundedBorder()).
			BorderForeground(m.theme.Primary.GetForeground()).
			Padding(2, 4).
			Width(editorWidth).
			Render(m.theme.Title.Render("Tool Permissions") + "\n\n" + msg)
	} else {
		// Normal editing state
		var footer strings.Builder

		// Show selected tool description or global deny hint
		if item := m.list.SelectedItem(); item != nil {
			if ti, ok := item.(toolPermItem); ok && !ti.isHeader {
				if m.isGloballyDenied(ti.serverID, ti.toolName) {
					footer.WriteString(m.theme.Danger.Render("Global deny. To remove it, use mcpmu server allow-tool."))
					footer.WriteString("\n")
				} else {
					desc := ti.description
					if desc == "" {
						desc = "(no description)"
					}
					// Wrap long descriptions
					maxDescWidth := editorWidth - 8
					if len(desc) > maxDescWidth {
						desc = desc[:maxDescWidth-3] + "..."
					}
					footer.WriteString(m.theme.Muted.Render(desc))
					footer.WriteString("\n")
				}
			}
		}

		footer.WriteString(m.theme.Faint.Render("space=toggle  /=filter  a=enable-safe  d=deny-all  enter=save  esc=cancel"))

		// Show per-server policy for selected tool if applicable
		if item := m.list.SelectedItem(); item != nil {
			if ti, ok := item.(toolPermItem); ok && !ti.isHeader {
				if sd, hasSd := m.namespace.ServerDefaults[ti.serverID]; hasSd {
					footer.WriteString("\n")
					if sd {
						footer.WriteString(m.theme.Warn.Render("Server policy: deny unconfigured tools"))
					} else {
						footer.WriteString(m.theme.Muted.Render("Server policy: allow unconfigured tools"))
					}
				}
			}
		}

		if m.namespace.DenyByDefault {
			footer.WriteString("\n")
			footer.WriteString(m.theme.Warn.Render("Namespace policy: deny unconfigured tools"))
		} else {
			footer.WriteString("\n")
			footer.WriteString(m.theme.Muted.Render("Namespace policy: allow unconfigured tools"))
		}

		contentStr = lipgloss.NewStyle().
			Border(lipgloss.RoundedBorder()).
			BorderForeground(m.theme.Primary.GetForeground()).
			Padding(1, 2).
			Width(editorWidth).
			Render(m.View() + "\n\n" + footer.String())
	}

	return lipgloss.Place(
		width,
		height,
		lipgloss.Center,
		lipgloss.Center,
		contentStr,
		lipgloss.WithWhitespaceChars(" "),
		lipgloss.WithWhitespaceForeground(lipgloss.AdaptiveColor{Light: "#E5E7EB", Dark: "#1F2937"}),
	)
}

// toolPermDelegate renders items in the tool permissions editor.
type toolPermDelegate struct {
	theme        theme.Theme
	namespace    config.NamespaceConfig
	servers      map[string]config.ServerConfig
	currentPerms map[string]bool
}

func (d toolPermDelegate) isGloballyDenied(server, tool string) bool {
	return d.servers[server].IsToolDenied(tool)
}

func (d toolPermDelegate) defaultAllowed(server string) bool {
	allowed, _ := d.namespace.ResolveTool(server, config.ToolRule{})
	return allowed
}

func (d toolPermDelegate) resolve(server, tool string) (allowed, explicit bool) {
	enabled, explicit := d.currentPerms[server+":"+tool]
	allowed, _ = d.namespace.ResolveTool(server, config.ToolRule{
		GloballyDenied: d.isGloballyDenied(server, tool), Enabled: enabled, Explicit: explicit,
	})
	return allowed, explicit
}

func (d toolPermDelegate) Height() int  { return 1 }
func (d toolPermDelegate) Spacing() int { return 0 }
func (d toolPermDelegate) Update(_ tea.Msg, _ *list.Model) tea.Cmd {
	return nil
}

func (d toolPermDelegate) Render(w io.Writer, m list.Model, index int, item list.Item) {
	ti, ok := item.(toolPermItem)
	if !ok {
		return
	}

	selected := index == m.Index()

	if ti.isHeader {
		// Server header
		header := d.theme.Title.Render("─── " + ti.serverName + " ───")
		_, _ = fmt.Fprint(w, header)
		return
	}

	cursor := "  "
	if selected {
		cursor = "> "
	}

	// Check if globally denied (locked)
	if d.isGloballyDenied(ti.serverID, ti.toolName) {
		checkbox := d.theme.Danger.Render("[X]")
		name := d.theme.Faint.Render(ti.toolName)
		suffix := d.theme.Danger.Render(" (server denied)")
		_, _ = fmt.Fprintf(w, "%s%s %s%s", cursor, checkbox, name, suffix)
		return
	}

	enabled, hasExplicit := d.resolve(ti.serverID, ti.toolName)
	var checkbox string
	if enabled {
		checkbox = d.theme.Success.Render("[+]")
	} else {
		checkbox = d.theme.Danger.Render("[-]")
	}

	name := ti.toolName
	if selected {
		name = d.theme.ItemSelected.Render(name)
	} else if enabled {
		name = d.theme.Item.Render(name)
	} else {
		name = d.theme.Muted.Render(name)
	}

	// Show if explicitly configured vs default, and which default applies
	suffix := ""
	if !hasExplicit {
		if _, hasSd := d.namespace.ServerDefaults[ti.serverID]; hasSd {
			suffix = d.theme.Faint.Render(" (server default)")
		} else if len(d.namespace.ServerDefaults) > 0 {
			// Other servers have overrides, so clarify this is namespace-level
			suffix = d.theme.Faint.Render(" (namespace default)")
		} else {
			suffix = d.theme.Faint.Render(" (default)")
		}
	}

	_, _ = fmt.Fprintf(w, "%s%s %s%s", cursor, checkbox, name, suffix)
}
