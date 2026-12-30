//go:build integration

package httpapi_test

import (
	"bytes"
	"encoding/json"
	"mime/multipart"
	"net/http"
	"strings"
	"testing"
)

func workflowPackageZip(t *testing.T, id, name string) []byte {
	t.Helper()
	pkg := map[string]any{
		"id":          id,
		"name":        name,
		"description": "演示流程",
		"version":     "1.0.0",
		"graph": map[string]any{
			"version": 1,
			"nodes": []any{
				map[string]any{"id": "n1", "type": "agent", "name": "第一步", "agentId": "a1", "prompt": "做第一步"},
				map[string]any{"id": "n2", "type": "agent", "name": "第二步", "agentId": "a2", "prompt": "做第二步"},
			},
			"edges": []any{
				map[string]any{"id": "e1", "from": "n1", "to": "n2"},
			},
		},
	}
	raw, err := json.Marshal(pkg)
	if err != nil {
		t.Fatal(err)
	}
	return marketZip(t, map[string]string{"workflow.json": string(raw)})
}

// multipartFiles posts several files under the same multipart field.
func (p *platform) multipartFiles(path string, files map[string][]byte) (int, []byte) {
	p.t.Helper()
	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)
	for name, content := range files {
		part, err := mw.CreateFormFile("file", name)
		if err != nil {
			p.t.Fatal(err)
		}
		if _, err := part.Write(content); err != nil {
			p.t.Fatal(err)
		}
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
	data, _ := readAll(resp.Body)
	return resp.StatusCode, data
}

func readAll(r interface{ Read([]byte) (int, error) }) ([]byte, error) {
	var out []byte
	buf := make([]byte, 4096)
	for {
		n, err := r.Read(buf)
		out = append(out, buf[:n]...)
		if err != nil {
			return out, nil
		}
	}
}

