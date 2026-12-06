package explore_test

import (
	"regexp"
	"testing"

	"github.com/fengyuanluo/bookroom-sdk/explore"
	"github.com/fengyuanluo/bookroom-sdk/protocol"
)

func TestParseKindsJSONLenientAndLegacy(t *testing.T) {
	rawJSON := `[
		{
			"title": "榜单一",
			"url": "https://example.com/rank/{{page}}",
			"style": {
				"layout_flexGrow": 1
			},
		},
		{
			"title": "筛选",
			"type": "toggle",
			"chars": [null, "升序", null, "降序",],
			"default": "降序",
			"viewName": "'排序方式'",
			"style": {
				"layout_flexBasisPercent": 0.5,
				"layout_justifySelf": "right"
			}
		},
		{
			"title": "分组标题",
			"url": ""
		},
	]`

	kinds, err := explore.ParseKinds(rawJSON)
	if err != nil {
		t.Fatalf("ParseKinds JSON failed: %v", err)
	}
	if len(kinds) != 3 {
		t.Fatalf("len(kinds) = %d, want 3", len(kinds))
	}

	if kinds[0].Type != "url" {
		t.Fatalf("kinds[0].Type = %q, want url", kinds[0].Type)
	}
	if kinds[0].Style == nil {
		t.Fatal("expected kinds[0].Style non-nil")
	}
	if kinds[0].Style.LayoutFlexShrink != 1 || kinds[0].Style.LayoutFlexBasisPercent != -1 || kinds[0].Style.LayoutAlignSelf != "auto" {
		t.Fatalf("unexpected Style defaults: %+v", *kinds[0].Style)
	}

	if len(kinds[1].Chars) != 2 || kinds[1].Chars[0] != "升序" || kinds[1].Chars[1] != "降序" {
		t.Fatalf("expected null entries filtered from Chars, got %#v", kinds[1].Chars)
	}

	legacy := "热门推荐\n玄幻::/xuanhuan/{{page}}&&奇幻::/qihuan?k=a::b\r\n完本::"
	legacyKinds, err := explore.ParseKinds(legacy)
	if err != nil {
		t.Fatalf("ParseKinds legacy failed: %v", err)
	}
	if len(legacyKinds) != 4 {
		t.Fatalf("len(legacyKinds) = %d, want 4", len(legacyKinds))
	}
	if legacyKinds[0].Title != "热门推荐" || legacyKinds[0].URL != "" {
		t.Fatalf("legacyKinds[0] = %+v", legacyKinds[0])
	}
	if legacyKinds[2].URL != "/qihuan?k=a::b" {
		t.Fatalf("expected split on first ::, got URL %q", legacyKinds[2].URL)
	}
	if legacyKinds[3].Title != "完本" || legacyKinds[3].URL != "" {
		t.Fatalf("legacyKinds[3] = %+v", legacyKinds[3])
	}
}

func TestKindIDAndResolveLiteralViewName(t *testing.T) {
	id1 := explore.KindID("src_a", 0, "玄幻", "/xuanhuan")
	id2 := explore.KindID("src_a", 0, "玄幻", "/xuanhuan")
	id3 := explore.KindID("src_a", 1, "玄幻", "/xuanhuan")

	if id1 != id2 {
		t.Fatalf("expected deterministic KindID, got %q != %q", id1, id2)
	}
	if id1 == id3 {
		t.Fatalf("expected different index to yield different KindID")
	}
	if !regexp.MustCompile(`^ek_[0-9a-f]{16}$`).MatchString(id1) {
		t.Fatalf("KindID %q does not match ek_<16-hex>", id1)
	}

	if got, ok := explore.ResolveLiteralViewName("'全部分类筛选'"); !ok || got != "全部分类筛选" {
		t.Fatalf("ResolveLiteralViewName CJK = (%q, %v)", got, ok)
	}
	if got, ok := explore.ResolveLiteralViewName("'a'"); !ok || got != "a" {
		t.Fatalf("ResolveLiteralViewName 3-rune = (%q, %v)", got, ok)
	}
	for _, bad := range []string{"", "''", "plain", "'123456789012345678'", "infoMap.get('k')"} {
		if got, ok := explore.ResolveLiteralViewName(bad); ok {
			t.Fatalf("expected ResolveLiteralViewName(%q) to be false, got %q", bad, got)
		}
	}
}

