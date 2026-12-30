package store

import (
	"database/sql"
	"encoding/json"
	"errors"

	"clawbench-fleet/internal/domain"
)

// ErrMarketVersionExists is returned when the same kind/id/version is uploaded
// twice. Replacing an existing version silently would make every instance that
// already installed it miss the update.
var ErrMarketVersionExists = errors.New("market version already exists")

func (s *Store) SaveMarketVersion(item domain.MarketItem, ver domain.MarketVersion) error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()

	var existing int64
	err = tx.QueryRow(`SELECT id FROM market_versions WHERE kind=? AND item_id=? AND version=?`,
		item.Kind, item.ID, ver.Version).Scan(&existing)
	if err == nil {
		return ErrMarketVersionExists
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return err
	}

	at := now()
	categories, err := json.Marshal(nonNilMarketStrings(item.Categories))
	if err != nil {
		return err
	}
	if _, execErr := tx.Exec(`INSERT INTO market_items(kind, id, name, description, publisher, icon, categories, created_at, updated_at)
		VALUES(?,?,?,?,?,?,?,?,?)
		ON CONFLICT(kind, id) DO UPDATE SET
			name=excluded.name, description=excluded.description, publisher=excluded.publisher,
			icon=excluded.icon, categories=excluded.categories, updated_at=excluded.updated_at`,
		item.Kind, item.ID, item.Name, item.Description, item.Publisher, item.Icon, string(categories), at, at); execErr != nil {
		return execErr
	}
	caps, err := json.Marshal(nonNilMarketStrings(ver.Capabilities))
	if err != nil {
		return err
	}
	if ver.UploadedAt == "" {
		ver.UploadedAt = at
	}
	if _, err := tx.Exec(`INSERT INTO market_versions(kind, item_id, version, sha256, size_bytes, file_path, capabilities, server_json, preview_json, uploaded_at)
		VALUES(?,?,?,?,?,?,?,?,?,?)`,
		item.Kind, item.ID, ver.Version, ver.SHA256, ver.SizeBytes, ver.FilePath, string(caps), ver.Server, string(ver.Preview), ver.UploadedAt); err != nil {
		return err
	}
	return tx.Commit()
}

func (s *Store) ListMarketItems(kind string) ([]domain.MarketItem, error) {
	rows, err := s.db.Query(`SELECT i.kind, i.id, i.name, i.description, i.publisher, i.icon, i.categories,
			i.created_at, i.updated_at, i.downloads,
			v.version, v.sha256, v.size_bytes, v.capabilities, v.server_json, v.preview_json, v.uploaded_at
		FROM market_items i
		JOIN market_versions v ON v.id = (
			SELECT id FROM market_versions WHERE kind=i.kind AND item_id=i.id ORDER BY id DESC LIMIT 1
		)
		WHERE i.kind=?
		ORDER BY i.updated_at DESC, i.id`, kind)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := []domain.MarketItem{}
	for rows.Next() {
		var it domain.MarketItem
		var categories, caps, server, preview, uploaded string
		if err := rows.Scan(&it.Kind, &it.ID, &it.Name, &it.Description, &it.Publisher, &it.Icon, &categories,
			&it.CreatedAt, &it.UpdatedAt, &it.Downloads,
			&it.Version, &it.SHA256, &it.SizeBytes, &caps, &server, &preview, &uploaded); err != nil {
			return nil, err
		}
		it.Categories = decodeMarketStrings(categories)
		it.Capabilities = decodeMarketStrings(caps)
		if server != "" {
			it.Server = json.RawMessage(server)
		}
		if preview != "" {
			it.Preview = json.RawMessage(preview)
		}
		out = append(out, it)
	}
	return out, rows.Err()
}

