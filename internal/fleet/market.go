package fleet

import (
	"archive/zip"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"clawbench-fleet/internal/domain"
	"clawbench-fleet/internal/store"
)

const (
	// MarketSourceID is the source id written into every tenant's config.yaml.
	// A fixed id lets a later push replace the old entry instead of stacking
	// duplicates.
	MarketSourceID   = "fleet"
	MarketSourceName = "企业市场"

	maxMarketPackageBytes = 50 << 20
	maxMarketArchiveFiles = 5000
	maxMarketArchiveBytes = 200 << 20
	maxMarketMetaBytes    = 1 << 20

	schemeHTTP  = "http"
	schemeHTTPS = "https"
	// defaultMarketVersion is what a package without a version field gets.
	defaultMarketVersion = "1.0.0"
)

var (
	marketAppIDRe = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,63}$`)
	marketSkillID = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,63}$`)
	marketVerRe   = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._+-]{0,63}$`)
	marketMCPName = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._/-]{0,127}$`)
)

// MarketBaseURL is the address tenant instances use to reach the platform's
// read-only market endpoints. It points at loopback because every instance
// runs on the same host: that keeps working without certificates, and it is
// the one plain-http case Clawbench accepts for app packages.
func (s *Service) MarketBaseURL() string {
	if base := strings.TrimSpace(s.Cfg.Market.BaseURL); base != "" {
		return strings.TrimRight(base, "/")
	}
	host, port, err := net.SplitHostPort(s.Cfg.Listen)
	if err != nil || port == "" {
		return "http://" + net.JoinHostPort(loopbackIPv4, "30000")
	}
	scheme := schemeHTTP
	if strings.TrimSpace(s.Cfg.TLS.CertDir) != "" {
		scheme = schemeHTTPS
	}
	switch host {
	case "", "0.0.0.0":
		host = loopbackIPv4
	case "::":
		host = "::1"
	}
	return scheme + "://" + net.JoinHostPort(host, port)
}

// MarketSourceURLs returns the market source address per kind.
func (s *Service) MarketSourceURLs() map[string]string {
	return marketSourceURLsWithBase(s.MarketBaseURL())
}

// HostedMarketSourceURLs is the URL set served to nodes through the config
// center bootstrap. Unlike same-host tenants, external nodes cannot reach
// loopback, so the config center's public URL wins over the loopback fallback.
func (s *Service) HostedMarketSourceURLs() map[string]string {
	if base := strings.TrimSpace(s.Cfg.Market.BaseURL); base != "" {
		return marketSourceURLsWithBase(strings.TrimRight(base, "/"))
	}
	if st := s.Settings(); strings.TrimSpace(st.ConfigCenterPublicURL) != "" {
		return marketSourceURLsWithBase(strings.TrimRight(strings.TrimSpace(st.ConfigCenterPublicURL), "/"))
	}
	return s.MarketSourceURLs()
}

func marketSourceURLsWithBase(base string) map[string]string {
	return map[string]string{
		domain.MarketKindApps:      base + "/market/apps/index.json",
		domain.MarketKindSkills:    base + "/market/skills/index.json",
		domain.MarketKindMCP:       base + "/market/mcp",
		domain.MarketKindWorkflows: base + "/market/workflows/index.json",
	}
}

// MarketSourceTypes returns the Clawbench source type per kind.
func MarketSourceTypes() map[string]string {
	return map[string]string{
		domain.MarketKindApps:      "clawbench-app-index",
		domain.MarketKindSkills:    "clawbench-skill-index",
		domain.MarketKindMCP:       "mcp-registry",
		domain.MarketKindWorkflows: "clawbench-workflow-index",
	}
}

// MarketDir is where hosted package files live.
func (s *Service) MarketDir() string {
	return filepath.Join(s.Cfg.DataDir, "market")
}

// applyMarketSources merges the platform's own market source into a tenant's
// config, preserving any sources the tenant added by hand.
func (s *Service) applyMarketSources(cfg map[string]any) {
	s.applyMarketSourcesWithURLs(cfg, s.MarketSourceURLs())
}

