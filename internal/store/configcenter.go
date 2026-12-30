package store

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"clawbench-fleet/internal/domain"
)

// LoadConfigCenterDraft returns the saved draft config, or an empty map when
// nothing has been saved yet.
func (s *Store) LoadConfigCenterDraft() (map[string]any, string, error) {
	var raw, updatedAt string
	err := s.db.QueryRow(`SELECT config_json, updated_at FROM config_center_draft WHERE id=1`).Scan(&raw, &updatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return map[string]any{}, "", nil
	}
	if err != nil {
		return nil, "", err
	}
	cfg := map[string]any{}
	if uErr := json.Unmarshal([]byte(raw), &cfg); uErr != nil {
		return nil, updatedAt, fmt.Errorf("config center draft is corrupted: %w", uErr)
	}
	return cfg, updatedAt, nil
}

func (s *Store) SaveConfigCenterDraft(cfg map[string]any) error {
	if cfg == nil {
		cfg = map[string]any{}
	}
	data, err := json.Marshal(cfg)
	if err != nil {
		return err
	}
	_, err = s.db.Exec(`INSERT INTO config_center_draft(id, config_json, updated_at) VALUES(1, ?, ?)
		ON CONFLICT(id) DO UPDATE SET config_json=excluded.config_json, updated_at=excluded.updated_at`,
		string(data), time.Now().Format(time.RFC3339))
	return err
}

// InsertConfigCenterVersion stores a new published version. The version
// number is assigned here so callers cannot race on it.
func (s *Store) InsertConfigCenterVersion(cfg map[string]any, actor, note string) (domain.ConfigCenterVersion, error) {
	if cfg == nil {
		cfg = map[string]any{}
	}
	data, err := json.Marshal(cfg)
	if err != nil {
		return domain.ConfigCenterVersion{}, err
	}
	now := time.Now().Format(time.RFC3339)
	// Version assignment and insert are one statement so two concurrent
	// publishes cannot both compute the same MAX(version)+1.
	var next int
	if err := s.db.QueryRow(`INSERT INTO config_center_versions(version, config_json, published_at, published_by, note)
		VALUES((SELECT COALESCE(MAX(version), 0) + 1 FROM config_center_versions), ?, ?, ?, ?)
		RETURNING version`,
		string(data), now, actor, note).Scan(&next); err != nil {
		return domain.ConfigCenterVersion{}, err
	}
	return domain.ConfigCenterVersion{Version: next, PublishedAt: now, PublishedBy: actor, Note: note, Config: cfg}, nil
}

func (s *Store) scanConfigCenterVersion(scanner interface{ Scan(...any) error }) (domain.ConfigCenterVersion, error) {
	var v domain.ConfigCenterVersion
	var raw string
	if err := scanner.Scan(&v.Version, &raw, &v.PublishedAt, &v.PublishedBy, &v.Note); err != nil {
		return domain.ConfigCenterVersion{}, err
	}
	v.Config = map[string]any{}
	if err := json.Unmarshal([]byte(raw), &v.Config); err != nil {
		return domain.ConfigCenterVersion{}, fmt.Errorf("config center version %d is corrupted: %w", v.Version, err)
	}
	return v, nil
}

// LatestConfigCenterVersion returns the newest published version.
func (s *Store) LatestConfigCenterVersion() (domain.ConfigCenterVersion, bool, error) {
	row := s.db.QueryRow(`SELECT version, config_json, published_at, published_by, note
		FROM config_center_versions ORDER BY version DESC LIMIT 1`)
	v, err := s.scanConfigCenterVersion(row)
	if errors.Is(err, sql.ErrNoRows) {
		return domain.ConfigCenterVersion{}, false, nil
	}
	if err != nil {
		return domain.ConfigCenterVersion{}, false, err
	}
	return v, true, nil
}

// ConfigCenterVersionByNumber returns one published version.
func (s *Store) ConfigCenterVersionByNumber(version int) (domain.ConfigCenterVersion, bool, error) {
	row := s.db.QueryRow(`SELECT version, config_json, published_at, published_by, note
		FROM config_center_versions WHERE version=?`, version)
	v, err := s.scanConfigCenterVersion(row)
	if errors.Is(err, sql.ErrNoRows) {
		return domain.ConfigCenterVersion{}, false, nil
	}
	if err != nil {
		return domain.ConfigCenterVersion{}, false, err
	}
	return v, true, nil
}

// ListConfigCenterVersions returns published versions newest first.
func (s *Store) ListConfigCenterVersions() ([]domain.ConfigCenterVersion, error) {
	rows, err := s.db.Query(`SELECT version, config_json, published_at, published_by, note
		FROM config_center_versions ORDER BY version DESC`)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := []domain.ConfigCenterVersion{}
	for rows.Next() {
		v, sErr := s.scanConfigCenterVersion(rows)
		if sErr != nil {
			return nil, sErr
		}
		out = append(out, v)
	}
	return out, rows.Err()
}