func TestCalculateFlexRowsAndToProtocolKinds(t *testing.T) {
	// Test exact MD3 row packing:
	// [2, 2] -> equal spans fill remaining 2 evenly => [3, 3]
	// [3, 2] -> unequal spans expand last item => [3, 3], forcing next [2] onto new row => [6]
	kinds := []protocol.ExploreKind{
		{ID: "1", Title: "A"},
		{ID: "2", Title: "B"},
		{ID: "3", Title: "C", Style: &protocol.FlexChildStyle{LayoutFlexBasisPercent: 0.5}},
		{ID: "4", Title: "D"},
		{ID: "5", Title: "E"},
		{ID: "6", Title: "F", Style: &protocol.FlexChildStyle{LayoutWrapBefore: true}},
	}
	rows := explore.CalculateFlexRows(kinds, 6)
	if len(rows) != 4 {
		t.Fatalf("expected 4 rows, got %d: %+v", len(rows), rows)
	}
	if rows[0][0].Span != 3 || rows[0][1].Span != 3 {
		t.Fatalf("row 0 equal-span fill = %+v, want [3,3]", rows[0])
	}
	if rows[1][0].Span != 3 || rows[1][1].Span != 3 {
		t.Fatalf("row 1 unequal fill = %+v, want [3,3]", rows[1])
	}
	if rows[2][0].Span != 6 {
		t.Fatalf("row 2 single item before wrapBefore = %+v, want [6]", rows[2])
	}
	if rows[3][0].Span != 6 {
		t.Fatalf("row 3 wrapBefore item = %+v, want [6]", rows[3])
	}

	// Unequal non-equal row: [0.33->2, 0.5->3] -> remain 1 goes to last => [2, 4]
	unequal := explore.CalculateFlexRows([]protocol.ExploreKind{
		{ID: "u1", Style: &protocol.FlexChildStyle{LayoutFlexBasisPercent: 0.33}},
		{ID: "u2", Style: &protocol.FlexChildStyle{LayoutFlexGrow: 1}},
	}, 6)
	if unequal[0][0].Span != 2 || unequal[0][1].Span != 4 {
		t.Fatalf("expected [2, 4], got %+v", unequal[0])
	}

	raw := []explore.RawKind{
		{Title: "分类标题", Type: "url", URL: ""},
		{Title: "ERROR: script failed", Type: "url", URL: "stacktrace here"},
		{Title: "排序", Type: "select", Chars: []string{"最新", "最热"}, ViewName: "'榜单排序'", Action: "onSort()"},
		{Title: "关键词", Type: "text", Default: "科幻", Style: &protocol.FlexChildStyle{LayoutFlexGrow: 1}},
	}
	sectionID := explore.KindID("src_1", 0, raw[0].Title, raw[0].URL)
	proto := explore.ToProtocolKinds("src_1", raw, map[string]string{
		"关键词": "修真",
	}, map[string]string{
		sectionID: "自定义分类标题",
	})
	if len(proto) != 4 {
		t.Fatalf("len(proto) = %d, want 4", len(proto))
	}
	if proto[0].Type != protocol.ExploreKindSection || proto[0].DisplayName != "自定义分类标题" {
		t.Fatalf("proto[0] = %+v", proto[0])
	}
	if proto[1].Type != protocol.ExploreKindURL || proto[1].Error != "stacktrace here" {
		t.Fatalf("proto[1] = %+v", proto[1])
	}
	if proto[2].Value != "最新" || proto[2].DisplayName != "榜单排序" || !proto[2].Interactive || !proto[2].HasAction {
		t.Fatalf("proto[2] = %+v", proto[2])
	}
	if proto[3].Value != "修真" || proto[3].Style == nil || proto[3].Style.Span == 0 {
		t.Fatalf("proto[3] = %+v", proto[3])
	}
}

func TestApplyPageTemplateAndCursor(t *testing.T) {
	// <opt1,opt2,opt3>
	u, paged, exhausted := explore.ApplyPageTemplate("https://ex.com/<hot,new,top>.html", 2, "")
	if !paged || exhausted || u != "https://ex.com/new.html" {
		t.Fatalf("got (%q, %v, %v)", u, paged, exhausted)
	}
	_, paged, exhausted = explore.ApplyPageTemplate("https://ex.com/<hot,new,top>.html", 4, "page")
	if !paged || !exhausted {
		t.Fatalf("expected exhausted=true when page > len(opts), got (%v, %v)", paged, exhausted)
	}

	// Nested <index.html,page_{{page}}.html>
	u, paged, exhausted = explore.ApplyPageTemplate("https://ex.com/<index.html,page_{{page}}.html>", 1, "")
	if !paged || exhausted || u != "https://ex.com/index.html" {
		t.Fatalf("nested p1 got (%q, %v, %v)", u, paged, exhausted)
	}
	u, paged, exhausted = explore.ApplyPageTemplate("https://ex.com/<index.html,page_{{page}}.html>", 2, "")
	if !paged || exhausted || u != "https://ex.com/page_2.html" {
		t.Fatalf("nested p2 got (%q, %v, %v)", u, paged, exhausted)
	}

	// {{page}}
	u, paged, exhausted = explore.ApplyPageTemplate("https://ex.com/list?p={{page}}", 3, "")
	if !paged || exhausted || u != "https://ex.com/list?p=3" {
		t.Fatalf("{{page}} got (%q, %v, %v)", u, paged, exhausted)
	}

	// Static URL with pageParam
	u, paged, exhausted = explore.ApplyPageTemplate("https://ex.com/cat?id=1#sec", 1, "page")
	if paged || exhausted || u != "https://ex.com/cat?id=1#sec" {
		t.Fatalf("static p1 got (%q, %v, %v)", u, paged, exhausted)
	}
	u, paged, exhausted = explore.ApplyPageTemplate("https://ex.com/cat?id=1#sec", 2, "page")
	if !paged || exhausted || u != "https://ex.com/cat?id=1&page=2#sec" {
		t.Fatalf("static p2 append got (%q, %v, %v)", u, paged, exhausted)
	}
	u, paged, exhausted = explore.ApplyPageTemplate("https://ex.com/cat?id=1&page=1#sec", 3, "page")
	if !paged || exhausted || u != "https://ex.com/cat?id=1&page=3#sec" {
		t.Fatalf("static p3 replace got (%q, %v, %v)", u, paged, exhausted)
	}

	// Static URL without pageParam must stop after page 1
	_, paged, exhausted = explore.ApplyPageTemplate("https://ex.com/static", 2, "")
	if paged || !exhausted {
		t.Fatalf("static p2 without pageParam got (%v, %v)", paged, exhausted)
	}

	// Cursor round-trip
	cur := explore.EncodePageCursor(4, "fp_abc")
	p, fp, ok := explore.DecodePageCursor(cur)
	if !ok || p != 4 || fp != "fp_abc" {
		t.Fatalf("DecodePageCursor = (%d, %q, %v)", p, fp, ok)
	}
	if _, _, ok := explore.DecodePageCursor("not-valid-base64!"); ok {
		t.Fatal("expected invalid cursor to return ok=false")
	}
}
