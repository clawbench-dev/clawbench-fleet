package fleet

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"

	"clawbench-fleet/internal/domain"
)

func workflowZip(t *testing.T, pkg map[string]any) []byte {
	t.Helper()
	raw, err := json.Marshal(pkg)
	if err != nil {
		t.Fatal(err)
	}
	return testZip(t, map[string]string{"workflow.json": string(raw)})
}

func workflowPkg(name string) map[string]any {
	return map[string]any{
		"id":          "weekly",
		"name":        name,
		"description": "每周汇总",
		"version":     "1.0.0",
		"graph": map[string]any{
			"version": 1,
			"nodes": []any{
				map[string]any{"id": "n1", "type": "agent", "name": "汇总", "agentId": "a1", "prompt": "把材料汇总"},
				map[string]any{"id": "n2", "type": "agent", "name": "审阅", "agentId": "a2", "prompt": "检查错漏"},
			},
			"edges": []any{
				map[string]any{"id": "e1", "from": "n1", "to": "n2", "when": "success", "label": "下一步"},
			},
		},
	}
}

func TestMarketUploadWorkflowAndIndex(t *testing.T) {
	svc := newService(t)
	pkg := workflowZip(t, workflowPkg("周报整理"))
	item, err := svc.UploadMarketPackage(domain.MarketKindWorkflows, bytes.NewReader(pkg), "weekly.zip", "")
	if err != nil {
		t.Fatalf("upload workflow: %v", err)
	}
	if item.ID != "weekly" || item.Name != "周报整理" || item.Version != "1.0.0" || item.Description != "每周汇总" {
		t.Fatalf("item = %+v", item)
	}
	if len(item.Preview) == 0 {
		t.Fatal("workflow upload must store a preview")
	}
	var preview WorkflowPreview
	if err := json.Unmarshal(item.Preview, &preview); err != nil {
		t.Fatalf("preview json: %v", err)
	}
	if preview.Kind != domain.MarketKindWorkflows || len(preview.Nodes) != 2 || len(preview.Edges) != 1 {
		t.Fatalf("preview = %+v", preview)
	}
	if preview.Nodes[0].Agent != "a1" || preview.Nodes[0].Prompt != "把材料汇总" {
		t.Fatalf("node preview = %+v", preview.Nodes[0])
	}

	idx, err := svc.WorkflowsIndex("http://127.0.0.1:30000")
	if err != nil {
		t.Fatal(err)
	}
	if len(idx.Workflows) != 1 || idx.Workflows[0].ID != "weekly" {
		t.Fatalf("index = %+v", idx)
	}
	if idx.Workflows[0].ZipURL != "http://127.0.0.1:30000/market/workflows/packages/weekly/1.0.0" {
		t.Fatalf("zip url = %q", idx.Workflows[0].ZipURL)
	}

	// The zip is downloadable through the public package path.
	path, err := svc.GetMarketPackage(domain.MarketKindWorkflows, "weekly", "")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := svc.GetMarketDownload(domain.MarketKindWorkflows, "weekly", "1.0.0"); err != nil {
		t.Fatalf("admin download: %v", err)
	}
	if !strings.HasSuffix(path, ".zip") {
		t.Fatalf("package path = %q", path)
	}

	// Version override applies when workflow.json has no version.
	noVer := workflowPkg("无版本")
	delete(noVer, "version")
	noVer["id"] = "nover"
	item2, err := svc.UploadMarketPackage(domain.MarketKindWorkflows, bytes.NewReader(workflowZip(t, noVer)), "nover.zip", "2.1.0")
	if err != nil || item2.Version != "2.1.0" {
		t.Fatalf("item2 = %+v err=%v", item2, err)
	}

	// Same version twice is refused.
	if _, err := svc.UploadMarketPackage(domain.MarketKindWorkflows, bytes.NewReader(pkg), "weekly.zip", ""); err == nil {
		t.Fatal("duplicate workflow version should be refused")
	}
}

func TestMarketUploadWorkflowValidation(t *testing.T) {
	svc := newService(t)
	bad := []map[string]any{
		{}, // no graph
		{"id": "x", "name": "x", "graph": map[string]any{"version": 1, "nodes": []any{}}},
		{"id": "x", "name": "x", "graph": map[string]any{"version": 1, "nodes": []any{map[string]any{"id": ""}}}},
		{"id": "x", "name": "x", "graph": map[string]any{"version": 1, "nodes": []any{
			map[string]any{"id": "n1"}, map[string]any{"id": "n1"},
		}}},
		{"id": "x", "name": "x", "graph": map[string]any{
			"version": 1, "nodes": []any{map[string]any{"id": "n1"}},
			"edges": []any{map[string]any{"id": "e1", "from": "n1", "to": "ghost"}},
		}},
		{"id": "Bad_ID", "name": "x", "graph": map[string]any{"version": 1, "nodes": []any{map[string]any{"id": "n1"}}}},
	}
	for i, pkg := range bad {
		if _, err := svc.UploadMarketPackage(domain.MarketKindWorkflows, bytes.NewReader(workflowZip(t, pkg)), "x.zip", ""); err == nil {
			t.Fatalf("bad workflow %d should fail", i)
		}
	}
	if _, err := svc.UploadMarketPackage(domain.MarketKindWorkflows, bytes.NewReader(testZip(t, map[string]string{"a.txt": "x"})), "x.zip", ""); err == nil {
		t.Fatal("zip without workflow.json should fail")
	}
}