func (s *Store) GetMarketItem(kind, id string) (*domain.MarketItem, error) {
	var it domain.MarketItem
	var categories string
	err := s.db.QueryRow(`SELECT kind, id, name, description, publisher, icon, categories, downloads, created_at, updated_at
		FROM market_items WHERE kind=? AND id=?`, kind, id).
		Scan(&it.Kind, &it.ID, &it.Name, &it.Description, &it.Publisher, &it.Icon, &categories, &it.Downloads, &it.CreatedAt, &it.UpdatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	it.Categories = decodeMarketStrings(categories)
	versions, err := s.marketVersions(kind, id)
	if err != nil {
		return nil, err
	}
	if len(versions) == 0 {
		return nil, ErrNotFound
	}
	it.Versions = versions
	latest := versions[0]
	it.Version = latest.Version
	it.SHA256 = latest.SHA256
	it.SizeBytes = latest.SizeBytes
	it.Capabilities = latest.Capabilities
	if latest.Server != "" {
		it.Server = json.RawMessage(latest.Server)
	}
	it.Preview = latest.Preview
	return &it, nil
}

func (s *Store) GetMarketVersion(kind, id, version string) (*domain.MarketVersion, error) {
	query := `SELECT version, sha256, size_bytes, file_path, capabilities, server_json, preview_json, uploaded_at
		FROM market_versions WHERE kind=? AND item_id=?`
	args := []any{kind, id}
	if version == "" {
		query += ` ORDER BY id DESC LIMIT 1`
	} else {
		query += ` AND version=? ORDER BY id DESC LIMIT 1`
		args = append(args, version)
	}
	var v domain.MarketVersion
	var caps, preview string
	err := s.db.QueryRow(query, args...).Scan(&v.Version, &v.SHA256, &v.SizeBytes, &v.FilePath, &caps, &v.Server, &preview, &v.UploadedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	v.Capabilities = decodeMarketStrings(caps)
	if preview != "" {
		v.Preview = json.RawMessage(preview)
	}
	return &v, nil
}

func (s *Store) DeleteMarketItem(kind, id string) ([]domain.MarketVersion, error) {
	versions, err := s.marketVersions(kind, id)
	if err != nil {
		return nil, err
	}
	if len(versions) == 0 {
		return nil, ErrNotFound
	}
	tx, err := s.db.Begin()
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback() }()
	if _, err := tx.Exec(`DELETE FROM market_versions WHERE kind=? AND item_id=?`, kind, id); err != nil {
		return nil, err
	}
	if _, err := tx.Exec(`DELETE FROM market_items WHERE kind=? AND id=?`, kind, id); err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return versions, nil
}

func (s *Store) marketVersions(kind, id string) ([]domain.MarketVersion, error) {
	rows, err := s.db.Query(`SELECT version, sha256, size_bytes, file_path, capabilities, server_json, preview_json, uploaded_at
		FROM market_versions WHERE kind=? AND item_id=? ORDER BY id DESC`, kind, id)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var out []domain.MarketVersion
	for rows.Next() {
		var v domain.MarketVersion
		var caps, preview string
		if err := rows.Scan(&v.Version, &v.SHA256, &v.SizeBytes, &v.FilePath, &caps, &v.Server, &preview, &v.UploadedAt); err != nil {
			return nil, err
		}
		v.Capabilities = decodeMarketStrings(caps)
		if preview != "" {
			v.Preview = json.RawMessage(preview)
		}
		out = append(out, v)
	}
	return out, rows.Err()
}

// AddMarketDownload increments the download counter of one item. It never
// fails the download itself: the count is a statistic, not state the caller
// needs back.
func (s *Store) AddMarketDownload(kind, id string) error {
	_, err := s.db.Exec(`UPDATE market_items SET downloads = downloads + 1 WHERE kind=? AND id=?`, kind, id)
	return err
}

func decodeMarketStrings(raw string) []string {
	if raw == "" {
		return []string{}
	}
	var out []string
	if err := json.Unmarshal([]byte(raw), &out); err != nil || out == nil {
		return []string{}
	}
	return out
}

func nonNilMarketStrings(in []string) []string {
	if in == nil {
		return []string{}
	}
	return in
}
