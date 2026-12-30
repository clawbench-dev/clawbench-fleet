package fleet

import (
	"archive/zip"
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"clawbench-fleet/internal/domain"
)

func testZip(t *testing.T, files map[string]string) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for name, content := range files {
		w, err := zw.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := w.Write([]byte(content)); err != nil {
			t.Fatal(err)
		}
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func TestMarketUploadAppAndIndex(t *testing.T) {
	svc := newService(t)
	manifest := `{"id":"hello","name":"Hello App","kind":"frontend","version":"1.2.0","description":"say hi","author":"team","capabilities":["fs_read"]}`
	pkg := testZip(t, map[string]string{
		"hello/manifest.json": manifest,
		"hello/index.html":    "<h1>hi</h1>",
	})
	item, err := svc.UploadMarketPackage(domain.MarketKindApps, bytes.NewReader(pkg), "hello.zip", "")
	if err != nil {
		t.Fatalf("upload app: %v", err)
	}
	if item.ID != "hello" || item.Name != "Hello App" || item.Version != "1.2.0" || item.Publisher != "team" {
		t.Fatalf("item = %+v", item)
	}
	sum := sha256.Sum256(pkg)
	if item.SHA256 != hex.EncodeToString(sum[:]) || item.SizeBytes != int64(len(pkg)) {
		t.Fatalf("hash/size mismatch: %+v", item)
	}
	if len(item.Capabilities) != 1 || item.Capabilities[0] != "fs_read" {
		t.Fatalf("capabilities = %+v", item.Capabilities)
	}

	// Same version again is refused.
	if _, err := svc.UploadMarketPackage(domain.MarketKindApps, bytes.NewReader(pkg), "hello.zip", ""); err == nil {
		t.Fatal("duplicate version should be refused")
	}

	// A second version becomes the latest.
	manifest2 := `{"id":"hello","name":"Hello App","kind":"frontend","version":"1.3.0"}`
	pkg2 := testZip(t, map[string]string{"manifest.json": manifest2})
	if _, err := svc.UploadMarketPackage(domain.MarketKindApps, bytes.NewReader(pkg2), "hello.zip", ""); err != nil {
		t.Fatalf("upload v2: %v", err)
	}
	items, err := svc.MarketList(domain.MarketKindApps)
	if err != nil || len(items) != 1 || items[0].Version != "1.3.0" {
		t.Fatalf("list = %+v err=%v", items, err)
	}
	detail, err := svc.MarketItemDetail(domain.MarketKindApps, "hello")
	if err != nil || len(detail.Versions) != 2 {
		t.Fatalf("detail = %+v err=%v", detail, err)
	}

	idx, err := svc.AppsIndex("http://127.0.0.1:30000")
	if err != nil {
		t.Fatal(err)
	}
	if len(idx.Apps) != 1 || idx.Apps[0].ZipURL != "http://127.0.0.1:30000/market/apps/packages/hello/1.3.0" {
		t.Fatalf("index = %+v", idx)
	}
	if idx.Apps[0].Capabilities == nil {
		t.Fatal("capabilities must be an array, not null")
	}

	// Public download resolves the latest version.
	path, err := svc.GetMarketPackage(domain.MarketKindApps, "hello", "")
	if err != nil {
		t.Fatal(err)
	}
	if _, statErr := os.Stat(path); statErr != nil {
		t.Fatalf("package file missing: %v", statErr)
	}
	dl, err := svc.GetMarketDownload(domain.MarketKindApps, "hello", "1.2.0")
	if err != nil || dl.Filename != "hello-1.2.0.zip" || dl.Path == "" {
		t.Fatalf("download = %+v err=%v", dl, err)
	}
	if _, err := svc.GetMarketPackage(domain.MarketKindMCP, "hello", ""); err == nil {
		t.Fatal("MCP has no package")
	}
	if _, err := svc.GetMarketDownload(domain.MarketKindApps, "missing", ""); err == nil {
		t.Fatal("missing item should error")
	}

	// Delete removes the files.
	if err := svc.DeleteMarketItem(domain.MarketKindApps, "hello"); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.MarketList(domain.MarketKindApps); err != nil {
		t.Fatal(err)
	}
	if _, statErr := os.Stat(path); !os.IsNotExist(statErr) {
		t.Fatalf("package file should be removed, stat err = %v", statErr)
	}
	if err := svc.DeleteMarketItem(domain.MarketKindApps, "hello"); err == nil {
		t.Fatal("deleting a missing item should error")
	}
}

func TestMarketUploadAppValidation(t *testing.T) {
	svc := newService(t)
	cases := []struct {
		name  string
		files map[string]string
	}{
		{"not a zip", nil},
		{"missing manifest", map[string]string{"hello/index.html": "x"}},
		{"bad id", map[string]string{"manifest.json": `{"id":"Bad_ID","name":"x"}`}},
		{"bad kind", map[string]string{"manifest.json": `{"id":"ok","kind":"weird"}`}},
		{"bad json", map[string]string{"manifest.json": `{`}},
		{"unsafe path", map[string]string{"../evil": "x", "manifest.json": `{"id":"ok"}`}},
		{"multiple top dirs", map[string]string{"a/manifest.json": `{"id":"ok"}`, "b/x": "1"}},
	}
	for _, tc := range cases {
		var data []byte
		if tc.files == nil {
			data = []byte("not a zip")
		} else {
			data = testZip(t, tc.files)
		}
		if _, err := svc.UploadMarketPackage(domain.MarketKindApps, bytes.NewReader(data), "a.zip", ""); err == nil {
			t.Fatalf("%s: upload should fail", tc.name)
		}
	}
	if _, err := svc.UploadMarketPackage(domain.MarketKindApps, bytes.NewReader(nil), "a.zip", ""); err == nil {
		t.Fatal("empty upload should fail")
	}
	if _, err := svc.UploadMarketPackage(domain.MarketKindMCP, bytes.NewReader([]byte("x")), "a.zip", ""); err == nil {
		t.Fatal("MCP upload should be refused")
	}
	// Version from manifest that fails the version rule.
	badVer := testZip(t, map[string]string{"manifest.json": `{"id":"ok","version":"bad version"}`})
	if _, err := svc.UploadMarketPackage(domain.MarketKindApps, bytes.NewReader(badVer), "a.zip", ""); err == nil {
		t.Fatal("bad version should be refused")
	}
}

func TestMarketUploadSkill(t *testing.T) {
	svc := newService(t)
	skillMD := "---\nname: find-skills\ndescription: Find things\nversion: 2.0.0\n---\n# body\n"
	pkg := testZip(t, map[string]string{
		"find-skills/SKILL.md":  skillMD,
		"find-skills/notes.txt": "hello",
	})
	item, err := svc.UploadMarketPackage(domain.MarketKindSkills, bytes.NewReader(pkg), "find-skills.zip", "")
	if err != nil {
		t.Fatalf("upload skill: %v", err)
	}
	if item.ID != "find-skills" || item.Description != "Find things" || item.Version != "2.0.0" {
		t.Fatalf("item = %+v", item)
	}
	idx, err := svc.SkillsIndex("http://127.0.0.1:30000")
	if err != nil || len(idx.Skills) != 1 {
		t.Fatalf("index = %+v err=%v", idx, err)
	}
	if idx.Skills[0].ZipURL != "http://127.0.0.1:30000/market/skills/packages/find-skills/2.0.0" {
		t.Fatalf("zip url = %q", idx.Skills[0].ZipURL)
	}

	// Version override applies when SKILL.md has no version.
	noVer := testZip(t, map[string]string{
		"SKILL.md": "---\nname: helper\ndescription: Help\n---\n",
	})
	item2, err := svc.UploadMarketPackage(domain.MarketKindSkills, bytes.NewReader(noVer), "whatever.zip", "1.5.0")
	if err != nil || item2.ID != "helper" || item2.Version != "1.5.0" {
		t.Fatalf("item2 = %+v err=%v", item2, err)
	}
	// Fallback version and name from the file name.
	plain := testZip(t, map[string]string{"SKILL.md": "---\ndescription: x\n---\n"})
	item3, err := svc.UploadMarketPackage(domain.MarketKindSkills, bytes.NewReader(plain), "My Skill.zip", "")
	if err != nil || item3.ID != "my-skill" || item3.Version != "1.0.0" {
		t.Fatalf("item3 = %+v err=%v", item3, err)
	}

	// Missing SKILL.md and unsafe names are rejected.
	if _, err := svc.UploadMarketPackage(domain.MarketKindSkills, bytes.NewReader(testZip(t, map[string]string{"a.txt": "x"})), "a.zip", ""); err == nil {
		t.Fatal("skill without SKILL.md should fail")
	}
	badName := testZip(t, map[string]string{"SKILL.md": "---\nname: bad name\n---\n"})
	if _, err := svc.UploadMarketPackage(domain.MarketKindSkills, bytes.NewReader(badName), "a.zip", ""); err == nil {
		t.Fatal("unsafe skill name should fail")
	}
	badVer := testZip(t, map[string]string{"SKILL.md": "---\nname: ok\n---\n"})
	if _, err := svc.UploadMarketPackage(domain.MarketKindSkills, bytes.NewReader(badVer), "a.zip", "bad version"); err == nil {
		t.Fatal("bad version should fail")
	}
}

func TestMarketSaveMCP(t *testing.T) {
	svc := newService(t)
	remote := `{"name":"io.github.example/weather","title":"天气","description":"查天气","version":"1.0.0","remotes":[{"type":"streamable-http","url":"https://mcp.example.com/mcp"}]}`
	item, err := svc.SaveMarketMCP([]byte(remote))
	if err != nil {
		t.Fatalf("save remote: %v", err)
	}
	if item.ID != "io.github.example/weather" || item.Name != "天气" || item.Publisher != "example" {
		t.Fatalf("item = %+v", item)
	}
	if _, err := svc.SaveMarketMCP([]byte(remote)); err == nil {
		t.Fatal("duplicate MCP version should fail")
	}

	// Package-only definition.
	pkg := `{"name":"io.github.example/files","version":"1.0.0","packages":[{"registryType":"npm","identifier":"@example/files","version":"1.0.0","runtimeHint":"npx"}]}`
	if _, err := svc.SaveMarketMCP([]byte(pkg)); err != nil {
		t.Fatalf("save package: %v", err)
	}

	list, err := svc.MCPServers("", 50)
	if err != nil {
		t.Fatal(err)
	}
	servers, _ := list["servers"].([]map[string]any)
	if len(servers) != 2 {
		t.Fatalf("servers = %d", len(servers))
	}
	search, _ := svc.MCPServers("weather", 50)
	if got := marketServerCount(t, search); got != 1 {
		t.Fatalf("search returned %d", got)
	}
	limited, _ := svc.MCPServers("", 1)
	if got := marketServerCount(t, limited); got != 1 {
		t.Fatalf("limit returned %d", got)
	}
	detail, err := svc.MCPServerDetail("io.github.example/weather")
	if err != nil {
		t.Fatal(err)
	}
	raw, _ := json.Marshal(detail)
	if !strings.Contains(string(raw), "mcp.example.com") {
		t.Fatalf("detail = %s", raw)
	}
	if _, err := svc.MCPServerDetail("missing"); err == nil {
		t.Fatal("missing MCP should error")
	}
	dl, err := svc.GetMarketDownload(domain.MarketKindMCP, "io.github.example/weather", "")
	if err != nil || dl.Data == nil || !strings.HasSuffix(dl.Filename, ".json") {
		t.Fatalf("download = %+v err=%v", dl, err)
	}

	bad := []string{
		``,
		`{`,
		`{"name":"bad name!","version":"1.0.0","remotes":[{"type":"streamable-http","url":"https://x"}]}`,
		`{"name":"io.github.a/b","version":"1.0.0"}`,
		`{"name":"io.github.a/b","version":"1.0.0","remotes":[{"type":"ws","url":"https://x"}]}`,
		`{"name":"io.github.a/b","version":"1.0.0","remotes":[{"type":"sse","url":"ftp://x"}]}`,
		`{"name":"io.github.a/b","version":"1.0.0","packages":[{"registryType":"cargo","identifier":"x"}]}`,
		`{"name":"io.github.a/b","version":"1.0.0","packages":[{"registryType":"npm"}]}`,
		`{"name":"io.github.a/b","version":"bad version","remotes":[{"type":"sse","url":"https://x"}]}`,
	}
	for i, body := range bad {
		if _, err := svc.SaveMarketMCP([]byte(body)); err == nil {
			t.Fatalf("bad case %d should fail: %s", i, body)
		}
	}
}

func TestMarketBaseURLAndSources(t *testing.T) {
	svc := newService(t)
	svc.Cfg.Listen = "0.0.0.0:30000"
	if got := svc.MarketBaseURL(); got != "http://127.0.0.1:30000" {
		t.Fatalf("base url = %q", got)
	}
	svc.Cfg.Listen = "10.0.0.5:31000"
	if got := svc.MarketBaseURL(); got != "http://10.0.0.5:31000" {
		t.Fatalf("base url = %q", got)
	}
	svc.Cfg.Listen = "[::1]:31000"
	if got := svc.MarketBaseURL(); got != "http://[::1]:31000" {
		t.Fatalf("ipv6 loopback base url = %q", got)
	}
	svc.Cfg.Listen = "[::]:31000"
	if got := svc.MarketBaseURL(); got != "http://[::1]:31000" {
		t.Fatalf("ipv6 wildcard base url = %q", got)
	}
	svc.Cfg.Listen = "0.0.0.0:30000"
	svc.Cfg.TLS.CertDir = "/etc/fleet/certs"
	if got := svc.MarketBaseURL(); got != "https://127.0.0.1:30000" {
		t.Fatalf("tls base url = %q", got)
	}
	svc.Cfg.Market.BaseURL = "https://market.example.com/"
	if got := svc.MarketBaseURL(); got != "https://market.example.com" {
		t.Fatalf("override base url = %q", got)
	}
	svc.Cfg.Market.BaseURL = ""
	svc.Cfg.TLS.CertDir = ""
	svc.Cfg.Listen = "bad"
	if got := svc.MarketBaseURL(); got != "http://127.0.0.1:30000" {
		t.Fatalf("fallback base url = %q", got)
	}
	svc.Cfg.Listen = "0.0.0.0:30000"
	urls := svc.MarketSourceURLs()
	if urls[domain.MarketKindApps] != "http://127.0.0.1:30000/market/apps/index.json" {
		t.Fatalf("urls = %+v", urls)
	}
	types := MarketSourceTypes()
	if types[domain.MarketKindSkills] != "clawbench-skill-index" {
		t.Fatalf("types = %+v", types)
	}
}

func TestApplyMarketSourcesPreservesTenantSources(t *testing.T) {
	svc := newService(t)
	cfg := map[string]any{
		"markets": map[string]any{
			"apps": map[string]any{
				"sources": []any{
					map[string]any{"id": "custom", "name": "Custom", "type": "clawbench-app-index", "url": "https://x/index.json"},
					map[string]any{"id": MarketSourceID, "name": "old", "type": "x", "url": "http://old"},
				},
			},
			"skills": map[string]any{"disabled": []any{"skillssh"}},
		},
	}
	svc.applyMarketSources(cfg)
	markets := mustMarketMap(t, cfg["markets"])
	apps := mustMarketSlice(t, mustMarketMap(t, markets["apps"])["sources"])
	if len(apps) != 2 {
		t.Fatalf("apps sources = %+v", apps)
	}
	first := mustMarketMap(t, apps[0])
	if first["id"] != "custom" {
		t.Fatalf("custom source lost: %+v", apps)
	}
	last := mustMarketMap(t, apps[1])
	if last["id"] != MarketSourceID || last["type"] != "clawbench-app-index" {
		t.Fatalf("fleet source = %+v", last)
	}
	skills := mustMarketMap(t, markets["skills"])
	if _, ok := skills["disabled"]; !ok {
		t.Fatal("disabled list must be preserved")
	}
	if len(mustMarketSlice(t, skills["sources"])) != 1 {
		t.Fatalf("skills sources = %+v", skills["sources"])
	}

	// Hosted sources now ride along with the config center response instead of
	// being written into the tenant's config.yaml (Clawbench pulls them).
	alice := createRunning(t, svc, "alice")
	data, err := os.ReadFile(svc.tenantConfigPath(alice))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(data), "markets") {
		t.Fatalf("tenant config must not carry enterprise markets anymore:\n%s", data)
	}
	served := map[string]any{}
	svc.MergeHostedMarkets(served)
	servedMarkets := mustMarketMap(t, served["markets"])
	for _, kind := range []string{domain.MarketKindApps, domain.MarketKindSkills, domain.MarketKindMCP} {
		if len(mustMarketSlice(t, mustMarketMap(t, servedMarkets[kind])["sources"])) != 1 {
			t.Fatalf("served markets missing %s: %+v", kind, servedMarkets)
		}
	}
	if _, err := os.Stat(filepath.Join(svc.MarketDir(), "tmp")); !os.IsNotExist(err) {
		t.Fatalf("upload temp dir should not exist before any upload: %v", err)
	}
}