func (s *Service) applyMarketSourcesWithURLs(cfg map[string]any, urls map[string]string) {
	markets, ok := cfg["markets"].(map[string]any)
	if !ok {
		markets = map[string]any{}
		cfg["markets"] = markets
	}
	types := MarketSourceTypes()
	for _, kind := range domain.MarketKinds {
		kc, ok := markets[kind].(map[string]any)
		if !ok {
			kc = map[string]any{}
			markets[kind] = kc
		}
		existing := anySlice(kc["sources"])
		next := make([]any, 0, len(existing)+1)
		for _, raw := range existing {
			m, ok := raw.(map[string]any)
			if !ok {
				next = append(next, raw)
				continue
			}
			if id, _ := m["id"].(string); id == MarketSourceID {
				continue
			}
			next = append(next, m)
		}
		if !anyContains(kc["disabled"], MarketSourceID) {
			src := map[string]any{
				"id":   MarketSourceID,
				"name": MarketSourceName,
				"type": types[kind],
				"url":  urls[kind],
			}
			if token := strings.TrimSpace(s.Cfg.Market.Token); token != "" {
				src["token"] = token
			}
			next = append(next, src)
		}
		kc["sources"] = next
	}
}

func anyContains(v any, want string) bool {
	switch list := v.(type) {
	case []any:
		for _, item := range list {
			if s, ok := item.(string); ok && s == want {
				return true
			}
		}
	case []string:
		for _, s := range list {
			if s == want {
				return true
			}
		}
	}
	return false
}

func anySlice(v any) []any {
	switch list := v.(type) {
	case []any:
		return list
	case []map[string]any:
		out := make([]any, 0, len(list))
		for _, m := range list {
			out = append(out, m)
		}
		return out
	default:
		return nil
	}
}

// MarketList returns every hosted item of one kind, newest first.
func (s *Service) MarketList(kind string) ([]domain.MarketItem, error) {
	if !validMarketKind(kind) {
		return nil, fmt.Errorf("不支持的资源类型 %q", kind)
	}
	return s.Store.ListMarketItems(kind)
}

// MarketItemDetail returns one item with its full version list.
func (s *Service) MarketItemDetail(kind, id string) (*domain.MarketItem, error) {
	if !validMarketKind(kind) {
		return nil, fmt.Errorf("不支持的资源类型 %q", kind)
	}
	if strings.TrimSpace(id) == "" {
		return nil, errors.New("缺少资源编号")
	}
	return s.Store.GetMarketItem(kind, id)
}

// UploadMarketPackage validates and stores an app or skill zip package.
func (s *Service) UploadMarketPackage(kind string, src io.Reader, filename, versionOverride string) (*domain.MarketItem, error) {
	if !marketPackageKind(kind) {
		return nil, fmt.Errorf("这种资源不支持上传安装包：%s", kind)
	}
	tmpPath, sum, size, err := s.writeUploadTemp(src)
	if err != nil {
		return nil, err
	}
	defer func() { _ = os.Remove(tmpPath) }()

	item, caps, preview, err := parseUploadedPackage(kind, tmpPath, filename, versionOverride)
	if err != nil {
		return nil, err
	}
	if err := validateMarketVersion(item.Version); err != nil {
		return nil, err
	}
	return s.storeUploadedPackage(kind, item, caps, preview, sum, size, tmpPath)
}

func (s *Service) writeUploadTemp(src io.Reader) (path, sum string, size int64, err error) {
	tmpDir := filepath.Join(s.MarketDir(), "tmp")
	if mkErr := os.MkdirAll(tmpDir, 0o700); mkErr != nil {
		return "", "", 0, fmt.Errorf("创建临时目录失败：%w", mkErr)
	}
	tmp, err := os.CreateTemp(tmpDir, "upload-*.zip")
	if err != nil {
		return "", "", 0, fmt.Errorf("创建临时文件失败：%w", err)
	}
	path = tmp.Name()
	h := sha256.New()
	n, copyErr := io.Copy(io.MultiWriter(tmp, h), io.LimitReader(src, maxMarketPackageBytes+1))
	closeErr := tmp.Close()
	if copyErr != nil {
		_ = os.Remove(path)
		return "", "", 0, fmt.Errorf("读取上传文件失败：%w", copyErr)
	}
	if closeErr != nil {
		_ = os.Remove(path)
		return "", "", 0, fmt.Errorf("保存上传文件失败：%w", closeErr)
	}
	if n > maxMarketPackageBytes {
		_ = os.Remove(path)
		return "", "", 0, fmt.Errorf("安装包不能超过 %d MB", maxMarketPackageBytes>>20)
	}
	if n == 0 {
		_ = os.Remove(path)
		return "", "", 0, errors.New("上传的文件是空的")
	}
	return path, hex.EncodeToString(h.Sum(nil)), n, nil
}

