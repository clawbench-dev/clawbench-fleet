package configcenter

import (
	"errors"
	"log"
	"sort"
	"strings"

	"clawbench-fleet/internal/domain"
	"clawbench-fleet/internal/store"
)

// ErrNoPublished is returned when nothing has been published yet.
var ErrNoPublished = errors.New("配置中心还没有发布过配置")

// ErrVersionNotFound is returned when a rollback names a version that does
// not exist.
var ErrVersionNotFound = errors.New("找不到这个版本")

// Service owns the enterprise config center data. It deliberately knows
// nothing about tenants: any Clawbench instance that has the address can pull
// the same config.
type Service struct {
	Store *store.Store
}

func New(st *store.Store) *Service {
	return &Service{Store: st}
}

func (s *Service) Draft() (map[string]any, string, error) {
	return s.Store.LoadConfigCenterDraft()
}

func (s *Service) SaveDraft(cfg map[string]any) error {
	if err := ValidateConfig(cfg); err != nil {
		return err
	}
	return s.Store.SaveConfigCenterDraft(cfg)
}

// Publish validates the draft (or the supplied config) and stores it as a new
// version. Passing nil publishes the saved draft.
func (s *Service) Publish(cfg map[string]any, actor, note string) (domain.ConfigCenterVersion, error) {
	if cfg == nil {
		draft, _, err := s.Store.LoadConfigCenterDraft()
		if err != nil {
			return domain.ConfigCenterVersion{}, err
		}
		cfg = draft
	}
	if err := ValidateConfig(cfg); err != nil {
		return domain.ConfigCenterVersion{}, err
	}
	return s.Store.InsertConfigCenterVersion(cfg, actor, strings.TrimSpace(note))
}

// Current returns the newest published version.
func (s *Service) Current() (domain.ConfigCenterVersion, error) {
	v, ok, err := s.Store.LatestConfigCenterVersion()
	if err != nil {
		return domain.ConfigCenterVersion{}, err
	}
	if !ok {
		return domain.ConfigCenterVersion{}, ErrNoPublished
	}
	return v, nil
}

func (s *Service) Versions() ([]domain.ConfigCenterVersion, error) {
	return s.Store.ListConfigCenterVersions()
}

// Rollback republishes an older version's content as a new version so the
// history stays append-only.
func (s *Service) Rollback(version int, actor string) (domain.ConfigCenterVersion, error) {
	v, ok, err := s.Store.ConfigCenterVersionByNumber(version)
	if err != nil {
		return domain.ConfigCenterVersion{}, err
	}
	if !ok {
		return domain.ConfigCenterVersion{}, ErrVersionNotFound
	}
	// An older published version could predate a tightening of the allowed
	// key set; republishing it must not put an invalid config back in service.
	if err := ValidateConfig(v.Config); err != nil {
		return domain.ConfigCenterVersion{}, err
	}
	return s.Store.InsertConfigCenterVersion(v.Config, actor, "回滚到版本 "+itoa(version))
}

// DefaultIdentity is the reserved per-user config row applied to identities
// that have no specific override (design §4.6: 默认（无专属配置的用户）).
const DefaultIdentity = "default"

func (s *Service) UserConfig(identity string) (domain.ConfigCenterUserConfig, bool, error) {
	identity = strings.TrimSpace(identity)
	if identity == "" {
		return domain.ConfigCenterUserConfig{}, false, nil
	}
	u, ok, err := s.Store.LoadConfigCenterUserConfig(identity)
	if err != nil {
		return domain.ConfigCenterUserConfig{}, false, err
	}
	if ok || identity == DefaultIdentity {
		return u, ok, nil
	}
	def, ok, err := s.Store.LoadConfigCenterUserConfig(DefaultIdentity)
	if err != nil {
		return domain.ConfigCenterUserConfig{}, false, err
	}
	if !ok {
		return domain.ConfigCenterUserConfig{}, false, nil
	}
	return domain.ConfigCenterUserConfig{Identity: identity, Config: def.Config, UpdatedAt: def.UpdatedAt}, true, nil
}

func (s *Service) SetUserConfig(identity string, cfg map[string]any) error {
	identity = strings.TrimSpace(identity)
	if identity == "" {
		return errors.New("用户标识不能为空")
	}
	if cfg == nil {
		cfg = map[string]any{}
	}
	if err := ValidateConfig(cfg); err != nil {
		return err
	}
	return s.Store.SaveConfigCenterUserConfig(identity, cfg)
}

func (s *Service) DeleteUserConfig(identity string) error {
	return s.Store.DeleteConfigCenterUserConfig(strings.TrimSpace(identity))
}

func (s *Service) UserConfigs() ([]domain.ConfigCenterUserConfig, error) {
	return s.Store.ListConfigCenterUserConfigs()
}

// MigrateLegacyTenantConfig moves the old unified config entries into the
// draft once, then clears the old row. It only runs on a platform that hosts
// the config center (otherwise there is no center to publish the migrated
// config from), and leaves both sides untouched when the draft already has
// content so neither copy of the data is lost.
func (s *Service) MigrateLegacyTenantConfig(hostConfigCenter bool) error {
	if !hostConfigCenter {
		return nil
	}
	entries, err := s.Store.LoadTenantConfig()
	if err != nil || len(entries) == 0 {
		return err
	}
	draft, _, err := s.Store.LoadConfigCenterDraft()
	if err != nil {
		return err
	}
	if len(draft) > 0 {
		return nil
	}
	// Migrate entry by entry: a stale/typo key from the old free-form table
	// must not block the valid entries from moving. Protected keys are dropped
	// silently; structurally invalid entries are logged and skipped.
	cfg := map[string]any{}
	for _, e := range entries {
		key := strings.TrimSpace(e.Key)
		if key == "" || isProtectedPath(key) {
			continue
		}
		single := map[string]any{}
		setPath(single, strings.Split(key, "."), parseValue(e.Value))
		if err := validateConfigStructure(single); err != nil {
			log.Printf("config center migration: skipping %q: %v", key, err)
			continue
		}
		setPath(cfg, strings.Split(key, "."), parseValue(e.Value))
	}
	// Cross-field semantic validation is per top-level section so one bad
	// section (e.g. an incomplete auth.enterprise) does not discard the rest.
	topKeys := make([]string, 0, len(cfg))
	for k := range cfg {
		topKeys = append(topKeys, k)
	}
	sort.Strings(topKeys)
	for _, k := range topKeys {
		if err := ValidateConfig(map[string]any{k: cfg[k]}); err != nil {
			log.Printf("config center migration: skipping section %q: %v", k, err)
			delete(cfg, k)
		}
	}
	if len(cfg) > 0 {
		if err := s.Store.SaveConfigCenterDraft(cfg); err != nil {
			return err
		}
	}
	return s.Store.SaveTenantConfig(nil)
}

func stripProtected(cfg map[string]any, prefix string) {
	for k, v := range cfg {
		path := k
		if prefix != "" {
			path = prefix + "." + k
		}
		if isProtectedPath(path) {
			delete(cfg, k)
			continue
		}
		if child, ok := v.(map[string]any); ok {
			stripProtected(child, path)
			if len(child) == 0 {
				delete(cfg, k)
			}
		}
	}
}

func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	neg := n < 0
	if neg {
		n = -n
	}
	var b []byte
	for n > 0 {
		b = append([]byte{byte('0' + n%10)}, b...)
		n /= 10
	}
	if neg {
		return "-" + string(b)
	}
	return string(b)
}