// LoadConfigCenterUserConfig returns one identity's override config.
func (s *Store) LoadConfigCenterUserConfig(identity string) (domain.ConfigCenterUserConfig, bool, error) {
	var raw, updatedAt string
	err := s.db.QueryRow(`SELECT config_json, updated_at FROM config_center_user_configs WHERE identity=?`, identity).Scan(&raw, &updatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return domain.ConfigCenterUserConfig{}, false, nil
	}
	if err != nil {
		return domain.ConfigCenterUserConfig{}, false, err
	}
	cfg := map[string]any{}
	if uErr := json.Unmarshal([]byte(raw), &cfg); uErr != nil {
		return domain.ConfigCenterUserConfig{}, false, fmt.Errorf("user config for %q is corrupted: %w", identity, uErr)
	}
	return domain.ConfigCenterUserConfig{Identity: identity, Config: cfg, UpdatedAt: updatedAt}, true, nil
}

func (s *Store) SaveConfigCenterUserConfig(identity string, cfg map[string]any) error {
	if cfg == nil {
		cfg = map[string]any{}
	}
	data, err := json.Marshal(cfg)
	if err != nil {
		return err
	}
	_, err = s.db.Exec(`INSERT INTO config_center_user_configs(identity, config_json, updated_at) VALUES(?, ?, ?)
		ON CONFLICT(identity) DO UPDATE SET config_json=excluded.config_json, updated_at=excluded.updated_at`,
		identity, string(data), time.Now().Format(time.RFC3339))
	return err
}

func (s *Store) DeleteConfigCenterUserConfig(identity string) error {
	_, err := s.db.Exec(`DELETE FROM config_center_user_configs WHERE identity=?`, identity)
	return err
}

func (s *Store) ListConfigCenterUserConfigs() ([]domain.ConfigCenterUserConfig, error) {
	rows, err := s.db.Query(`SELECT identity, config_json, updated_at FROM config_center_user_configs ORDER BY identity`)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := []domain.ConfigCenterUserConfig{}
	for rows.Next() {
		var u domain.ConfigCenterUserConfig
		var raw string
		if sErr := rows.Scan(&u.Identity, &raw, &u.UpdatedAt); sErr != nil {
			return nil, sErr
		}
		u.Config = map[string]any{}
		if uErr := json.Unmarshal([]byte(raw), &u.Config); uErr != nil {
			return nil, fmt.Errorf("user config for %q is corrupted: %w", u.Identity, uErr)
		}
		out = append(out, u)
	}
	return out, rows.Err()
}

// UpsertConfigCenterUserProfile stores the directory snapshot reported by an
// instance at login. The directory is the source of truth, so a later report
// replaces the earlier snapshot.
func (s *Store) UpsertConfigCenterUserProfile(p domain.ConfigCenterUserProfile) error {
	now := time.Now().Format(time.RFC3339)
	if strings.TrimSpace(p.UpdatedAt) == "" {
		p.UpdatedAt = now
	}
	_, err := s.db.Exec(`INSERT INTO config_center_user_profiles
		(identity, username, display_name, email, department, employee_id, title, source, verified_at, updated_at)
		VALUES(?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(identity) DO UPDATE SET
			username=excluded.username, display_name=excluded.display_name,
			email=excluded.email, department=excluded.department,
			employee_id=excluded.employee_id, title=excluded.title,
			source=excluded.source, verified_at=excluded.verified_at,
			updated_at=excluded.updated_at`,
		p.Identity, p.Username, p.DisplayName, p.Email, p.Department, p.EmployeeID, p.Title, p.Source, p.VerifiedAt, p.UpdatedAt)
	return err
}

func scanConfigCenterUserProfile(scanner interface{ Scan(...any) error }) (domain.ConfigCenterUserProfile, error) {
	var p domain.ConfigCenterUserProfile
	err := scanner.Scan(&p.Identity, &p.Username, &p.DisplayName, &p.Email, &p.Department, &p.EmployeeID, &p.Title, &p.Source, &p.VerifiedAt, &p.UpdatedAt)
	return p, err
}

// LoadConfigCenterUserProfile returns one identity's directory snapshot.
func (s *Store) LoadConfigCenterUserProfile(identity string) (domain.ConfigCenterUserProfile, bool, error) {
	row := s.db.QueryRow(`SELECT identity, username, display_name, email, department, employee_id, title, source, verified_at, updated_at
		FROM config_center_user_profiles WHERE identity=?`, identity)
	p, err := scanConfigCenterUserProfile(row)
	if errors.Is(err, sql.ErrNoRows) {
		return domain.ConfigCenterUserProfile{}, false, nil
	}
	if err != nil {
		return domain.ConfigCenterUserProfile{}, false, err
	}
	return p, true, nil
}