func parseUploadedPackage(kind, path, filename, versionOverride string) (domain.MarketItem, []string, json.RawMessage, error) {
	switch kind {
	case domain.MarketKindApps:
		return validateAppPackage(path)
	case domain.MarketKindWorkflows:
		item, preview, err := validateWorkflowPackage(path, filename, versionOverride)
		return item, nil, preview, err
	default:
		item, preview, err := validateSkillPackage(path, filename, versionOverride)
		return item, nil, preview, err
	}
}

func randomSuffix() string {
	var b [6]byte
	if _, err := rand.Read(b[:]); err != nil {
		return fmt.Sprintf("%d", time.Now().UnixNano())
	}
	return hex.EncodeToString(b[:])
}

func (s *Service) storeUploadedPackage(kind string, item domain.MarketItem, caps []string, preview json.RawMessage, sum string, size int64, tmpPath string) (*domain.MarketItem, error) {
	if _, err := s.Store.GetMarketVersion(kind, item.ID, item.Version); err == nil {
		return nil, fmt.Errorf("版本 %s 已存在，请修改版本号后再上传", item.Version)
	} else if !errors.Is(err, store.ErrNotFound) {
		return nil, err
	}
	rel := filepath.Join(kind, item.ID, item.Version+"-"+randomSuffix()+".zip")
	dst := filepath.Join(s.MarketDir(), rel)
	if err := os.MkdirAll(filepath.Dir(dst), 0o700); err != nil {
		return nil, fmt.Errorf("创建资源目录失败：%w", err)
	}
	if err := os.Rename(tmpPath, dst); err != nil {
		return nil, fmt.Errorf("保存安装包失败：%w", err)
	}
	item.Kind = kind
	ver := domain.MarketVersion{
		Version:      item.Version,
		SHA256:       sum,
		SizeBytes:    size,
		Capabilities: caps,
		Preview:      preview,
		FilePath:     rel,
	}
	if err := s.Store.SaveMarketVersion(item, ver); err != nil {
		_ = os.Remove(dst)
		if errors.Is(err, store.ErrMarketVersionExists) {
			return nil, fmt.Errorf("版本 %s 已存在，请修改版本号后再上传", item.Version)
		}
		return nil, err
	}
	return s.Store.GetMarketItem(kind, item.ID)
}

// SaveMarketMCP validates and stores one MCP server.json definition.
func (s *Service) SaveMarketMCP(raw []byte) (*domain.MarketItem, error) {
	doc, server, name, err := s.parseMarketMCP(raw)
	if err != nil {
		return nil, err
	}
	doc["version"] = server.Version
	encoded, err := json.Marshal(doc)
	if err != nil {
		return nil, fmt.Errorf("MCP 定义格式不正确：%w", err)
	}
	display := strings.TrimSpace(server.Title)
	if display == "" {
		display = lastPathSegment(name)
	}
	item := domain.MarketItem{
		Kind:        domain.MarketKindMCP,
		ID:          name,
		Name:        display,
		Description: server.Description,
		Publisher:   mcpPublisher(name),
		Version:     server.Version,
		Categories:  []string{},
	}
	preview, err := json.Marshal(MCPPreview{Kind: domain.MarketKindMCP, Server: encoded})
	if err != nil {
		return nil, fmt.Errorf("MCP 定义格式不正确：%w", err)
	}
	ver := domain.MarketVersion{
		Version:  server.Version,
		Server:   string(encoded),
		Preview:  preview,
		FilePath: "",
	}
	if err := s.Store.SaveMarketVersion(item, ver); err != nil {
		if errors.Is(err, store.ErrMarketVersionExists) {
			return nil, fmt.Errorf("版本 %s 已存在，请修改 version 后再保存", server.Version)
		}
		return nil, err
	}
	return s.Store.GetMarketItem(domain.MarketKindMCP, name)
}

