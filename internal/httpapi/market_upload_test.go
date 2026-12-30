package httpapi

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/json"
	"io"
	"mime/multipart"
	"net/http"
	"testing"
)

func testSkillZip(t *testing.T, name string) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	w, err := zw.Create("SKILL.md")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := w.Write([]byte("---\nname: " + name + "\ndescription: " + name + "\n---\n")); err != nil {
		t.Fatal(err)
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

// uploadMany posts several files under the same multipart field in one request.
func (c *client) uploadMany(path string, files map[string][]byte) (int, []byte) {
	c.t.Helper()
	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)
	for name, content := range files {
		part, err := mw.CreateFormFile("file", name)
		if err != nil {
			c.t.Fatal(err)
		}
		if _, err := part.Write(content); err != nil {
			c.t.Fatal(err)
		}
	}
	if err := mw.Close(); err != nil {
		c.t.Fatal(err)
	}
	req, err := http.NewRequestWithContext(context.Background(), http.MethodPost, c.srv.URL+path, &buf)
	if err != nil {
		c.t.Fatal(err)
	}
	req.Header.Set("Content-Type", mw.FormDataContentType())
	req.Header.Set("Origin", c.srv.URL)
	resp, err := c.http.Do(req)
	if err != nil {
		c.t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	data, err := io.ReadAll(resp.Body)
	if err != nil {
		c.t.Fatal(err)
	}
	return resp.StatusCode, data
}

func TestMarketBatchUploadAndDownloads(t *testing.T) {
	c, _ := newTestClient(t)

	// Batch upload: two good skill packages and one bad archive.
	status, body := c.uploadMany("/api/market/upload-batch?kind=skills", map[string][]byte{
		"a.zip":   testSkillZip(t, "skill-a"),
		"b.zip":   testSkillZip(t, "skill-b"),
		"bad.zip": []byte("not a zip"),
	})
	if status != http.StatusCreated {
		t.Fatalf("batch upload = %d %s", status, body)
	}
	var batch struct {
		Items []struct {
			ID      string `json:"id"`
			Version string `json:"version"`
		} `json:"items"`
		Errors []struct {
			Filename string `json:"filename"`
			Error    string `json:"error"`
		} `json:"errors"`
	}
	if err := json.Unmarshal(body, &batch); err != nil {
		t.Fatal(err)
	}
	if len(batch.Items) != 2 || len(batch.Errors) != 1 || batch.Errors[0].Filename != "bad.zip" {
		t.Fatalf("batch result = %+v", batch)
	}

	// A batch with no files, and a body that is not multipart at all.
	if status, body := c.uploadMany("/api/market/upload-batch?kind=skills", nil); status != http.StatusBadRequest {
		t.Fatalf("empty batch = %d %s", status, body)
	}
	if status, body := c.request(http.MethodPost, "/api/market/upload-batch?kind=skills", map[string]any{"x": 1}); status != http.StatusBadRequest {
		t.Fatalf("non-multipart batch = %d %s", status, body)
	}

	// Single upload still works and shows up in the skills index.
	if status, body := c.upload("/api/market/upload?kind=skills", "file", "c.zip", testSkillZip(t, "skill-c")); status != http.StatusCreated {
		t.Fatalf("single upload = %d %s", status, body)
	}
	var skillsIndex map[string]any
	if status := c.json(http.MethodGet, "/market/skills/index.json", nil, &skillsIndex); status != http.StatusOK {
		t.Fatalf("skills index = %d %+v", status, skillsIndex)
	}
	var wfIndex map[string]any
	if status := c.json(http.MethodGet, "/market/workflows/index.json", nil, &wfIndex); status != http.StatusOK {
		t.Fatalf("workflows index = %d %+v", status, wfIndex)
	}

	// Admin download bumps the counter; the public package URL serves the zip.
	if status, body := c.request(http.MethodGet, "/api/market/item/download?kind=skills&id=skill-a&version=1.0.0", nil); status != http.StatusOK {
		t.Fatalf("download = %d %s", status, body)
	}
	if status, body := c.request(http.MethodGet, "/market/skills/packages/skill-a/1.0.0", nil); status != http.StatusOK {
		t.Fatalf("public package = %d %s", status, body)
	}
	if status, body := c.request(http.MethodGet, "/market/skills/packages/skill-a/9.9.9", nil); status != http.StatusNotFound {
		t.Fatalf("missing public package = %d %s", status, body)
	}

	if status, body := c.request(http.MethodDelete, "/api/market/item?kind=skills&id=skill-a", nil); status != http.StatusNoContent {
		t.Fatalf("delete skill = %d %s", status, body)
	}
}
