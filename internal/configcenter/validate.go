package configcenter

import (
	"errors"
	"fmt"
	"sort"
	"strings"

	"clawbench-fleet/internal/domain"
)

// protectedKeys are paths the config center must never hand out: every
// instance owns these locally and a shared value would break it (same port,
// same password) or erase runtime state. Clawbench enforces the same list on
// its side as a second line of defence.
var protectedKeys = []string{
	"port",
	"host",
	"password",
	"config_version",
	"tls.cert_dir",
	"port_forward",
	"config_center",
	"auth.enterprise.identity",
}

// allowedTopLevel mirrors the sections of Clawbench's config.yaml that an
// enterprise may set. A typo here would otherwise reach every instance and
// stop it from starting, so unknown top-level keys are rejected at publish
// time.
var allowedTopLevel = map[string]bool{
	"log_level": true, "default_agent": true, "language": true, "log_max_days": true,
	"fonts": true, "appearance": true, "upload": true, "user": true, "auth": true,
	"chat": true, "session": true, "recent_projects": true, "tts": true, "stt": true,
	"helper_model": true, "summarize": true, "meeting": true, "live": true,
	"app_idle_stop_minutes": true, "rag": true, "kb": true, "terminal": true,
	"dingtalk": true, "feishu": true, "wechat": true, "webhook": true, "push_mode": true,
	"file_search": true, "git_history": true, "forge": true, "mail": true, "tasks": true,
	"share": true, "skills": true, "self_improve": true, "usage_meter": true,
	"drawio": true, "webdav": true, "pdftrans": true, "browser": true, "todo": true,
	"workflow": true, "mcp": true, "markets": true, "shell_env": true,
}

func isProtectedPath(path string) bool {
	for _, p := range protectedKeys {
		if path == p || strings.HasPrefix(path, p+".") {
			return true
		}
	}
	return false
}

// ValidateConfig checks a nested enterprise config object before it is saved
// or published.
func ValidateConfig(cfg map[string]any) error {
	if cfg == nil {
		return errors.New("配置不能为空")
	}
	keys := make([]string, 0, len(cfg))
	for k := range cfg {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		if isProtectedPath(k) {
			return fmt.Errorf("配置项 %q 由每台实例自己维护，不能在配置中心覆盖", k)
		}
		if !allowedTopLevel[k] {
			return fmt.Errorf("未知的配置项 %q，请检查是否写错", k)
		}
		if err := validateNested(k, cfg[k]); err != nil {
			return err
		}
	}
	return nil
}

func validateNested(path string, v any) error {
	switch val := v.(type) {
	case map[string]any:
		for k, child := range val {
			next := path + "." + k
			if isProtectedPath(next) {
				return fmt.Errorf("配置项 %q 由每台实例自己维护，不能在配置中心覆盖", next)
			}
			if err := validateNested(next, child); err != nil {
				return err
			}
		}
	case []any:
		return nil
	case string, bool, float64, int, int64, nil:
		return nil
	default:
		return fmt.Errorf("配置项 %q 的值类型不支持", path)
	}
	return nil
}

// LegacyEntriesToConfig converts the old flat dotted key/value list into a
// nested config object, used once when migrating the old unified config.
func LegacyEntriesToConfig(entries []domain.ConfigEntry) map[string]any {
	cfg := map[string]any{}
	for _, e := range entries {
		key := strings.TrimSpace(e.Key)
		if key == "" {
			continue
		}
		setPath(cfg, strings.Split(key, "."), parseValue(e.Value))
	}
	return cfg
}

func setPath(cfg map[string]any, path []string, value any) {
	for i, seg := range path {
		if i == len(path)-1 {
			cfg[seg] = value
			return
		}
		next, ok := cfg[seg].(map[string]any)
		if !ok {
			next = map[string]any{}
			cfg[seg] = next
		}
		cfg = next
	}
}

func parseValue(raw string) any {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "true":
		return true
	case "false":
		return false
	}
	if n, err := parseInt(raw); err == nil {
		return n
	}
	if f, err := parseFloat(raw); err == nil {
		return f
	}
	return raw
}