func marketServerCount(t *testing.T, res map[string]any) int {
	t.Helper()
	servers, ok := res["servers"].([]map[string]any)
	if !ok {
		t.Fatalf("servers is not a list: %+v", res["servers"])
	}
	return len(servers)
}

func mustMarketMap(t *testing.T, v any) map[string]any {
	t.Helper()
	m, ok := v.(map[string]any)
	if !ok {
		t.Fatalf("value is not a map: %+v", v)
	}
	return m
}

func mustMarketSlice(t *testing.T, v any) []any {
	t.Helper()
	s, ok := v.([]any)
	if !ok {
		t.Fatalf("value is not a slice: %+v", v)
	}
	return s
}

func TestMarketSaveMCPDefaultsVersionInStoredJSON(t *testing.T) {
	svc := newService(t)
	raw := `{"name":"io.github.example/nover","title":"NoVer","remotes":[{"type":"sse","url":"https://mcp.example.com/sse"}]}`
	item, err := svc.SaveMarketMCP([]byte(raw))
	if err != nil {
		t.Fatal(err)
	}
	if item.Version != "1.0.0" {
		t.Fatalf("version = %q", item.Version)
	}
	detail, err := svc.MCPServerDetail("io.github.example/nover")
	if err != nil {
		t.Fatal(err)
	}
	server, ok := detail["server"].(json.RawMessage)
	if !ok {
		t.Fatalf("server type = %T", detail["server"])
	}
	var doc map[string]any
	if err := json.Unmarshal(server, &doc); err != nil {
		t.Fatal(err)
	}
	if doc["version"] != "1.0.0" {
		t.Fatalf("stored server.json = %s", server)
	}
	if _, err := svc.SaveMarketMCP([]byte(`[]`)); err == nil {
		t.Fatal("non-object JSON should be refused")
	}
}

