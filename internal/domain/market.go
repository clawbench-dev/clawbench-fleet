package domain

import "encoding/json"

// Market resource kinds hosted by the platform.
const (
	MarketKindApps      = "apps"
	MarketKindSkills    = "skills"
	MarketKindMCP       = "mcp"
	MarketKindWorkflows = "workflows"
)

// MarketKinds lists every hosted kind in display order.
var MarketKinds = []string{MarketKindApps, MarketKindSkills, MarketKindMCP, MarketKindWorkflows}

// MarketItem is one hosted resource (an app, a skill, an MCP definition or a
// workflow). The scalar fields describe the latest uploaded version; Versions
// carries the full history and is only filled in on the detail endpoint.
type MarketItem struct {
	Kind         string          `json:"kind"`
	ID           string          `json:"id"`
	Name         string          `json:"name"`
	Description  string          `json:"description"`
	Publisher    string          `json:"publisher"`
	Icon         string          `json:"icon"`
	Version      string          `json:"version"`
	SHA256       string          `json:"sha256"`
	SizeBytes    int64           `json:"size_bytes"`
	Capabilities []string        `json:"capabilities"`
	Categories   []string        `json:"categories"`
	Server       json.RawMessage `json:"server,omitempty"`
	// Preview is the parsed summary of the latest version (see
	// internal/fleet/market_preview.go). It lets the admin page show what a
	// package contains without downloading and unpacking it again.
	Preview json.RawMessage `json:"preview,omitempty"`
	// Downloads counts how many times the latest version's package was
	// downloaded (tenant instances and the admin page both count).
	Downloads int64           `json:"downloads"`
	CreatedAt string          `json:"created_at"`
	UpdatedAt string          `json:"updated_at"`
	Versions  []MarketVersion `json:"versions,omitempty"`
}

// MarketVersion is one uploaded version of a market item.
type MarketVersion struct {
	Version      string          `json:"version"`
	SHA256       string          `json:"sha256"`
	SizeBytes    int64           `json:"size_bytes"`
	Capabilities []string        `json:"capabilities,omitempty"`
	Server       string          `json:"-"`
	Preview      json.RawMessage `json:"preview,omitempty"`
	FilePath     string          `json:"-"`
	UploadedAt   string          `json:"uploaded_at"`
}

// MarketListResult is what the admin list endpoint returns.
type MarketListResult struct {
	Items []MarketItem `json:"items"`
}
