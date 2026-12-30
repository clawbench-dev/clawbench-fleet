package fleet

import (
	"encoding/json"
	"net/url"
	"strings"

	"clawbench-fleet/internal/domain"
	"clawbench-fleet/internal/store"
)

// AppIndex is the clawbench-app-index format served to tenant instances.
type AppIndex struct {
	SchemaVersion int             `json:"schemaVersion"`
	Name          string          `json:"name"`
	Apps          []AppIndexEntry `json:"apps"`
}

// AppIndexEntry is one app in AppIndex.
type AppIndexEntry struct {
	ID                 string          `json:"id"`
	Name               string          `json:"name"`
	Description        string          `json:"description"`
	Version            string          `json:"version"`
	Author             string          `json:"author"`
	Icon               string          `json:"icon"`
	ZipURL             string          `json:"zipUrl"`
	SHA256             string          `json:"sha256"`
	Size               int64           `json:"size"`
	MinPlatformVersion string          `json:"minPlatformVersion"`
	Homepage           string          `json:"homepage"`
	Categories         []string        `json:"categories"`
	Capabilities       []string        `json:"capabilities"`
	Preview            json.RawMessage `json:"preview,omitempty"`
}

// AppsIndex builds the app index from the hosted app packages.
func (s *Service) AppsIndex(baseURL string) (*AppIndex, error) {
	items, err := s.Store.ListMarketItems(domain.MarketKindApps)
	if err != nil {
		return nil, err
	}
	idx := &AppIndex{SchemaVersion: 1, Name: MarketSourceName, Apps: make([]AppIndexEntry, 0, len(items))}
	base := strings.TrimRight(baseURL, "/")
	for _, it := range items {
		idx.Apps = append(idx.Apps, AppIndexEntry{
			ID:           it.ID,
			Name:         it.Name,
			Description:  it.Description,
			Version:      it.Version,
			Author:       it.Publisher,
			Icon:         it.Icon,
			ZipURL:       base + "/market/apps/packages/" + url.PathEscape(it.ID) + "/" + url.PathEscape(it.Version),
			SHA256:       it.SHA256,
			Size:         it.SizeBytes,
			Categories:   it.Categories,
			Capabilities: it.Capabilities,
			Preview:      it.Preview,
		})
	}
	return idx, nil
}

// SkillIndex is the clawbench-skill-index format served to tenant instances.
type SkillIndex struct {
	SchemaVersion int               `json:"schemaVersion"`
	Name          string            `json:"name"`
	Skills        []SkillIndexEntry `json:"skills"`
}

// SkillIndexEntry is one skill in SkillIndex.
type SkillIndexEntry struct {
	ID          string          `json:"id"`
	Name        string          `json:"name"`
	Description string          `json:"description"`
	Version     string          `json:"version"`
	Publisher   string          `json:"publisher"`
	Icon        string          `json:"icon"`
	ZipURL      string          `json:"zipUrl"`
	SHA256      string          `json:"sha256"`
	Size        int64           `json:"size"`
	Categories  []string        `json:"categories"`
	Preview     json.RawMessage `json:"preview,omitempty"`
}

// SkillsIndex builds the skill index from the hosted skill packages.
func (s *Service) SkillsIndex(baseURL string) (*SkillIndex, error) {
	items, err := s.Store.ListMarketItems(domain.MarketKindSkills)
	if err != nil {
		return nil, err
	}
	idx := &SkillIndex{SchemaVersion: 1, Name: MarketSourceName, Skills: make([]SkillIndexEntry, 0, len(items))}
	base := strings.TrimRight(baseURL, "/")
	for _, it := range items {
		idx.Skills = append(idx.Skills, SkillIndexEntry{
			ID:          it.ID,
			Name:        it.Name,
			Description: it.Description,
			Version:     it.Version,
			Publisher:   it.Publisher,
			Icon:        it.Icon,
			ZipURL:      base + "/market/skills/packages/" + url.PathEscape(it.ID) + "/" + url.PathEscape(it.Version),
			SHA256:      it.SHA256,
			Size:        it.SizeBytes,
			Categories:  it.Categories,
			Preview:     it.Preview,
		})
	}
	return idx, nil
}

