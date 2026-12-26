package server

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"slices"
	"time"

	"github.com/Bigsy/mcpmu/internal/process"
)

type ReloadHealth struct {
	AppliedAt time.Time  `json:"appliedAt"`
	FailedAt  *time.Time `json:"failedAt,omitempty"`
	Error     string     `json:"error,omitempty"`
}

type ClientStatus struct {
	ID          string    `json:"id"`
	Client      string    `json:"client"`
	Namespace   string    `json:"namespace"`
	Initialized bool      `json:"initialized"`
	ConnectedAt time.Time `json:"connectedAt"`
	ActiveCalls int64     `json:"activeCalls"`
	TotalCalls  uint64    `json:"totalCalls"`
}

type DiscoveryIssue struct {
	Server   string `json:"server"`
	Session  string `json:"session,omitempty"`
	Reason   string `json:"reason"`
	LastGood bool   `json:"lastGood,omitempty"`
}

type RuntimeStatus struct {
	Reload    ReloadHealth         `json:"reload"`
	Clients   []ClientStatus       `json:"clients,omitempty"`
	Instances []process.InstanceID `json:"instances,omitempty"`
	Discovery []DiscoveryIssue     `json:"discovery,omitempty"`
}

// Use only fixed reasons. Upstream errors can include secrets and payloads.
func discoveryIssue(id process.InstanceID, e catalogEntry) DiscoveryIssue {
	issue := DiscoveryIssue{Server: id.Server, Session: id.Session, LastGood: e.lastGood != nil}
	switch {
	case e.state == catalogDiscovering || e.state == catalogUnknown:
		issue.Reason = "discovery pending"
	case errors.Is(e.err, process.ErrNeedsLogin):
		issue.Reason = "OAuth login required"
	case errors.Is(e.err, exec.ErrNotFound), errors.Is(e.err, os.ErrNotExist):
		issue.Reason = "executable not found"
	case errors.Is(e.err, context.DeadlineExceeded):
		issue.Reason = "discovery timed out"
	default:
		issue.Reason = "startup or tool discovery failed"
	}
	return issue
}

// discoveryMeta is scoped to this list's pending servers. Never expose another
// session's server names, private instance IDs or raw errors on the MCP wire.
func (s *Session) discoveryMeta(pending []string) json.RawMessage {
	if len(pending) == 0 {
		return nil
	}
	var issues []DiscoveryIssue
	for _, name := range pending {
		a := s.aggregatorForServer(name)
		id := a.instanceFor(name)
		a.catalog.mu.RLock()
		entry := a.catalog.entries[id]
		a.catalog.mu.RUnlock()
		if entry.state == catalogVerified {
			continue
		}
		issue := discoveryIssue(id, entry)
		issue.Session = ""
		issues = append(issues, issue)
	}
	if len(issues) == 0 {
		return nil
	}
	data, _ := json.Marshal(map[string][]DiscoveryIssue{"mcpmu.bigsy.uk/discovery": issues})
	return data
}

func (c *verifiedCatalog) issues() []DiscoveryIssue {
	c.mu.RLock()
	defer c.mu.RUnlock()
	var issues []DiscoveryIssue
	for id, entry := range c.entries {
		if entry.state == catalogFailed || entry.state == catalogDiscovering {
			issues = append(issues, discoveryIssue(id, entry))
		}
	}
	return issues
}

// RuntimeStatus only reads existing state. No upstream I/O or tool discovery.
func (c *Core) RuntimeStatus() RuntimeStatus {
	c.coreMu.RLock()
	status := RuntimeStatus{Reload: c.reloadHealth}
	shared := c.aggregator
	cfg := c.cfg
	c.coreMu.RUnlock()
	status.Instances = c.supervisor.RunningInstances()
	status.Discovery = shared.catalog.issues()
	for _, s := range c.sessionSnapshot() {
		s.mu.RLock()
		client := ClientStatus{ID: s.id, Client: s.clientName, Namespace: s.activeNamespaceName, Initialized: s.initialized,
			ConnectedAt: s.connectedAt, ActiveCalls: s.activeCalls.Load(), TotalCalls: s.totalCalls.Load()}
		s.mu.RUnlock()
		status.Clients = append(status.Clients, client)
		status.Discovery = append(status.Discovery, s.privateAggregatorSnapshot().catalog.issues()...)
	}
	status.Discovery = slices.DeleteFunc(status.Discovery, func(issue DiscoveryIssue) bool {
		srv, ok := cfg.GetServer(issue.Server)
		return !ok || !srv.IsEnabled() || srv.IsShared() != (issue.Session == "")
	})
	slices.SortFunc(status.Clients, func(a, b ClientStatus) int { return cmp.Compare(a.ID, b.ID) })
	slices.SortFunc(status.Instances, func(a, b process.InstanceID) int {
		return cmp.Or(cmp.Compare(a.Server, b.Server), cmp.Compare(a.Session, b.Session))
	})
	slices.SortFunc(status.Discovery, func(a, b DiscoveryIssue) int {
		return cmp.Or(cmp.Compare(a.Server, b.Server), cmp.Compare(a.Session, b.Session))
	})
	return status
}
