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

// ConfigCenterUserProfile is the read-only snapshot of an employee reported by
// an instance when that employee signs in through the enterprise directory.
type ConfigCenterUserProfile struct {
	Identity    string `json:"identity"`
	Username    string `json:"username"`
	DisplayName string `json:"display_name"`
	Email       string `json:"email"`
	Department  string `json:"department"`
	EmployeeID  string `json:"employee_id"`
	Title       string `json:"title"`
	Source      string `json:"source"`
	VerifiedAt  string `json:"verified_at"`
	UpdatedAt   string `json:"updated_at"`
}

// ConfigCenterInstance is a Clawbench instance registered with the config
// center through its heartbeat.
type ConfigCenterInstance struct {
	InstanceID           string         `json:"instance_id"`
	Name                 string         `json:"name"`
	Hostname             string         `json:"hostname"`
	Version              string         `json:"version"`
	AppliedConfigVersion int            `json:"applied_config_version"`
	FirstSeenAt          string         `json:"first_seen_at"`
	LastSeenAt           string         `json:"last_seen_at"`
	Online               bool           `json:"online"`
	Meta                 map[string]any `json:"meta,omitempty"`
}
