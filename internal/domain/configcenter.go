package domain

// ConfigCenterBootstrap is what a Clawbench instance pulls at startup and on
// manual sync. Config is the nested config object (same shape as config.yaml).
type ConfigCenterBootstrap struct {
	Version   int            `json:"version"`
	UpdatedAt string         `json:"updated_at"`
	Config    map[string]any `json:"config"`
}

// ConfigCenterVersion is one published snapshot of the enterprise config.
type ConfigCenterVersion struct {
	Version     int            `json:"version"`
	PublishedAt string         `json:"published_at"`
	PublishedBy string         `json:"published_by"`
	Note        string         `json:"note"`
	Config      map[string]any `json:"config,omitempty"`
}

// ConfigCenterUserConfig is the per-identity override applied after sign-in.
type ConfigCenterUserConfig struct {
	Identity  string         `json:"identity"`
	Config    map[string]any `json:"config"`
	UpdatedAt string         `json:"updated_at"`
}
