package configcenter

import (
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"errors"
	"fmt"
	"log"
	"sort"
	"strings"
	"time"

	"clawbench-fleet/internal/domain"
	"clawbench-fleet/internal/store"
)

// ErrNoPublished is returned when nothing has been published yet.
var ErrNoPublished = errors.New("配置中心还没有发布过配置")

// ErrVersionNotFound is returned when a rollback names a version that does
// not exist.
var ErrVersionNotFound = errors.New("找不到这个版本")

// Instance registration and heartbeat errors.
var (
	ErrInstanceExists       = errors.New("这个实例标识已经注册过，请换一个实例标识或使用已有令牌")
	ErrInstanceNotFound     = errors.New("实例还没有注册")
	ErrInstanceUnauthorized = errors.New("实例令牌不正确")
)

// InstanceHeartbeatWindow is how long after its last heartbeat an instance is
// still shown as online. Instances heartbeat every 30 seconds; three missed
// beats mark them offline.
const InstanceHeartbeatWindow = 90 * time.Second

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

// RegisterInstance creates a new instance registration and returns the plain
// token the instance must send with later heartbeats. Only the token hash is
// stored, so a database leak cannot be used to impersonate instances.
func (s *Service) RegisterInstance(inst domain.ConfigCenterInstance) (string, error) {
	inst.InstanceID = strings.TrimSpace(inst.InstanceID)
	if inst.InstanceID == "" {
		return "", errors.New("实例标识不能为空")
	}
	if len(inst.InstanceID) > 128 {
		return "", errors.New("实例标识过长")
	}
	for _, r := range inst.InstanceID {
		if !(r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '-' || r == '_' || r == '.') {
			return "", errors.New("实例标识只能包含字母、数字、点、横线和下划线")
		}
	}
	if _, _, ok, err := s.Store.LoadConfigCenterInstance(inst.InstanceID); err != nil {
		return "", err
	} else if ok {
		return "", ErrInstanceExists
	}
	token, err := randomToken(32)
	if err != nil {
		return "", err
	}
	if err := s.Store.CreateConfigCenterInstance(inst, hashToken(token)); err != nil {
		return "", err
	}
	return token, nil
}

// Heartbeat authenticates an instance and refreshes its reported state.
func (s *Service) Heartbeat(inst domain.ConfigCenterInstance, token string) error {
	inst.InstanceID = strings.TrimSpace(inst.InstanceID)
	existing, hash, ok, err := s.Store.LoadConfigCenterInstance(inst.InstanceID)
	if err != nil {
		return err
	}
	if !ok {
		return ErrInstanceNotFound
	}
	if !tokenMatches(hash, token) {
		return ErrInstanceUnauthorized
	}
	if strings.TrimSpace(inst.Name) == "" {
		inst.Name = existing.Name
	}
	if strings.TrimSpace(inst.Hostname) == "" {
		inst.Hostname = existing.Hostname
	}
	if strings.TrimSpace(inst.Version) == "" {
		inst.Version = existing.Version
	}
	if inst.Meta == nil {
		inst.Meta = existing.Meta
	}
	return s.Store.UpdateConfigCenterInstanceHeartbeat(inst)
}

// AuthenticateInstance checks an instance id/token pair (used by endpoints
// such as profile reporting that do not update the heartbeat itself).
func (s *Service) AuthenticateInstance(id, token string) error {
	id = strings.TrimSpace(id)
	_, hash, ok, err := s.Store.LoadConfigCenterInstance(id)
	if err != nil {
		return err
	}
	if !ok {
		return ErrInstanceNotFound
	}
	if !tokenMatches(hash, token) {
		return ErrInstanceUnauthorized
	}
	return nil
}

// ListInstances returns every registered instance with its computed online
// state.
func (s *Service) ListInstances() ([]domain.ConfigCenterInstance, error) {
	list, err := s.Store.ListConfigCenterInstances()
	if err != nil {
		return nil, err
	}
	now := time.Now()
	for i := range list {
		seen, pErr := time.Parse(time.RFC3339, list[i].LastSeenAt)
		list[i].Online = pErr == nil && now.Sub(seen) <= InstanceHeartbeatWindow
	}
	return list, nil
}

// DeleteInstance removes one registration. The instance re-registers on its
// next heartbeat with a fresh token.
func (s *Service) DeleteInstance(id string) error {
	return s.Store.DeleteConfigCenterInstance(strings.TrimSpace(id))
}

// ReportUserProfile stores the directory snapshot an instance reported for an
// employee at login.
func (s *Service) ReportUserProfile(identity string, p domain.ConfigCenterUserProfile) error {
	identity = strings.TrimSpace(identity)
	if identity == "" {
		return errors.New("用户标识不能为空")
	}
	p.Identity = identity
	p.Username = strings.TrimSpace(p.Username)
	p.DisplayName = strings.TrimSpace(p.DisplayName)
	p.Email = strings.TrimSpace(p.Email)
	p.Department = strings.TrimSpace(p.Department)
	p.EmployeeID = strings.TrimSpace(p.EmployeeID)
	p.Title = strings.TrimSpace(p.Title)
	p.Source = strings.TrimSpace(p.Source)
	p.VerifiedAt = strings.TrimSpace(p.VerifiedAt)
	return s.Store.UpsertConfigCenterUserProfile(p)
}

func (s *Service) UserProfile(identity string) (domain.ConfigCenterUserProfile, bool, error) {
	return s.Store.LoadConfigCenterUserProfile(strings.TrimSpace(identity))
}

func (s *Service) UserProfiles() ([]domain.ConfigCenterUserProfile, error) {
	return s.Store.ListConfigCenterUserProfiles()
}

func randomToken(n int) (string, error) {
	buf := make([]byte, n)
	if _, err := rand.Read(buf); err != nil {
		return "", fmt.Errorf("生成实例令牌失败：%w", err)
	}
	return hex.EncodeToString(buf), nil
}

func hashToken(token string) string {
	sum := sha256.Sum256([]byte(token))
	return hex.EncodeToString(sum[:])
}

func tokenMatches(hash, token string) bool {
	if strings.TrimSpace(token) == "" || hash == "" {
		return false
	}
	return subtle.ConstantTimeCompare([]byte(hash), []byte(hashToken(token))) == 1
}