// MCPServers builds the MCP registry list response (v0.1 shape).
func (s *Service) MCPServers(search string, limit int) (map[string]any, error) {
	if limit <= 0 {
		limit = 50
	}
	if limit > 100 {
		limit = 100
	}
	items, err := s.Store.ListMarketItems(domain.MarketKindMCP)
	if err != nil {
		return nil, err
	}
	needle := strings.ToLower(strings.TrimSpace(search))
	servers := make([]map[string]any, 0, len(items))
	for _, it := range items {
		if needle != "" && !strings.Contains(strings.ToLower(it.ID+" "+it.Name+" "+it.Description), needle) {
			continue
		}
		if len(it.Server) == 0 {
			continue
		}
		servers = append(servers, map[string]any{
			"server": it.Server,
			"_meta": map[string]any{
				"io.modelcontextprotocol.registry/official": map[string]any{"isLatest": true},
			},
		})
		if len(servers) >= limit {
			break
		}
	}
	return map[string]any{
		"servers":  servers,
		"metadata": map[string]any{"nextCursor": ""},
	}, nil
}

// MCPServerDetail returns the latest server.json for one MCP entry.
func (s *Service) MCPServerDetail(name string) (map[string]any, error) {
	v, err := s.Store.GetMarketVersion(domain.MarketKindMCP, name, "")
	if err != nil {
		return nil, err
	}
	if v.Server == "" {
		return nil, store.ErrNotFound
	}
	return map[string]any{"server": json.RawMessage(v.Server)}, nil
}

// WorkflowIndex is the clawbench-workflow-index format served to tenant
// instances: the hosted workflows, each pointing at its zip package.
type WorkflowIndex struct {
	SchemaVersion int                  `json:"schemaVersion"`
	Name          string               `json:"name"`
	Workflows     []WorkflowIndexEntry `json:"workflows"`
}

// WorkflowIndexEntry is one workflow in WorkflowIndex. Preview carries the
// parsed steps and prompts so the tenant market can show a preview without
// downloading the package.
type WorkflowIndexEntry struct {
	ID          string          `json:"id"`
	Name        string          `json:"name"`
	Description string          `json:"description"`
	Version     string          `json:"version"`
	Publisher   string          `json:"publisher"`
	Icon        string          `json:"icon"`
	ZipURL      string          `json:"zipUrl"`
	SHA256      string          `json:"sha256"`
	Size        int64           `json:"size"`
	Categories  []string        `json:"categories"`
	Preview     json.RawMessage `json:"preview,omitempty"`
}

// WorkflowsIndex builds the workflow index from the hosted workflow packages.
func (s *Service) WorkflowsIndex(baseURL string) (*WorkflowIndex, error) {
	items, err := s.Store.ListMarketItems(domain.MarketKindWorkflows)
	if err != nil {
		return nil, err
	}
	idx := &WorkflowIndex{SchemaVersion: 1, Name: MarketSourceName, Workflows: make([]WorkflowIndexEntry, 0, len(items))}
	base := strings.TrimRight(baseURL, "/")
	for _, it := range items {
		idx.Workflows = append(idx.Workflows, WorkflowIndexEntry{
			ID:          it.ID,
			Name:        it.Name,
			Description: it.Description,
			Version:     it.Version,
			Publisher:   it.Publisher,
			Icon:        it.Icon,
			ZipURL:      base + "/market/workflows/packages/" + url.PathEscape(it.ID) + "/" + url.PathEscape(it.Version),
			SHA256:      it.SHA256,
			Size:        it.SizeBytes,
			Categories:  it.Categories,
			Preview:     it.Preview,
		})
	}
	return idx, nil
}
