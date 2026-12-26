package server

import (
	"encoding/json"
	"fmt"
	"maps"
	"slices"
	"time"

	"github.com/Bigsy/mcpmu/internal/config"
	"github.com/tiktoken-go/tokenizer"
)

// NamespacePreview is a local admin report. Only Tools is the downstream
// tools/list surface. The denied section intentionally excludes schemas.
type NamespacePreview struct {
	Namespace     string           `json:"namespace"`
	Compression   string           `json:"compression"`
	Servers       []PreviewServer  `json:"servers"`
	Partial       bool             `json:"partial"`
	Available     []string         `json:"available"`
	Denied        []DeniedTool     `json:"denied"`
	Tools         []AggregatedTool `json:"tools"`
	FullTokens    int              `json:"fullTokens"`
	ExposedTokens int              `json:"exposedTokens"`
}

type PreviewServer struct {
	DiscoveredAt *time.Time `json:"discoveredAt,omitempty"`
	Name         string     `json:"name"`
	State        string     `json:"state"`
}

type DeniedTool struct {
	Name   string `json:"name"`
	Reason string `json:"reason"`
}

// PreviewNamespace reads only the supplied config and tool cache. No Core,
// supervisor, runtime directory, credential lookup or upstream connection.
func PreviewNamespace(cfg *config.Config, cache *config.ToolCache, namespace string, override config.CompressionOverride) (NamespacePreview, error) {
	ns, ok := cfg.GetNamespace(namespace)
	if !ok {
		return NamespacePreview{}, fmt.Errorf("namespace %q not found", namespace)
	}
	level := override.Resolve(ns.Compression)
	p := NamespacePreview{Namespace: namespace, Compression: "off", Servers: []PreviewServer{}, Available: []string{}, Denied: []DeniedTool{}, Tools: []AggregatedTool{}}
	for _, name := range ns.ServerIDs {
		srv, exists := cfg.GetServer(name)
		if !exists {
			p.Servers = append(p.Servers, PreviewServer{Name: name, State: "missing"})
			p.Partial = true
			continue
		}
		if !srv.IsEnabled() {
			p.Servers = append(p.Servers, PreviewServer{Name: name, State: "disabled"})
			continue
		}
		entry, ok := cache.Entry(name)
		if !ok {
			p.Servers = append(p.Servers, PreviewServer{Name: name, State: "uncached"})
			p.Partial = true
			continue
		}
		state := PreviewServer{Name: name, State: "cached"}
		if !entry.UpdatedAt.IsZero() {
			state.DiscoveredAt = &entry.UpdatedAt
		}
		p.Servers = append(p.Servers, state)
		cached := entry.Tools
		// Match the live catalog's last definition per tool and sorted order.
		byName := make(map[string]config.CachedTool, len(cached))
		for _, tool := range cached {
			byName[tool.Name] = tool
		}
		for _, key := range slices.Sorted(maps.Keys(byName)) {
			t := byName[key]
			if allowed, reason := IsToolAllowed(cfg, namespace, name, key); !allowed {
				p.Denied = append(p.Denied, DeniedTool{name + "." + key, reason})
				continue
			}
			tool := exposeTool(name, AggregatedTool{origName: key, serverName: name, serverID: name, Title: t.Title, Description: t.Description,
				InputSchema: t.InputSchema, OutputSchema: t.OutputSchema, Annotations: t.Annotations, Icons: t.Icons, Meta: t.Meta, Extra: t.Extra})
			p.Available = append(p.Available, tool.Name)
			p.Tools = append(p.Tools, tool)
		}
	}
	// Count the same serialized JSON array for both estimates, including
	// wrapper schemas and their embedded listing. No downstream call costs.
	codec, err := tokenizer.Get(tokenizer.Cl100kBase)
	if err != nil {
		return p, err
	}
	count := func(tools []AggregatedTool) (int, error) {
		raw, err := json.Marshal(tools)
		if err != nil {
			return 0, err
		}
		tokens, _, err := codec.Encode(string(raw))
		return len(tokens), err
	}
	p.FullTokens, err = count(p.Tools)
	if err != nil {
		return p, err
	}
	p.ExposedTokens = p.FullTokens
	if level.Enabled() {
		p.Compression = string(level)
		p.Tools = toolSurface(level, p.Tools)
		p.ExposedTokens, err = count(p.Tools)
	}
	return p, err
}