func TestMarketUploadAppSkillStorePreview(t *testing.T) {
	svc := newService(t)
	appPkg := testZip(t, map[string]string{
		"hello/manifest.json": `{"id":"hello","name":"Hello","kind":"frontend","version":"1.0.0","capabilities":["fs_read"],
			"agents":[{"id":"a1","name":"助手","description":"帮忙","prompt":"你是助手"}],
			"mcp":[{"name":"demo","transport":"stdio","command":"node"}],
			"workflows":[{"id":"w1","name":"流程一"}],
			"cards":[{"tag":"hello-card","title":"Hello"}],
			"entry":"index.html"}`,
		"hello/index.html":               "<h1>hi</h1>",
		"hello/skills/my-skill/SKILL.md": "---\nname: my-skill\ndescription: s\n---\n",
	})
	item, err := svc.UploadMarketPackage(domain.MarketKindApps, bytes.NewReader(appPkg), "hello.zip", "")
	if err != nil {
		t.Fatalf("upload app: %v", err)
	}
	var ap AppPreview
	if err := json.Unmarshal(item.Preview, &ap); err != nil {
		t.Fatalf("app preview: %v", err)
	}
	if ap.Kind != domain.MarketKindApps || len(ap.Agents) != 1 || ap.Agents[0].Name != "助手" || ap.Agents[0].Prompt != "你是助手" {
		t.Fatalf("app preview agents = %+v", ap.Agents)
	}
	if len(ap.MCP) != 1 || ap.MCP[0].Name != "demo" || len(ap.Workflows) != 1 || ap.Workflows[0].Name != "流程一" {
		t.Fatalf("app preview mcp/workflows = %+v %+v", ap.MCP, ap.Workflows)
	}
	if len(ap.Skills) != 1 || ap.Skills[0] != "my-skill" {
		t.Fatalf("app preview skills = %+v", ap.Skills)
	}
	if len(ap.Cards) != 1 || ap.Cards[0] != "hello-card" {
		t.Fatalf("app preview cards = %+v", ap.Cards)
	}

	skillPkg := testZip(t, map[string]string{"SKILL.md": "---\nname: find\ndescription: Find\n---\n# body\n"})
	skill, err := svc.UploadMarketPackage(domain.MarketKindSkills, bytes.NewReader(skillPkg), "find.zip", "")
	if err != nil {
		t.Fatalf("upload skill: %v", err)
	}
	var sp SkillPreview
	if err := json.Unmarshal(skill.Preview, &sp); err != nil {
		t.Fatalf("skill preview: %v", err)
	}
	if sp.Kind != domain.MarketKindSkills || !strings.Contains(sp.Body, "# body") || sp.Files != 1 {
		t.Fatalf("skill preview = %+v", sp)
	}

	// Detail carries the preview of the latest version.
	detail, err := svc.MarketItemDetail(domain.MarketKindApps, "hello")
	if err != nil || len(detail.Preview) == 0 {
		t.Fatalf("detail preview missing: %+v err=%v", detail, err)
	}
}

func TestMarketDownloadCounter(t *testing.T) {
	svc := newService(t)
	pkg := workflowZip(t, workflowPkg("周报整理"))
	if _, err := svc.UploadMarketPackage(domain.MarketKindWorkflows, bytes.NewReader(pkg), "weekly.zip", ""); err != nil {
		t.Fatal(err)
	}
	item, err := svc.MarketItemDetail(domain.MarketKindWorkflows, "weekly")
	if err != nil || item.Downloads != 0 {
		t.Fatalf("initial downloads = %+v err=%v", item, err)
	}
	svc.RecordMarketDownload(domain.MarketKindWorkflows, "weekly")
	svc.RecordMarketDownload(domain.MarketKindWorkflows, "weekly")
	item, err = svc.MarketItemDetail(domain.MarketKindWorkflows, "weekly")
	if err != nil || item.Downloads != 2 {
		t.Fatalf("downloads after two = %+v err=%v", item, err)
	}
	list, err := svc.MarketList(domain.MarketKindWorkflows)
	if err != nil || len(list) != 1 || list[0].Downloads != 2 {
		t.Fatalf("list downloads = %+v err=%v", list, err)
	}
	// Unknown item is harmless.
	svc.RecordMarketDownload(domain.MarketKindWorkflows, "missing")
}
