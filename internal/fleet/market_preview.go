package fleet

import (
	"encoding/json"
	"fmt"
	"sort"
	"strings"
	"unicode/utf8"

	"clawbench-fleet/internal/domain"
)

// market_preview.go builds the per-kind preview stored with every uploaded
// version (market_versions.preview_json). The preview is parsed once at upload
// time so the admin page can show what a package contains without unpacking it
// again: the app's contents, the SKILL.md body, the workflow's nodes and
// prompts, the MCP definition.

const maxPreviewTextRunes = 20000

// AppPreview summarizes an uploaded app package.
type AppPreview struct {
	Kind         string           `json:"kind"`
	AppKind      string           `json:"app_kind"`
	Entry        string           `json:"entry,omitempty"`
	Capabilities []string         `json:"capabilities"`
	Agents       []PreviewAgent   `json:"agents"`
	MCP          []PreviewMCP     `json:"mcp"`
	Skills       []string         `json:"skills"`
	Workflows    []PreviewFlowRef `json:"workflows"`
	Cards        []string         `json:"cards"`
	Files        int              `json:"files"`
}

type PreviewAgent struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	Description string `json:"description,omitempty"`
	Prompt      string `json:"prompt,omitempty"`
}

type PreviewMCP struct {
	Name      string `json:"name"`
	Transport string `json:"transport"`
}

type PreviewFlowRef struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

// SkillPreview summarizes an uploaded skill package.
type SkillPreview struct {
	Kind  string `json:"kind"`
	Files int    `json:"files"`
	Body  string `json:"body"`
}

// WorkflowPreview summarizes an uploaded workflow package.
type WorkflowPreview struct {
	Kind        string                `json:"kind"`
	Description string                `json:"description,omitempty"`
	Nodes       []WorkflowPreviewNode `json:"nodes"`
	Edges       []WorkflowPreviewEdge `json:"edges"`
}

type WorkflowPreviewNode struct {
	ID     string `json:"id"`
	Name   string `json:"name"`
	Agent  string `json:"agent,omitempty"`
	Model  string `json:"model,omitempty"`
	Prompt string `json:"prompt,omitempty"`
}

type WorkflowPreviewEdge struct {
	From  string `json:"from"`
	To    string `json:"to"`
	Label string `json:"label,omitempty"`
	When  string `json:"when,omitempty"`
}

// MCPPreview is the stored server.json definition (already parsed).
type MCPPreview struct {
	Kind   string          `json:"kind"`
	Server json.RawMessage `json:"server"`
}

// appManifestPreview is the subset of the app manifest the preview reads.
type appManifestPreview struct {
	ID           string   `json:"id"`
	Name         string   `json:"name"`
	Kind         string   `json:"kind"`
	Description  string   `json:"description"`
	Version      string   `json:"version"`
	Author       string   `json:"author"`
	Capabilities []string `json:"capabilities"`
	Entry        string   `json:"entry"`
	MCP          []struct {
		Name      string `json:"name"`
		Transport string `json:"transport"`
	} `json:"mcp"`
	Agents []struct {
		ID          string `json:"id"`
		Name        string `json:"name"`
		Description string `json:"description"`
		Prompt      string `json:"prompt"`
		PromptFile  string `json:"promptFile"`
	} `json:"agents"`
	Workflows []struct {
		ID          string `json:"id"`
		Name        string `json:"name"`
		Description string `json:"description"`
	} `json:"workflows"`
	Cards []struct {
		Tag   string `json:"tag"`
		Title string `json:"title"`
	} `json:"cards"`
}

// workflowPackage is the workflow.json inside a workflow zip package.
type workflowPackage struct {
	ID          string          `json:"id"`
	Name        string          `json:"name"`
	Description string          `json:"description"`
	Version     string          `json:"version"`
	Graph       json.RawMessage `json:"graph"`
}

type workflowGraphPreview struct {
	Version int            `json:"version"`
	Nodes   []workflowNode `json:"nodes"`
	Edges   []workflowEdge `json:"edges"`
}

type workflowNode struct {
	ID      string `json:"id"`
	Type    string `json:"type"`
	Name    string `json:"name"`
	AgentID string `json:"agentId"`
	Model   string `json:"model"`
	Prompt  string `json:"prompt"`
}

type workflowEdge struct {
	ID        string `json:"id"`
	From      string `json:"from"`
	To        string `json:"to"`
	When      string `json:"when"`
	Label     string `json:"label"`
	Condition struct {
		Type   string `json:"type"`
		Prompt string `json:"prompt"`
	} `json:"condition"`
}

// buildAppPreview parses manifest.json (and the skills/ directory) into the
// stored preview.
func buildAppPreview(layout *archiveLayout, m appManifestPreview) (json.RawMessage, error) {
	p := AppPreview{
		Kind:         domain.MarketKindApps,
		AppKind:      m.Kind,
		Entry:        m.Entry,
		Capabilities: nonNilStrings(m.Capabilities),
		Agents:       []PreviewAgent{},
		MCP:          []PreviewMCP{},
		Skills:       []string{},
		Workflows:    []PreviewFlowRef{},
		Cards:        []string{},
		Files:        len(layout.files),
	}
	for _, a := range m.Agents {
		agent := PreviewAgent{ID: a.ID, Name: a.Name, Description: a.Description, Prompt: truncateRunes(a.Prompt, 4000)}
		if agent.Prompt == "" && a.PromptFile != "" {
			if raw, err := layout.readFile(a.PromptFile); err == nil {
				agent.Prompt = truncateRunes(string(raw), 4000)
			}
		}
		p.Agents = append(p.Agents, agent)
	}
	for _, s := range m.MCP {
		p.MCP = append(p.MCP, PreviewMCP{Name: s.Name, Transport: s.Transport})
	}
	for _, w := range m.Workflows {
		p.Workflows = append(p.Workflows, PreviewFlowRef{ID: w.ID, Name: w.Name})
	}
	for _, c := range m.Cards {
		tag := c.Tag
		if tag == "" {
			tag = c.Title
		}
		p.Cards = append(p.Cards, tag)
	}
	// Skills are directories under skills/ (scanned, not declared).
	seen := map[string]bool{}
	for name := range layout.files {
		parts := strings.Split(name, "/")
		for i := 0; i+2 < len(parts); i++ {
			if parts[i] == "skills" && parts[i+2] == "SKILL.md" && !seen[parts[i+1]] {
				seen[parts[i+1]] = true
				p.Skills = append(p.Skills, parts[i+1])
			}
		}
	}
	sort.Strings(p.Skills)
	return json.Marshal(p)
}