// parseMarketMCP parses and validates an MCP definition, returning the raw
// document (for re-encoding), the typed server block and the trimmed name.
func (s *Service) parseMarketMCP(raw []byte) (map[string]any, mcpServerDoc, string, error) {
	if strings.TrimSpace(string(raw)) == "" {
		return nil, mcpServerDoc{}, "", errors.New("请填写 MCP 定义")
	}
	var doc map[string]any
	if err := json.Unmarshal(raw, &doc); err != nil {
		return nil, mcpServerDoc{}, "", fmt.Errorf("MCP 定义不是合法的 JSON：%w", err)
	}
	if doc == nil {
		return nil, mcpServerDoc{}, "", errors.New("MCP 定义必须是一个 JSON 对象")
	}
	var server mcpServerDoc
	if err := json.Unmarshal(raw, &server); err != nil {
		return nil, mcpServerDoc{}, "", fmt.Errorf("MCP 定义格式不正确：%w", err)
	}
	name := strings.TrimSpace(server.Name)
	if err := validateMCPName(name); err != nil {
		return nil, mcpServerDoc{}, "", err
	}
	if server.Version == "" {
		server.Version = defaultMarketVersion
	}
	if err := validateMarketVersion(server.Version); err != nil {
		return nil, mcpServerDoc{}, "", err
	}
	if err := validateMCPInstallable(server.Remotes, server.Packages); err != nil {
		return nil, mcpServerDoc{}, "", err
	}
	if _, err := s.Store.GetMarketVersion(domain.MarketKindMCP, name, server.Version); err == nil {
		return nil, mcpServerDoc{}, "", fmt.Errorf("版本 %s 已存在，请修改 version 后再保存", server.Version)
	} else if !errors.Is(err, store.ErrNotFound) {
		return nil, mcpServerDoc{}, "", err
	}
	return doc, server, name, nil
}

// DeleteMarketItem removes an item and every stored package file.
func (s *Service) DeleteMarketItem(kind, id string) error {
	if !validMarketKind(kind) {
		return fmt.Errorf("不支持的资源类型 %q", kind)
	}
	versions, err := s.Store.DeleteMarketItem(kind, id)
	if err != nil {
		return err
	}
	for _, v := range versions {
		if v.FilePath == "" {
			continue
		}
		if p, ok := s.safeMarketPath(v.FilePath); ok {
			_ = os.Remove(p)
		}
	}
	dir := filepath.Join(s.MarketDir(), kind, id)
	_ = os.Remove(dir) // only succeeds when empty; harmless otherwise
	return nil
}

// MarketDownload describes one downloadable version: apps and skills have a
// zip file, MCP has the server.json payload.
type MarketDownload struct {
	Path     string
	Data     []byte
	Filename string
}

// GetMarketDownload resolves one version for admin download.
func (s *Service) GetMarketDownload(kind, id, version string) (*MarketDownload, error) {
	if !validMarketKind(kind) {
		return nil, fmt.Errorf("不支持的资源类型 %q", kind)
	}
	v, err := s.Store.GetMarketVersion(kind, id, version)
	if err != nil {
		return nil, err
	}
	if kind == domain.MarketKindMCP {
		if v.Server == "" {
			return nil, errors.New("这个 MCP 版本没有保存定义")
		}
		return &MarketDownload{Data: []byte(v.Server), Filename: strings.ReplaceAll(id, "/", "_") + "-" + v.Version + ".json"}, nil
	}
	p, ok := s.safeMarketPath(v.FilePath)
	if !ok {
		return nil, errors.New("资源文件路径不合法")
	}
	if _, err := os.Stat(p); err != nil {
		return nil, fmt.Errorf("资源文件不存在：%w", err)
	}
	return &MarketDownload{Path: p, Filename: id + "-" + v.Version + ".zip"}, nil
}

