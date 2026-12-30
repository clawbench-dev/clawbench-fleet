package configcenter

import (
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"net/url"
	"sort"
	"strings"

	"clawbench-fleet/internal/domain"
)

// protectedKeys are paths the config center must never hand out: every
// instance owns these locally and a shared value would break it (same port,
// same password) or erase runtime state. Clawbench enforces the same list on
// its side as a second line of defense.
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

// clawbenchSchemaJSON is generated from ClawBench's model.Config by reflection
// (yaml tags -> JSON schema: object/array/string/boolean/integer/number). It
// carries the field names and value types, so publishing a key ClawBench
// cannot decode (unknown nested key, string for an int, object for an array)
// is rejected here instead of stopping every pulling instance at startup.
//
// Regenerate when ClawBench's config model changes.
//
//go:embed clawbench_schema.json
var clawbenchSchemaJSON []byte

type schemaNode struct {
	Type                 string                 `json:"type"`
	Properties           map[string]*schemaNode `json:"properties"`
	Items                *schemaNode            `json:"items"`
	AdditionalProperties *schemaNode            `json:"additionalProperties"`
}

var configSchema *schemaNode

func init() {
	if err := json.Unmarshal(clawbenchSchemaJSON, &configSchema); err != nil {
		panic("configcenter: invalid clawbench schema: " + err.Error())
	}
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
	if err := validateConfigStructure(cfg); err != nil {
		return err
	}
	return validateEnterpriseAuth(cfg)
}

func validateConfigStructure(cfg map[string]any) error {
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
		prop, ok := configSchema.Properties[k]
		if !ok {
			return fmt.Errorf("未知的配置项 %q，请检查是否写错", k)
		}
		if err := validateNode(k, cfg[k], prop); err != nil {
			return err
		}
	}
	return nil
}

func validateNode(path string, v any, schema *schemaNode) error {
	if isProtectedPath(path) {
		return fmt.Errorf("配置项 %q 由每台实例自己维护，不能在配置中心覆盖", path)
	}
	if v == nil {
		return fmt.Errorf("配置项 %q 的值不能为空（null）", path)
	}
	if schema == nil || schema.Type == "" {
		return nil
	}
	switch schema.Type {
	case "object":
		m, ok := v.(map[string]any)
		if !ok {
			return fmt.Errorf("配置项 %q 必须是对象", path)
		}
		return validateObject(path, m, schema)
	case "array":
		return validateArray(path, v, schema)
	default:
		return validateScalar(path, v, schema.Type)
	}
}

// validateArray checks an array value and each item against the item schema.
func validateArray(path string, v any, schema *schemaNode) error {
	arr, ok := v.([]any)
	if !ok {
		return fmt.Errorf("配置项 %q 必须是数组", path)
	}
	for _, item := range arr {
		if err := validateNode(path, item, schema.Items); err != nil {
			return err
		}
	}
	return nil
}

// validateScalar checks the primitive types; "object" and "array" are handled
// before this is reached.
func validateScalar(path string, v any, typ string) error {
	switch typ {
	case "string":
		if _, ok := v.(string); !ok {
			return fmt.Errorf("配置项 %q 必须是字符串", path)
		}
	case "boolean":
		if _, ok := v.(bool); !ok {
			return fmt.Errorf("配置项 %q 必须是布尔值", path)
		}
	case "integer":
		n, ok := numberValue(v)
		if !ok || n != math.Trunc(n) {
			return fmt.Errorf("配置项 %q 必须是整数", path)
		}
	case "number":
		if _, ok := numberValue(v); !ok {
			return fmt.Errorf("配置项 %q 必须是数字", path)
		}
	default:
		return fmt.Errorf("配置项 %q 的值类型不支持", path)
	}
	return nil
}

// validateObject walks one object level against the schema: known properties
// recurse with their own schema, unknown ones go through additionalProperties,
// and anything else is rejected.
func validateObject(path string, m map[string]any, schema *schemaNode) error {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		next := path + "." + k
		if isProtectedPath(next) {
			return fmt.Errorf("配置项 %q 由每台实例自己维护，不能在配置中心覆盖", next)
		}
		if prop, ok := schema.Properties[k]; ok {
			if err := validateNode(next, m[k], prop); err != nil {
				return err
			}
			continue
		}
		if schema.AdditionalProperties != nil {
			if err := validateNode(next, m[k], schema.AdditionalProperties); err != nil {
				return err
			}
			continue
		}
		return fmt.Errorf("未知的配置项 %q", next)
	}
	return nil
}