// ListConfigCenterUserProfiles returns every reported profile ordered by identity.
func (s *Store) ListConfigCenterUserProfiles() ([]domain.ConfigCenterUserProfile, error) {
	rows, err := s.db.Query(`SELECT identity, username, display_name, email, department, employee_id, title, source, verified_at, updated_at
		FROM config_center_user_profiles ORDER BY identity`)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := []domain.ConfigCenterUserProfile{}
	for rows.Next() {
		p, sErr := scanConfigCenterUserProfile(rows)
		if sErr != nil {
			return nil, sErr
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

// CreateConfigCenterInstance registers a new instance with the hash of the
// token the config center issued.
func (s *Store) CreateConfigCenterInstance(inst domain.ConfigCenterInstance, tokenHash string) error {
	now := time.Now().Format(time.RFC3339)
	if inst.FirstSeenAt == "" {
		inst.FirstSeenAt = now
	}
	if inst.LastSeenAt == "" {
		inst.LastSeenAt = now
	}
	meta, err := json.Marshal(inst.Meta)
	if err != nil {
		return err
	}
	if len(inst.Meta) == 0 {
		meta = []byte("{}")
	}
	_, err = s.db.Exec(`INSERT INTO config_center_instances
		(instance_id, name, hostname, version, applied_config_version, token_hash, first_seen_at, last_seen_at, meta_json)
		VALUES(?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		inst.InstanceID, inst.Name, inst.Hostname, inst.Version, inst.AppliedConfigVersion,
		tokenHash, inst.FirstSeenAt, inst.LastSeenAt, string(meta))
	return err
}

// LoadConfigCenterInstance returns one instance and its token hash.
func (s *Store) LoadConfigCenterInstance(id string) (domain.ConfigCenterInstance, string, bool, error) {
	var inst domain.ConfigCenterInstance
	var raw, tokenHash string
	err := s.db.QueryRow(`SELECT instance_id, name, hostname, version, applied_config_version, token_hash, first_seen_at, last_seen_at, meta_json
		FROM config_center_instances WHERE instance_id=?`, id).
		Scan(&inst.InstanceID, &inst.Name, &inst.Hostname, &inst.Version, &inst.AppliedConfigVersion, &tokenHash, &inst.FirstSeenAt, &inst.LastSeenAt, &raw)
	if errors.Is(err, sql.ErrNoRows) {
		return domain.ConfigCenterInstance{}, "", false, nil
	}
	if err != nil {
		return domain.ConfigCenterInstance{}, "", false, err
	}
	inst.Meta = map[string]any{}
	if raw != "" && raw != "{}" {
		if uErr := json.Unmarshal([]byte(raw), &inst.Meta); uErr != nil {
			return domain.ConfigCenterInstance{}, "", false, fmt.Errorf("instance %q metadata is corrupted: %w", id, uErr)
		}
	}
	return inst, tokenHash, true, nil
}

// UpdateConfigCenterInstanceHeartbeat refreshes an existing instance's
// reported fields and last-seen timestamp.
func (s *Store) UpdateConfigCenterInstanceHeartbeat(inst domain.ConfigCenterInstance) error {
	now := time.Now().Format(time.RFC3339)
	meta, err := json.Marshal(inst.Meta)
	if err != nil {
		return err
	}
	if len(inst.Meta) == 0 {
		meta = []byte("{}")
	}
	_, err = s.db.Exec(`UPDATE config_center_instances
		SET name=?, hostname=?, version=?, applied_config_version=?, last_seen_at=?, meta_json=?
		WHERE instance_id=?`,
		inst.Name, inst.Hostname, inst.Version, inst.AppliedConfigVersion, now, string(meta), inst.InstanceID)
	return err
}

// ListConfigCenterInstances returns every registered instance, newest
// heartbeat first.
func (s *Store) ListConfigCenterInstances() ([]domain.ConfigCenterInstance, error) {
	rows, err := s.db.Query(`SELECT instance_id, name, hostname, version, applied_config_version, first_seen_at, last_seen_at, meta_json
		FROM config_center_instances ORDER BY last_seen_at DESC, instance_id`)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := []domain.ConfigCenterInstance{}
	for rows.Next() {
		var inst domain.ConfigCenterInstance
		var raw string
		if sErr := rows.Scan(&inst.InstanceID, &inst.Name, &inst.Hostname, &inst.Version, &inst.AppliedConfigVersion, &inst.FirstSeenAt, &inst.LastSeenAt, &raw); sErr != nil {
			return nil, sErr
		}
		inst.Meta = map[string]any{}
		if raw != "" && raw != "{}" {
			if uErr := json.Unmarshal([]byte(raw), &inst.Meta); uErr != nil {
				return nil, fmt.Errorf("instance %q metadata is corrupted: %w", inst.InstanceID, uErr)
			}
		}
		out = append(out, inst)
	}
	return out, rows.Err()
}

// DeleteConfigCenterInstance removes a registration; the instance will
// re-register on its next heartbeat.
func (s *Store) DeleteConfigCenterInstance(id string) error {
	_, err := s.db.Exec(`DELETE FROM config_center_instances WHERE instance_id=?`, id)
	return err
}