// RecordMarketDownload bumps the download counter of one item (the latest
// version's package was fetched). Best effort: a failed count never breaks
// the download itself.
func (s *Service) RecordMarketDownload(kind, id string) {
	_ = s.Store.AddMarketDownload(kind, id)
}

// GetMarketPackage resolves a public package download URL.
func (s *Service) GetMarketPackage(kind, id, version string) (string, error) {
	if !marketPackageKind(kind) {
		return "", errors.New("这种资源没有安装包")
	}
	v, err := s.Store.GetMarketVersion(kind, id, version)
	if err != nil {
		return "", err
	}
	p, ok := s.safeMarketPath(v.FilePath)
	if !ok {
		return "", errors.New("资源文件路径不合法")
	}
	if _, err := os.Stat(p); err != nil {
		return "", store.ErrNotFound
	}
	return p, nil
}

func (s *Service) safeMarketPath(rel string) (string, bool) {
	if rel == "" || filepath.IsAbs(rel) {
		return "", false
	}
	root := filepath.Clean(s.MarketDir())
	full := filepath.Clean(filepath.Join(root, rel))
	if full == root || !strings.HasPrefix(full, root+string(os.PathSeparator)) {
		return "", false
	}
	return full, true
}

func validMarketKind(kind string) bool {
	for _, k := range domain.MarketKinds {
		if k == kind {
			return true
		}
	}
	return false
}

// marketPackageKind reports whether a kind is uploaded as a zip package (as
// opposed to MCP, which is a JSON definition).
func marketPackageKind(kind string) bool {
	return kind == domain.MarketKindApps || kind == domain.MarketKindSkills || kind == domain.MarketKindWorkflows
}

func validateMarketVersion(v string) error {
	if !marketVerRe.MatchString(v) {
		return fmt.Errorf("版本号 %q 不合法（只能用字母、数字、点、下划线、加号和短横线）", v)
	}
	return nil
}

func validateMCPName(name string) error {
	if !marketMCPName.MatchString(name) || strings.Contains(name, "..") || strings.HasSuffix(name, "/") || strings.Contains(name, "//") {
		return fmt.Errorf("MCP 名称 %q 不合法（示例：io.github.example/weather）", name)
	}
	return nil
}

type mcpRemote struct {
	Type string `json:"type"`
	URL  string `json:"url"`
}

type mcpPackage struct {
	RegistryType string `json:"registryType"`
	Identifier   string `json:"identifier"`
}

type mcpServerDoc struct {
	Name        string       `json:"name"`
	Title       string       `json:"title"`
	Description string       `json:"description"`
	Version     string       `json:"version"`
	WebsiteURL  string       `json:"websiteUrl"`
	Remotes     []mcpRemote  `json:"remotes"`
	Packages    []mcpPackage `json:"packages"`
}

func validateMCPInstallable(remotes []mcpRemote, packages []mcpPackage) error {
	if len(remotes) == 0 && len(packages) == 0 {
		return errors.New("MCP 定义至少要有一个 remotes 或 packages 条目")
	}
	for _, r := range remotes {
		if r.Type != "streamable-http" && r.Type != "sse" {
			return fmt.Errorf("不支持的远程连接方式 %q（只支持 streamable-http 或 sse）", r.Type)
		}
		u, err := url.Parse(strings.TrimSpace(r.URL))
		if err != nil || (u.Scheme != schemeHTTP && u.Scheme != schemeHTTPS) || u.Host == "" {
			return fmt.Errorf("远程地址 %q 不合法", r.URL)
		}
	}
	for _, p := range packages {
		switch p.RegistryType {
		case "npm", "pypi", "oci":
		default:
			return fmt.Errorf("不支持的包类型 %q（只支持 npm、pypi、oci）", p.RegistryType)
		}
		if strings.TrimSpace(p.Identifier) == "" {
			return errors.New("packages 里的 identifier 不能为空")
		}
	}
	return nil
}

func lastPathSegment(name string) string {
	if i := strings.LastIndex(name, "/"); i >= 0 {
		return name[i+1:]
	}
	return name
}

