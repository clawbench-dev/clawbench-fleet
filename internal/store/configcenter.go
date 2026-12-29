package store

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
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
	defer rows.Close()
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
	defer rows.Close()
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