func TestMarketUploadConcurrentSameVersionKeepsWinnerFile(t *testing.T) {
	svc := newService(t)
	pkgA := testZip(t, map[string]string{"manifest.json": `{"id":"race","name":"Race A","version":"1.0.0"}`})
	pkgB := testZip(t, map[string]string{"manifest.json": `{"id":"race","name":"Race B","version":"1.0.0"}`})
	var wg sync.WaitGroup
	errs := make([]error, 2)
	for i, pkg := range [][]byte{pkgA, pkgB} {
		wg.Add(1)
		go func(i int, pkg []byte) {
			defer wg.Done()
			_, errs[i] = svc.UploadMarketPackage(domain.MarketKindApps, bytes.NewReader(pkg), "race.zip", "")
		}(i, pkg)
	}
	wg.Wait()
	if (errs[0] == nil) == (errs[1] == nil) {
		t.Fatalf("exactly one upload should win, errs = %v", errs)
	}
	path, err := svc.GetMarketPackage(domain.MarketKindApps, "race", "1.0.0")
	if err != nil {
		t.Fatalf("winner package missing: %v", err)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256(data)
	item, err := svc.MarketItemDetail(domain.MarketKindApps, "race")
	if err != nil {
		t.Fatal(err)
	}
	if item.SHA256 != hex.EncodeToString(sum[:]) {
		t.Fatalf("stored sha does not match the file on disk")
	}
}

func TestApplyMarketSourcesHonorsDisabledFleetSource(t *testing.T) {
	svc := newService(t)
	cfg := map[string]any{
		"markets": map[string]any{
			"apps": map[string]any{"disabled": []any{MarketSourceID}},
		},
	}
	svc.applyMarketSources(cfg)
	apps := mustMarketMap(t, mustMarketMap(t, cfg["markets"])["apps"])
	if sources := mustMarketSlice(t, apps["sources"]); len(sources) != 0 {
		t.Fatalf("disabled fleet source should not be re-added: %+v", sources)
	}
}

func TestMarketSkillPackageStripsBOM(t *testing.T) {
	svc := newService(t)
	pkg := testZip(t, map[string]string{
		"SKILL.md": "\ufeff---\nname: bom-skill\ndescription: with bom\n---\n",
	})
	item, err := svc.UploadMarketPackage(domain.MarketKindSkills, bytes.NewReader(pkg), "bom.zip", "")
	if err != nil {
		t.Fatalf("BOM skill upload: %v", err)
	}
	if item.ID != "bom-skill" || item.Description != "with bom" {
		t.Fatalf("item = %+v", item)
	}
}

func TestApplyMarketSourcesWritesToken(t *testing.T) {
	svc := newService(t)
	svc.Cfg.Market.Token = "secret-token"
	cfg := map[string]any{}
	svc.applyMarketSources(cfg)
	apps := mustMarketMap(t, mustMarketMap(t, cfg["markets"])["apps"])
	sources := mustMarketSlice(t, apps["sources"])
	if len(sources) != 1 {
		t.Fatalf("sources = %+v", sources)
	}
	src := mustMarketMap(t, sources[0])
	if src["token"] != "secret-token" {
		t.Fatalf("token not written into source: %+v", src)
	}
}