func mcpPublisher(name string) string {
	ns := name
	if i := strings.LastIndex(ns, "/"); i >= 0 {
		ns = ns[:i]
	}
	if i := strings.LastIndex(ns, "."); i >= 0 {
		ns = ns[i+1:]
	}
	return ns
}

// --- archive validation ---

type archiveLayout struct {
	files   map[string]*zip.File
	total   int64
	fileCnt int
	topDirs map[string]bool
}

func inspectArchive(path string) (*archiveLayout, *zip.ReadCloser, error) {
	zr, err := zip.OpenReader(path)
	if err != nil {
		return nil, nil, errors.New("不是有效的 zip 压缩包")
	}
	layout := &archiveLayout{files: map[string]*zip.File{}, topDirs: map[string]bool{}}
	fail := func(err error) (*archiveLayout, *zip.ReadCloser, error) {
		_ = zr.Close()
		return nil, nil, err
	}
	for _, f := range zr.File {
		name := strings.ReplaceAll(f.Name, `\`, "/")
		name = strings.TrimPrefix(name, "./")
		if name == "" || strings.HasSuffix(name, "/") {
			continue
		}
		if strings.HasPrefix(name, "__MACOSX/") || strings.HasSuffix(name, ".DS_Store") {
			continue
		}
		if strings.HasPrefix(name, "/") || !safeArchivePath(name) {
			return fail(fmt.Errorf("压缩包里的路径 %q 不合法", f.Name))
		}
		layout.fileCnt++
		if layout.fileCnt > maxMarketArchiveFiles {
			return fail(fmt.Errorf("压缩包里的文件太多（最多 %d 个）", maxMarketArchiveFiles))
		}
		if f.UncompressedSize64 > uint64(maxMarketArchiveBytes) {
			return fail(fmt.Errorf("压缩包解开后太大（最多 %d MB）", maxMarketArchiveBytes>>20))
		}
		layout.total += int64(f.UncompressedSize64)
		if layout.total > maxMarketArchiveBytes {
			return fail(fmt.Errorf("压缩包解开后太大（最多 %d MB）", maxMarketArchiveBytes>>20))
		}
		layout.files[name] = f
		if i := strings.IndexByte(name, '/'); i >= 0 {
			layout.topDirs[name[:i]] = true
		}
	}
	if len(layout.files) == 0 {
		return fail(errors.New("压缩包是空的"))
	}
	return layout, zr, nil
}

func safeArchivePath(name string) bool {
	segs := strings.Split(name, "/")
	if len(segs) > 16 {
		return false
	}
	for _, s := range segs {
		if s == "" || s == "." || s == ".." {
			return false
		}
	}
	return true
}

func (l *archiveLayout) readFile(rel string) ([]byte, error) {
	f, ok := l.files[rel]
	if !ok && len(l.topDirs) == 1 {
		for dir := range l.topDirs {
			f, ok = l.files[dir+"/"+rel]
		}
	}
	if !ok {
		return nil, fmt.Errorf("压缩包里缺少 %s", rel)
	}
	if f.UncompressedSize64 > uint64(maxMarketMetaBytes) {
		return nil, fmt.Errorf("%s 太大", rel)
	}
	rc, err := f.Open()
	if err != nil {
		return nil, fmt.Errorf("读取 %s 失败：%w", rel, err)
	}
	defer func() { _ = rc.Close() }()
	data, err := io.ReadAll(io.LimitReader(rc, maxMarketMetaBytes+1))
	if err != nil {
		return nil, fmt.Errorf("读取 %s 失败：%w", rel, err)
	}
	if len(data) > maxMarketMetaBytes {
		return nil, fmt.Errorf("%s 太大", rel)
	}
	return data, nil
}

func validateAppPackage(path string) (domain.MarketItem, []string, json.RawMessage, error) {
	layout, zr, err := inspectArchive(path)
	if err != nil {
		return domain.MarketItem{}, nil, nil, err
	}
	defer func() { _ = zr.Close() }()
	raw, err := layout.readFile("manifest.json")
	if err != nil {
		return domain.MarketItem{}, nil, nil, errors.New("压缩包里没有 manifest.json，不是一个应用包")
	}
	var m appManifestPreview
	if uErr := json.Unmarshal(raw, &m); uErr != nil {
		return domain.MarketItem{}, nil, nil, fmt.Errorf("manifest.json 格式不正确：%w", uErr)
	}
	if !marketAppIDRe.MatchString(m.ID) {
		return domain.MarketItem{}, nil, nil, fmt.Errorf("应用 id %q 不合法（只能用小写字母、数字和短横线）", m.ID)
	}
	if m.Kind != "" && m.Kind != "hosted" && m.Kind != "frontend" {
		return domain.MarketItem{}, nil, nil, fmt.Errorf("应用形态 %q 不支持（只支持 hosted 或 frontend）", m.Kind)
	}
	if strings.TrimSpace(m.Name) == "" {
		m.Name = m.ID
	}
	if m.Version == "" {
		m.Version = defaultMarketVersion
	}
	if m.Capabilities == nil {
		m.Capabilities = []string{}
	}
	preview, err := buildAppPreview(layout, m)
	if err != nil {
		return domain.MarketItem{}, nil, nil, err
	}
	return domain.MarketItem{
		ID:           m.ID,
		Name:         strings.TrimSpace(m.Name),
		Description:  strings.TrimSpace(m.Description),
		Publisher:    strings.TrimSpace(m.Author),
		Version:      m.Version,
		Capabilities: m.Capabilities,
		Categories:   []string{},
	}, m.Capabilities, preview, nil
}

func validateSkillPackage(path, filename, versionOverride string) (domain.MarketItem, json.RawMessage, error) {
	layout, zr, err := inspectArchive(path)
	if err != nil {
		return domain.MarketItem{}, nil, err
	}
	defer func() { _ = zr.Close() }()
	raw, err := layout.readFile("SKILL.md")
	if err != nil {
		return domain.MarketItem{}, nil, errors.New("压缩包里没有 SKILL.md，不是一个技能包")
	}
	fm := parseSkillFrontmatter(string(raw))
	name := fm["name"]
	if name == "" && len(layout.topDirs) == 1 {
		for dir := range layout.topDirs {
			name = dir
		}
	}
	if name == "" {
		base := strings.TrimSuffix(filepath.Base(filename), filepath.Ext(filename))
		name = slugifySkillName(base)
	}
	if !marketSkillID.MatchString(name) {
		return domain.MarketItem{}, nil, fmt.Errorf("技能名称 %q 不合法（SKILL.md 的 name 只能用字母、数字、点、下划线和短横线）", name)
	}
	version := fm["version"]
	if version == "" {
		version = strings.TrimSpace(versionOverride)
	}
	if version == "" {
		version = defaultMarketVersion
	}
	preview, err := buildSkillPreview(layout, string(raw))
	if err != nil {
		return domain.MarketItem{}, nil, err
	}
	return domain.MarketItem{
		ID:          name,
		Name:        name,
		Description: strings.TrimSpace(fm["description"]),
		Version:     version,
		Categories:  []string{},
	}, preview, nil
}

func parseSkillFrontmatter(content string) map[string]string {
	out := map[string]string{}
	content = strings.TrimPrefix(content, "\ufeff")
	lines := strings.Split(content, "\n")
	if len(lines) == 0 || strings.TrimSpace(lines[0]) != "---" {
		return out
	}
	for _, line := range lines[1:] {
		t := strings.TrimSpace(line)
		if t == "---" {
			break
		}
		k, v, ok := strings.Cut(t, ":")
		if !ok {
			continue
		}
		key := strings.ToLower(strings.TrimSpace(k))
		switch key {
		case "name", "description", fieldVersion:
			out[key] = strings.Trim(strings.TrimSpace(v), `"'`)
		}
	}
	return out
}

func slugifySkillName(s string) string {
	var b strings.Builder
	for _, r := range strings.ToLower(strings.TrimSpace(s)) {
		switch {
		case r >= 'a' && r <= 'z', r >= '0' && r <= '9', r == '.', r == '_', r == '-':
			b.WriteRune(r)
		default:
			b.WriteByte('-')
		}
	}
	return strings.Trim(b.String(), "-")
}