func numberValue(v any) (float64, bool) {
	switch n := v.(type) {
	case float64:
		return n, true
	case float32:
		return float64(n), true
	case int:
		return float64(n), true
	case int64:
		return float64(n), true
	case int32:
		return float64(n), true
	default:
		return 0, false
	}
}

// validateEnterpriseAuth mirrors the semantic rules ClawBench applies to
// auth.enterprise (model.EnterpriseAuthConfig.Validate). Publishing an
// enabled login block with missing OIDC/LDAP fields would make every pulling
// node fail its startup check.
func validateEnterpriseAuth(cfg map[string]any) error {
	auth, ok := cfg["auth"].(map[string]any)
	if !ok {
		return nil
	}
	ent, ok := auth["enterprise"].(map[string]any)
	if !ok {
		return nil
	}
	enabled, _ := ent["enabled"].(bool)
	if !enabled {
		return nil
	}
	if g, ok := numberValue(ent["offline_grace_days"]); ok && g > 90 {
		return errors.New("auth.enterprise.offline_grace_days 不能超过 90")
	}
	kind, _ := ent["kind"].(string)
	kind = strings.TrimSpace(kind)
	if kind == "" {
		kind = "ldap"
	}
	switch kind {
	case "ldap":
		return validateEnterpriseLDAP(ent)
	case "oidc":
		return validateEnterpriseOIDC(ent)
	default:
		return fmt.Errorf("auth.enterprise.kind 只能是 ldap 或 oidc，收到 %q", kind)
	}
}

// validateEnterpriseLDAP checks the LDAP branch of auth.enterprise.
func validateEnterpriseLDAP(ent map[string]any) error {
	{
		ldap, _ := ent["ldap"].(map[string]any)
		urlStr, _ := ldap["url"].(string)
		u, err := url.Parse(strings.TrimSpace(urlStr))
		if err != nil || u.Host == "" {
			return errors.New("auth.enterprise.ldap.url 必填（ldap://host:389 或 ldaps://host:636）")
		}
		if u.Scheme != "ldap" && u.Scheme != "ldaps" {
			return errors.New("auth.enterprise.ldap.url 协议必须是 ldap 或 ldaps")
		}
		baseDN, _ := ldap["base_dn"].(string)
		if strings.TrimSpace(baseDN) == "" {
			return errors.New("auth.enterprise.ldap.base_dn 必填")
		}
		filter, _ := ldap["user_filter"].(string)
		filter = strings.TrimSpace(filter)
		if filter == "" {
			filter = "(sAMAccountName={{username}})"
		}
		if !strings.Contains(filter, "{{username}}") {
			return errors.New("auth.enterprise.ldap.user_filter 必须包含 {{username}}")
		}
		startTLS, _ := ldap["start_tls"].(bool)
		if startTLS && u.Scheme == "ldaps" {
			return errors.New("auth.enterprise.ldap.start_tls 不能与 ldaps:// 同时使用")
		}
	}
	return nil
}

// validateEnterpriseOIDC checks the OIDC branch of auth.enterprise.
func validateEnterpriseOIDC(ent map[string]any) error {
	{
		oidc, _ := ent["oidc"].(map[string]any)
		issuer, _ := oidc["issuer"].(string)
		u, err := url.Parse(strings.TrimSpace(issuer))
		if err != nil || u.Host == "" {
			return errors.New("auth.enterprise.oidc.issuer 必填")
		}
		if u.Scheme != "https" && (u.Scheme != "http" || !isLoopbackHost(u.Hostname())) {
			return errors.New("auth.enterprise.oidc.issuer 必须是 https")
		}
		clientID, _ := oidc["client_id"].(string)
		if strings.TrimSpace(clientID) == "" {
			return errors.New("auth.enterprise.oidc.client_id 必填")
		}
		clientSecret, _ := oidc["client_secret"].(string)
		if strings.TrimSpace(clientSecret) == "" {
			return errors.New("auth.enterprise.oidc.client_secret 必填")
		}
		if redirect, _ := oidc["redirect_url"].(string); strings.TrimSpace(redirect) != "" {
			cb, err := url.Parse(strings.TrimSpace(redirect))
			if err != nil || cb.Host == "" || (cb.Scheme != "http" && cb.Scheme != "https") {
				return errors.New("auth.enterprise.oidc.redirect_url 必须是绝对的 http(s) 地址")
			}
		}
	}
	return nil
}

func isLoopbackHost(host string) bool {
	switch host {
	case "localhost", "127.0.0.1", "::1":
		return true
	}
	return false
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
