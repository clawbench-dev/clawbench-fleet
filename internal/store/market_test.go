package store

import (
	"errors"
	"testing"

	"clawbench-fleet/internal/domain"
)

func TestMarketItemVersionsRoundTrip(t *testing.T) {
	st := openTestStore(t)
	item := domain.MarketItem{
		Kind: domain.MarketKindApps, ID: "hello", Name: "Hello", Description: "desc",
		Publisher: "me", Icon: "H", Categories: []string{"tools"},
	}
	v1 := domain.MarketVersion{Version: "1.0.0", SHA256: "aaa", SizeBytes: 10, FilePath: "apps/hello/1.0.0.zip", Capabilities: []string{"fs_read"}}
	if err := st.SaveMarketVersion(item, v1); err != nil {
		t.Fatal(err)
	}
	if err := st.SaveMarketVersion(item, v1); !errors.Is(err, ErrMarketVersionExists) {
		t.Fatalf("duplicate version err = %v", err)
	}
	v2 := domain.MarketVersion{Version: "2.0.0", SHA256: "bbb", SizeBytes: 20, FilePath: "apps/hello/2.0.0.zip"}
	if err := st.SaveMarketVersion(item, v2); err != nil {
		t.Fatal(err)
	}

	list, err := st.ListMarketItems(domain.MarketKindApps)
	if err != nil || len(list) != 1 {
		t.Fatalf("list = %+v err=%v", list, err)
	}
	if list[0].Version != "2.0.0" || list[0].SHA256 != "bbb" || len(list[0].Capabilities) != 0 {
		t.Fatalf("list item = %+v", list[0])
	}
	if len(list[0].Categories) != 1 || list[0].Categories[0] != "tools" {
		t.Fatalf("categories = %+v", list[0].Categories)
	}

	detail, err := st.GetMarketItem(domain.MarketKindApps, "hello")
	if err != nil {
		t.Fatal(err)
	}
	if detail.Version != "2.0.0" || len(detail.Versions) != 2 || detail.Versions[0].Version != "2.0.0" {
		t.Fatalf("detail = %+v", detail)
	}
	if len(detail.Versions[1].Capabilities) != 1 || detail.Versions[1].Capabilities[0] != "fs_read" {
		t.Fatalf("v1 capabilities = %+v", detail.Versions[1].Capabilities)
	}

	latest, err := st.GetMarketVersion(domain.MarketKindApps, "hello", "")
	if err != nil || latest.Version != "2.0.0" {
		t.Fatalf("latest = %+v err=%v", latest, err)
	}
	first, err := st.GetMarketVersion(domain.MarketKindApps, "hello", "1.0.0")
	if err != nil || first.FilePath != "apps/hello/1.0.0.zip" || first.SHA256 != "aaa" {
		t.Fatalf("first = %+v err=%v", first, err)
	}
	if _, err := st.GetMarketVersion(domain.MarketKindApps, "hello", "9.9.9"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("missing version err = %v", err)
	}
	if _, err := st.GetMarketItem(domain.MarketKindApps, "missing"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("missing item err = %v", err)
	}

	// MCP keeps its server.json payload.
	mcpItem := domain.MarketItem{Kind: domain.MarketKindMCP, ID: "io.github.a/b", Name: "B", Publisher: "a"}
	mcpVer := domain.MarketVersion{Version: "1.0.0", Server: `{"name":"io.github.a/b"}`}
	if err := st.SaveMarketVersion(mcpItem, mcpVer); err != nil {
		t.Fatal(err)
	}
	gotMCP, err := st.GetMarketItem(domain.MarketKindMCP, "io.github.a/b")
	if err != nil || string(gotMCP.Server) != `{"name":"io.github.a/b"}` {
		t.Fatalf("mcp item = %+v err=%v", gotMCP, err)
	}
	mcpVerRow, err := st.GetMarketVersion(domain.MarketKindMCP, "io.github.a/b", "")
	if err != nil || mcpVerRow.Server != `{"name":"io.github.a/b"}` {
		t.Fatalf("mcp version = %+v err=%v", mcpVerRow, err)
	}

	versions, err := st.DeleteMarketItem(domain.MarketKindApps, "hello")
	if err != nil || len(versions) != 2 {
		t.Fatalf("delete = %+v err=%v", versions, err)
	}
	if _, err := st.DeleteMarketItem(domain.MarketKindApps, "hello"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("second delete err = %v", err)
	}
	if _, err := st.GetMarketVersion(domain.MarketKindApps, "hello", ""); !errors.Is(err, ErrNotFound) {
		t.Fatalf("version after delete err = %v", err)
	}
	if got, err := st.ListMarketItems(domain.MarketKindApps); err != nil || len(got) != 0 {
		t.Fatalf("apps after delete = %+v err=%v", got, err)
	}
}

func TestMarketStoreErrorsAndHelpers(t *testing.T) {
	st := openTestStore(t)
	if err := st.Close(); err != nil {
		t.Fatal(err)
	}
	item := domain.MarketItem{Kind: domain.MarketKindApps, ID: "x", Name: "X"}
	ver := domain.MarketVersion{Version: "1.0.0"}
	if err := st.SaveMarketVersion(item, ver); err == nil {
		t.Fatal("save on a closed store should fail")
	}
	if _, err := st.ListMarketItems(domain.MarketKindApps); err == nil {
		t.Fatal("list on a closed store should fail")
	}
	if _, err := st.GetMarketItem(domain.MarketKindApps, "x"); err == nil {
		t.Fatal("get item on a closed store should fail")
	}
	if _, err := st.GetMarketVersion(domain.MarketKindApps, "x", ""); err == nil {
		t.Fatal("get version on a closed store should fail")
	}
	if _, err := st.DeleteMarketItem(domain.MarketKindApps, "x"); err == nil {
		t.Fatal("delete on a closed store should fail")
	}
	if got := decodeMarketStrings(""); len(got) != 0 {
		t.Fatalf("empty decode = %+v", got)
	}
	if got := decodeMarketStrings("not json"); len(got) != 0 {
		t.Fatalf("bad decode = %+v", got)
	}
	if got := decodeMarketStrings(`["a","b"]`); len(got) != 2 || got[1] != "b" {
		t.Fatalf("decode = %+v", got)
	}
	if got := nonNilMarketStrings(nil); got == nil || len(got) != 0 {
		t.Fatalf("nonNilMarketStrings(nil) = %+v", got)
	}
	if got := nonNilMarketStrings([]string{"a"}); len(got) != 1 {
		t.Fatalf("nonNilMarketStrings = %+v", got)
	}
}