// buildSkillPreview reads SKILL.md for the stored body preview.
func buildSkillPreview(layout *archiveLayout, body string) (json.RawMessage, error) {
	return json.Marshal(SkillPreview{
		Kind:  domain.MarketKindSkills,
		Files: len(layout.files),
		Body:  truncateRunes(body, maxPreviewTextRunes),
	})
}

// buildWorkflowPreview turns workflow.json into the stored preview.
func buildWorkflowPreview(pkg workflowPackage) (json.RawMessage, error) {
	var g workflowGraphPreview
	if len(pkg.Graph) > 0 {
		if err := json.Unmarshal(pkg.Graph, &g); err != nil {
			return nil, fmt.Errorf("graph 格式不正确：%w", err)
		}
	}
	out := WorkflowPreview{Kind: domain.MarketKindWorkflows, Description: pkg.Description, Nodes: []WorkflowPreviewNode{}, Edges: []WorkflowPreviewEdge{}}
	for _, n := range g.Nodes {
		out.Nodes = append(out.Nodes, WorkflowPreviewNode{
			ID: n.ID, Name: n.Name, Agent: n.AgentID, Model: n.Model,
			Prompt: truncateRunes(n.Prompt, 4000),
		})
	}
	for _, e := range g.Edges {
		out.Edges = append(out.Edges, WorkflowPreviewEdge{
			From: e.From, To: e.To, Label: e.Label, When: e.When,
		})
	}
	return json.Marshal(out)
}

// validateWorkflowPackage reads workflow.json from a workflow zip and checks
// the graph is structurally sound (nodes with ids, edges pointing at nodes).
func validateWorkflowPackage(path, filename, versionOverride string) (domain.MarketItem, json.RawMessage, error) {
	layout, zr, err := inspectArchive(path)
	if err != nil {
		return domain.MarketItem{}, nil, err
	}
	defer func() { _ = zr.Close() }()
	raw, err := layout.readFile("workflow.json")
	if err != nil {
		return domain.MarketItem{}, nil, fmt.Errorf("压缩包里没有 workflow.json，不是一个工作流包")
	}
	var pkg workflowPackage
	if uErr := json.Unmarshal(raw, &pkg); uErr != nil {
		return domain.MarketItem{}, nil, fmt.Errorf("workflow.json 格式不正确：%w", uErr)
	}
	name := strings.TrimSpace(pkg.Name)
	if name == "" {
		name = strings.TrimSuffix(filename, ".zip")
	}
	id := strings.TrimSpace(pkg.ID)
	if id == "" {
		id = slugifySkillName(name)
	}
	if !marketAppIDRe.MatchString(id) {
		return domain.MarketItem{}, nil, fmt.Errorf("工作流 id %q 不合法（只能用小写字母、数字和短横线）", id)
	}
	version := strings.TrimSpace(pkg.Version)
	if version == "" {
		version = strings.TrimSpace(versionOverride)
	}
	if version == "" {
		version = defaultMarketVersion
	}
	if gErr := validateWorkflowGraph(pkg.Graph); gErr != nil {
		return domain.MarketItem{}, nil, gErr
	}
	preview, pErr := buildWorkflowPreview(pkg)
	if pErr != nil {
		return domain.MarketItem{}, nil, pErr
	}
	item := domain.MarketItem{
		ID:          id,
		Name:        name,
		Description: strings.TrimSpace(pkg.Description),
		Version:     version,
		Categories:  []string{},
	}
	return item, preview, nil
}

// validateWorkflowGraph checks the graph is structurally sound: at least one
// node, every node has a unique id, every edge points at existing nodes.
func validateWorkflowGraph(raw json.RawMessage) error {
	var g workflowGraphPreview
	if len(raw) > 0 {
		if err := json.Unmarshal(raw, &g); err != nil {
			return fmt.Errorf("graph 格式不正确：%w", err)
		}
	}
	if len(g.Nodes) == 0 {
		return fmt.Errorf("工作流至少要有一个节点")
	}
	ids := map[string]bool{}
	for _, n := range g.Nodes {
		if strings.TrimSpace(n.ID) == "" {
			return fmt.Errorf("工作流里有节点缺少 id")
		}
		if ids[n.ID] {
			return fmt.Errorf("工作流里节点 id %q 重复了", n.ID)
		}
		ids[n.ID] = true
	}
	for _, e := range g.Edges {
		if !ids[e.From] || !ids[e.To] {
			return fmt.Errorf("连线 %s → %s 指向了不存在的节点", e.From, e.To)
		}
	}
	return nil
}

func truncateRunes(s string, limit int) string {
	if utf8.RuneCountInString(s) <= limit {
		return s
	}
	r := []rune(s)
	return string(r[:limit]) + "…"
}

func nonNilStrings(in []string) []string {
	if in == nil {
		return []string{}
	}
	return in
}