func TestIntegrationWorkflowMarketAndBatchUpload(t *testing.T) {
	p := start(t)
	p.login()

	// Single workflow upload.
	pkg := workflowPackageZip(t, "weekly", "周报整理")
	status, body := p.multipartFields("/api/market/upload?kind=workflows", nil, "file", "weekly.zip", pkg)
	if status != http.StatusCreated {
		t.Fatalf("upload workflow = %d: %s", status, body)
	}

	// Detail carries the preview (nodes + prompts) and the download counter.
	var detail struct {
		Item struct {
			ID        string `json:"id"`
			Downloads int64  `json:"downloads"`
			Preview   struct {
				Kind  string `json:"kind"`
				Nodes []struct {
					Name   string `json:"name"`
					Prompt string `json:"prompt"`
				} `json:"nodes"`
				Edges []struct {
					From string `json:"from"`
					To   string `json:"to"`
				} `json:"edges"`
			} `json:"preview"`
		} `json:"item"`
	}
	p.expect(http.MethodGet, "/api/market/item?kind=workflows&id=weekly", nil, http.StatusOK, &detail)
	if detail.Item.Preview.Kind != "workflows" || len(detail.Item.Preview.Nodes) != 2 || len(detail.Item.Preview.Edges) != 1 {
		t.Fatalf("workflow preview = %+v", detail.Item.Preview)
	}
	if detail.Item.Preview.Nodes[0].Prompt != "做第一步" {
		t.Fatalf("node prompt = %+v", detail.Item.Preview.Nodes[0])
	}
	if detail.Item.Downloads != 0 {
		t.Fatalf("downloads before download = %d", detail.Item.Downloads)
	}

	// Public workflow index and package download.
	var wfIndex struct {
		SchemaVersion int `json:"schemaVersion"`
		Workflows     []struct {
			ID     string `json:"id"`
			ZipURL string `json:"zipUrl"`
		} `json:"workflows"`
	}
	p.expect(http.MethodGet, "/market/workflows/index.json", nil, http.StatusOK, &wfIndex)
	if wfIndex.SchemaVersion != 1 || len(wfIndex.Workflows) != 1 || wfIndex.Workflows[0].ID != "weekly" {
		t.Fatalf("workflow index = %+v", wfIndex)
	}
	var info struct {
		BaseURL string            `json:"base_url"`
		Sources map[string]string `json:"sources"`
	}
	p.expect(http.MethodGet, "/api/market/info", nil, http.StatusOK, &info)
	if info.Sources["workflows"] == "" {
		t.Fatalf("workflow source missing: %+v", info.Sources)
	}
	zipPath := strings.TrimPrefix(wfIndex.Workflows[0].ZipURL, info.BaseURL)
	if status, data := p.do(http.MethodGet, zipPath, nil); status != http.StatusOK || !bytes.Equal(data, pkg) {
		t.Fatalf("public workflow download = %d", status)
	}

	// The public download bumped the counter; admin download bumps it again.
	p.expect(http.MethodGet, "/api/market/item?kind=workflows&id=weekly", nil, http.StatusOK, &detail)
	if detail.Item.Downloads != 1 {
		t.Fatalf("downloads after public download = %d", detail.Item.Downloads)
	}
	if status, _ := p.do(http.MethodGet, "/api/market/item/download?kind=workflows&id=weekly&version=1.0.0", nil); status != http.StatusOK {
		t.Fatalf("admin workflow download = %d", status)
	}
	p.expect(http.MethodGet, "/api/market/item?kind=workflows&id=weekly", nil, http.StatusOK, &detail)
	if detail.Item.Downloads != 2 {
		t.Fatalf("downloads after admin download = %d", detail.Item.Downloads)
	}

	// Batch upload: two good skills and one bad package. The good ones land,
	// the bad one is reported in errors without failing the request.
	skillA := marketZip(t, map[string]string{"SKILL.md": "---\nname: skill-a\ndescription: A\n---\n"})
	skillB := marketZip(t, map[string]string{"SKILL.md": "---\nname: skill-b\ndescription: B\n---\n"})
	status, body = p.multipartFiles("/api/market/upload-batch?kind=skills", map[string][]byte{
		"a.zip": skillA, "b.zip": skillB, "bad.zip": []byte("not a zip"),
	})
	if status != http.StatusCreated {
		t.Fatalf("batch upload = %d: %s", status, body)
	}
	var batch struct {
		Items []struct {
			ID string `json:"id"`
		} `json:"items"`
		Errors []struct {
			Filename string `json:"filename"`
			Error    string `json:"error"`
		} `json:"errors"`
	}
	if err := json.Unmarshal(body, &batch); err != nil {
		t.Fatalf("decode batch: %v", err)
	}
	if len(batch.Items) != 2 || len(batch.Errors) != 1 || batch.Errors[0].Filename != "bad.zip" {
		t.Fatalf("batch result = %+v", batch)
	}

	// A batch with no files is rejected.
	if status, _ := p.do(http.MethodPost, "/api/market/upload-batch?kind=skills", []byte("x")); status != http.StatusBadRequest {
		t.Fatalf("empty batch = %d", status)
	}

	// The skills index now lists both uploaded skills.
	var skillsIndex struct {
		Skills []struct {
			ID string `json:"id"`
		} `json:"skills"`
	}
	p.expect(http.MethodGet, "/market/skills/index.json", nil, http.StatusOK, &skillsIndex)
	if len(skillsIndex.Skills) != 2 {
		t.Fatalf("skills index = %+v", skillsIndex)
	}

	// Delete the workflow and confirm the index is empty again.
	if status, _ := p.do(http.MethodDelete, "/api/market/item?kind=workflows&id=weekly", nil); status != http.StatusNoContent {
		t.Fatalf("delete workflow = %d", status)
	}
	p.expect(http.MethodGet, "/market/workflows/index.json", nil, http.StatusOK, &wfIndex)
	if len(wfIndex.Workflows) != 0 {
		t.Fatalf("workflow index after delete = %+v", wfIndex)
	}
}
