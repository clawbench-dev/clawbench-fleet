//go:build integration

package httpapi_test

import (
	"archive/zip"
	"bytes"
	"encoding/json"
	"io"
	"mime/multipart"
	"net/http"
	"net/url"
	"strings"
	"testing"
)

func marketZip(t *testing.T, files map[string]string) []byte {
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

func (p *platform) multipartFields(path string, fields map[string]string, fileField, filename string, content []byte) (int, []byte) {
	p.t.Helper()
	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)
	for k, v := range fields {
		if err := mw.WriteField(k, v); err != nil {
			p.t.Fatal(err)
		}
	}
	part, err := mw.CreateFormFile(fileField, filename)
	if err != nil {
		p.t.Fatal(err)
	}
	if _, err := part.Write(content); err != nil {
		p.t.Fatal(err)
	}
	if err := mw.Close(); err != nil {
		p.t.Fatal(err)
	}
	req, err := http.NewRequest(http.MethodPost, p.srv.URL+path, &buf)
	if err != nil {
		p.t.Fatal(err)
	}
	req.Header.Set("Content-Type", mw.FormDataContentType())
	req.Header.Set("Origin", p.srv.URL)
	resp, err := p.http.Do(req)
	if err != nil {
		p.t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	data, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, data
}

func TestIntegrationMarketFlow(t *testing.T) {
	p := start(t)

	// Admin endpoints need a session; public market endpoints do not.
	if status, _ := p.do(http.MethodGet, "/api/market/items?kind=apps", nil); status != http.StatusUnauthorized {
		t.Fatalf("admin market list without login = %d", status)
	}
	if status, _ := p.do(http.MethodGet, "/market/apps/index.json", nil); status != http.StatusOK {
		t.Fatalf("public apps index = %d", status)
	}
	if status, _ := p.do(http.MethodGet, "/market/skills/index.json", nil); status != http.StatusOK {
		t.Fatalf("public skills index = %d", status)
	}
	if status, _ := p.do(http.MethodGet, "/market/mcp/v0.1/servers", nil); status != http.StatusOK {
		t.Fatalf("public mcp list = %d", status)
	}
	if status, body := p.do(http.MethodGet, "/market/unknown/path", nil); status != http.StatusNotFound || !strings.Contains(string(body), "not_found") {
		t.Fatalf("unknown market path = %d: %s", status, body)
	}

	p.login()

	// Upload an app package.
	appPkg := marketZip(t, map[string]string{
		"hello/manifest.json": `{"id":"hello","name":"Hello","kind":"frontend","version":"1.0.0","description":"hi","author":"me","capabilities":["fs_read"]}`,
		"hello/index.html":    "<h1>hi</h1>",
	})
	status, body := p.multipartFields("/api/market/upload?kind=apps", nil, "file", "hello.zip", appPkg)
	if status != http.StatusCreated {
		t.Fatalf("upload app = %d: %s", status, body)
	}
	// A bad package and a missing file are rejected cleanly.
	if status, _ := p.multipartFields("/api/market/upload?kind=apps", nil, "file", "bad.zip", []byte("nope")); status != http.StatusBadRequest {
		t.Fatalf("bad app upload = %d", status)
	}
	if status, _ := p.do(http.MethodPost, "/api/market/upload?kind=apps", []byte("x")); status != http.StatusBadRequest {
		t.Fatalf("upload without multipart = %d", status)
	}

	// Upload a skill package with a version override.
	skillPkg := marketZip(t, map[string]string{
		"SKILL.md": "---\nname: find-skills\ndescription: Find things\n---\n",
	})
	status, body = p.multipartFields("/api/market/upload?kind=skills", map[string]string{"version": "1.2.0"}, "file", "skill.zip", skillPkg)
	if status != http.StatusCreated {
		t.Fatalf("upload skill = %d: %s", status, body)
	}

	// Save an MCP definition.
	mcpBody := map[string]any{
		"name":        "io.github.example/weather",
		"title":       "Weather",
		"description": "forecast",
		"version":     "1.0.0",
		"remotes":     []map[string]any{{"type": "streamable-http", "url": "https://mcp.example.com/mcp"}},
	}
	p.expect(http.MethodPost, "/api/market/mcp", mcpBody, http.StatusCreated, nil)
	if status, _ := p.do(http.MethodPost, "/api/market/mcp", []byte("{")); status != http.StatusBadRequest {
		t.Fatalf("bad mcp json = %d", status)
	}

	// Admin list/detail/info.
	var list struct {
		Items []struct {
			ID      string `json:"id"`
			Version string `json:"version"`
		} `json:"items"`
	}
	p.expect(http.MethodGet, "/api/market/items?kind=apps", nil, http.StatusOK, &list)
	if len(list.Items) != 1 || list.Items[0].ID != "hello" {
		t.Fatalf("apps list = %+v", list)
	}
	var detail struct {
		Item struct {
			ID       string `json:"id"`
			Versions []struct {
				Version string `json:"version"`
			} `json:"versions"`
		} `json:"item"`
	}
	p.expect(http.MethodGet, "/api/market/item?kind=skills&id=find-skills", nil, http.StatusOK, &detail)
	if len(detail.Item.Versions) != 1 || detail.Item.Versions[0].Version != "1.2.0" {
		t.Fatalf("skill detail = %+v", detail)
	}
	var info struct {
		BaseURL string            `json:"base_url"`
		Sources map[string]string `json:"sources"`
	}
	p.expect(http.MethodGet, "/api/market/info", nil, http.StatusOK, &info)
	if !strings.HasPrefix(info.BaseURL, "http://") || info.Sources["apps"] == "" {
		t.Fatalf("market info = %+v", info)
	}

	// Public app index points at a downloadable zip; download it and compare.
	var appsIndex struct {
		SchemaVersion int `json:"schemaVersion"`
		Apps          []struct {
			ID     string `json:"id"`
			ZipURL string `json:"zipUrl"`
			SHA256 string `json:"sha256"`
		} `json:"apps"`
	}
	p.expect(http.MethodGet, "/market/apps/index.json", nil, http.StatusOK, &appsIndex)
	if appsIndex.SchemaVersion != 1 || len(appsIndex.Apps) != 1 {
		t.Fatalf("apps index = %+v", appsIndex)
	}
	zipPath := strings.TrimPrefix(appsIndex.Apps[0].ZipURL, info.BaseURL)
	if !strings.HasPrefix(zipPath, "/market/apps/packages/") {
		t.Fatalf("zip url = %q", appsIndex.Apps[0].ZipURL)
	}
	if status, data := p.do(http.MethodGet, zipPath, nil); status != http.StatusOK || !bytes.Equal(data, appPkg) {
		t.Fatalf("public app download = %d, bytes match=%v", status, bytes.Equal(data, appPkg))
	}
	if status, _ := p.do(http.MethodGet, "/market/apps/packages/missing/1.0.0", nil); status != http.StatusNotFound {
		t.Fatalf("missing package = %d", status)
	}

	// Public skill index and download.
	var skillsIndex struct {
		Skills []struct {
			ID     string `json:"id"`
			ZipURL string `json:"zipUrl"`
		} `json:"skills"`
	}
	p.expect(http.MethodGet, "/market/skills/index.json", nil, http.StatusOK, &skillsIndex)
	if len(skillsIndex.Skills) != 1 || skillsIndex.Skills[0].ID != "find-skills" {
		t.Fatalf("skills index = %+v", skillsIndex)
	}
	skillPath := strings.TrimPrefix(skillsIndex.Skills[0].ZipURL, info.BaseURL)
	if status, data := p.do(http.MethodGet, skillPath, nil); status != http.StatusOK || !bytes.Equal(data, skillPkg) {
		t.Fatalf("public skill download = %d", status)
	}

	// Public MCP registry list and detail (name is one escaped path segment).
	var mcpList struct {
		Servers []struct {
			Server map[string]any `json:"server"`
		} `json:"servers"`
		Metadata map[string]any `json:"metadata"`
	}
	p.expect(http.MethodGet, "/market/mcp/v0.1/servers?version=latest&limit=10&search=weather", nil, http.StatusOK, &mcpList)
	if len(mcpList.Servers) != 1 || mcpList.Servers[0].Server["name"] != "io.github.example/weather" {
		t.Fatalf("mcp list = %+v", mcpList)
	}
	encoded := url.PathEscape("io.github.example/weather")
	var mcpDetail struct {
		Server map[string]any `json:"server"`
	}
	p.expect(http.MethodGet, "/market/mcp/v0.1/servers/"+encoded+"/versions/latest", nil, http.StatusOK, &mcpDetail)
	if mcpDetail.Server["title"] != "Weather" {
		t.Fatalf("mcp detail = %+v", mcpDetail)
	}
	if status, _ := p.do(http.MethodGet, "/market/mcp/v0.1/servers/nope/versions/latest", nil); status != http.StatusNotFound {
		t.Fatalf("missing mcp detail = %d", status)
	}

	// Admin downloads (zip and json).
	if status, data := p.do(http.MethodGet, "/api/market/item/download?kind=apps&id=hello&version=1.0.0", nil); status != http.StatusOK || !bytes.Equal(data, appPkg) {
		t.Fatalf("admin app download = %d", status)
	}
	if status, data := p.do(http.MethodGet, "/api/market/item/download?kind=mcp&id="+url.QueryEscape("io.github.example/weather"), nil); status != http.StatusOK || !json.Valid(data) {
		t.Fatalf("admin mcp download = %d: %s", status, data)
	}
	if status, _ := p.do(http.MethodGet, "/api/market/item/download?kind=apps&id=missing", nil); status != http.StatusNotFound {
		t.Fatalf("missing admin download = %d", status)
	}

	// Delete and confirm it is gone.
	if status, _ := p.do(http.MethodDelete, "/api/market/item?kind=apps&id=hello", nil); status != http.StatusNoContent {
		t.Fatalf("delete = %d", status)
	}
	if status, _ := p.do(http.MethodDelete, "/api/market/item?kind=apps&id=hello", nil); status != http.StatusNotFound {
		t.Fatalf("second delete = %d", status)
	}
	p.expect(http.MethodGet, "/api/market/items?kind=apps", nil, http.StatusOK, &list)
	if len(list.Items) != 0 {
		t.Fatalf("apps after delete = %+v", list)
	}
	if status, _ := p.do(http.MethodGet, "/api/market/items?kind=bogus", nil); status != http.StatusBadRequest {
		t.Fatalf("bad kind = %d", status)
	}
}
