package explore_test

import (
	"encoding/base64"
	"fmt"
	"math"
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
	if id1 != id3 {
		t.Fatalf("expected KindID to be invariant to array index, got %q != %q", id1, id3)
	}
	if id1 != explore.StableKindID("src_a", "玄幻", "/xuanhuan") {
		t.Fatalf("KindID and StableKindID mismatch")
	}
	// NUL bytes cannot cause collisions under length-prefixed hashing.
	if explore.StableKindID("s\x001", "a", "b") == explore.StableKindID("s", "1\x00a", "b") {
		t.Fatal("length-prefixed KindID must prevent NUL-delimited collisions")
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

	// Tail-row single default chip does not stretch 3x to fill 6 columns; maxSpan < 6 preserves valid spans.
	seven := make([]protocol.ExploreKind, 7)
	for i := range seven {
		seven[i] = protocol.ExploreKind{ID: fmt.Sprintf("%d", i)}
	}
	sevenRows := explore.CalculateFlexRows(seven, 6)
	if len(sevenRows) != 3 || len(sevenRows[2]) != 1 || sevenRows[2][0].Span != 2 {
		t.Fatalf("expected tail single chip to remain span 2 (no 3x stretch), got %+v", sevenRows)
	}
	for maxSpan := 1; maxSpan <= 6; maxSpan++ {
		rowsForMax := explore.CalculateFlexRows(seven, maxSpan)
		for ri, row := range rowsForMax {
			if len(row) == 0 {
				t.Fatalf("maxSpan=%d row %d is empty", maxSpan, ri)
			}
			sum := 0
			for _, item := range row {
				if item.Span < 1 || item.Span > maxSpan {
					t.Fatalf("maxSpan=%d row %d invalid item span %d", maxSpan, ri, item.Span)
				}
				sum += item.Span
			}
			if sum > maxSpan || (ri < len(rowsForMax)-1 && sum != maxSpan) {
				t.Fatalf("maxSpan=%d row %d unexpected sum=%d", maxSpan, ri, sum)
			}
		}
	}

	// Explicit Style.Span in [1, maxSpan] is honored.
	explicitRows := explore.CalculateFlexRows([]protocol.ExploreKind{
		{ID: "x1", Style: &protocol.FlexChildStyle{Span: 4}},
		{ID: "x2", Style: &protocol.FlexChildStyle{Span: 2}},
	}, 6)
	if len(explicitRows) != 1 || explicitRows[0][0].Span != 4 || explicitRows[0][1].Span != 2 {
		t.Fatalf("expected explicit Span [4, 2] to be honored, got %+v", explicitRows)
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

func TestParseKindsLenientCommentsQuotesUnquotedKeysAndCoercion(t *testing.T) {
	raw := `
	// leading line comment
	/* leading
	   block comment */
	[
	  {
	    title: '榜单\'一\'', // inline comment with "quotes"
	    url: "https://example.com/a//b/*not-comment*/?p={{page}}",
	    action: 'var x = {a: 1, b: "keep"};',
	    default: 1,
	    chars: [1, null, 2, true],
	    style: {
	      layout_flexGrow: "0.5",
	      layout_flexShrink: "",
	      layout_flexBasisPercent: "0.25",
	      layout_wrapBefore: "true",
	      span: "3",
	    },
	  },
	  {
	    'title': "bool\"num\"",
	    type: "toggle",
	    default: false,
	    style: {
	      layout_wrapBefore: 1,
	      layout_flexShrink: 0,
	    },
	  },
	]`
	kinds, err := explore.ParseKinds(raw)
	if err != nil {
		t.Fatalf("ParseKinds lenient JSON failed: %v", err)
	}
	if len(kinds) != 2 {
		t.Fatalf("len(kinds) = %d, want 2", len(kinds))
	}
	if kinds[0].Title != "榜单'一'" {
		t.Fatalf("kinds[0].Title = %q", kinds[0].Title)
	}
	if kinds[0].URL != "https://example.com/a//b/*not-comment*/?p={{page}}" {
		t.Fatalf("URL corrupted: %q", kinds[0].URL)
	}
	if kinds[0].Action != `var x = {a: 1, b: "keep"};` {
		t.Fatalf("Action corrupted: %q", kinds[0].Action)
	}
	if kinds[0].Default != "1" {
		t.Fatalf("kinds[0].Default = %q, want \"1\"", kinds[0].Default)
	}
	if len(kinds[0].Chars) != 3 || kinds[0].Chars[0] != "1" || kinds[0].Chars[1] != "2" || kinds[0].Chars[2] != "true" {
		t.Fatalf("kinds[0].Chars = %#v", kinds[0].Chars)
	}
	if kinds[0].Style == nil ||
		kinds[0].Style.LayoutFlexGrow != 0.5 ||
		kinds[0].Style.LayoutFlexShrink != 1 ||
		kinds[0].Style.LayoutFlexBasisPercent != 0.25 ||
		!kinds[0].Style.LayoutWrapBefore ||
		kinds[0].Style.Span != 3 {
		t.Fatalf("unexpected coerced style: %+v", kinds[0].Style)
	}
	if kinds[1].Title != `bool"num"` || kinds[1].Default != "false" || kinds[1].Style == nil || !kinds[1].Style.LayoutWrapBefore || kinds[1].Style.LayoutFlexShrink != 0 {
		t.Fatalf("unexpected kinds[1]: %+v", kinds[1])
	}

	// Legacy title::url containing "//" inside URL must not be mangled by comment stripping.
	legacy, err := explore.ParseKinds("玄幻::https://example.com/list/{{page}}&&奇幻::https://example.com/q")
	if err != nil || len(legacy) != 2 || legacy[0].URL != "https://example.com/list/{{page}}" {
		t.Fatalf("legacy ParseKinds with URL // failed: %+v err=%v", legacy, err)
	}
}

func TestApplyPageTemplateClampingXMLAndCursorBounds(t *testing.T) {
	// <,_{{page}}.html> clamps to last option when page > len(opts) because last option has {{page}}.
	for _, tc := range []struct {
		page int
		want string
	}{
		{1, "https://ex.com/rank"},
		{2, "https://ex.com/rank_2.html"},
		{3, "https://ex.com/rank_3.html"},
		{4, "https://ex.com/rank_4.html"},
	} {
		u, paged, exhausted := explore.ApplyPageTemplate("https://ex.com/rank<,_{{page}}.html>", tc.page, "")
		if !paged || exhausted || u != tc.want {
			t.Fatalf("<,_{{page}}.html> page %d = (%q, %v, %v), want (%q, true, false)", tc.page, u, paged, exhausted, tc.want)
		}
	}
	for _, tc := range []struct {
		page int
		want string
	}{
		{1, "https://ex.com/index.html"},
		{2, "https://ex.com/index_2.html"},
		{3, "https://ex.com/index_3.html"},
		{4, "https://ex.com/index_4.html"},
	} {
		u, paged, exhausted := explore.ApplyPageTemplate("https://ex.com/index<,_{{page}}>.html", tc.page, "")
		if !paged || exhausted || u != tc.want {
			t.Fatalf("index<,_{{page}}>.html page %d = (%q, %v, %v), want (%q, true, false)", tc.page, u, paged, exhausted, tc.want)
		}
	}

	// <index.html,list_{{page}}.html> also continues past page 2.
	for _, tc := range []struct {
		page int
		want string
	}{
		{1, "https://ex.com/index.html"},
		{2, "https://ex.com/list_2.html"},
		{3, "https://ex.com/list_3.html"},
	} {
		u, paged, exhausted := explore.ApplyPageTemplate("https://ex.com/<index.html,list_{{page}}.html>", tc.page, "")
		if !paged || exhausted || u != tc.want {
			t.Fatalf("<index,list_{{page}}> page %d = (%q, %v, %v), want (%q, true, false)", tc.page, u, paged, exhausted, tc.want)
		}
	}

	// <a,b>?p={{page}} clamps <a,b> when URL has {{page}} outside tag.
	u, paged, exhausted := explore.ApplyPageTemplate("https://ex.com/<a,b>?p={{page}}", 3, "")
	if !paged || exhausted || u != "https://ex.com/b?p=3" {
		t.Fatalf("<a,b>?p={{page}} page 3 = (%q, %v, %v)", u, paged, exhausted)
	}

	// XML/HTML tags in POST bodies must not be treated as page-list tokens.
	xmlPOST := `https://ex.com/api,{"method":"POST","body":"<req><p>{{page}}</p><br/></req>"}`
	for p := 1; p <= 3; p++ {
		got, paged, exhausted := explore.ApplyPageTemplate(xmlPOST, p, "")
		want := fmt.Sprintf(`https://ex.com/api,{"method":"POST","body":"<req><p>%d</p><br/></req>"}`, p)
		if !paged || exhausted || got != want {
			t.Fatalf("xmlPOST page %d = (%q, %v, %v), want (%q, true, false)", p, got, paged, exhausted, want)
		}
	}

	// HTML tag with comma inside attribute + comment must also remain untouched.
	attrHTML := `<div class="a,b"><!-- x,y -->{{page}}</div>`
	gotAttr, paged, exhausted := explore.ApplyPageTemplate(attrHTML, 2, "")
	if !paged || exhausted || gotAttr != `<div class="a,b"><!-- x,y -->2</div>` {
		t.Fatalf("attrHTML page 2 = (%q, %v, %v)", gotAttr, paged, exhausted)
	}

	// Static XML without {{page}} still exhausts on page 2 when pageParam == "".
	_, paged, exhausted = explore.ApplyPageTemplate(`<req><p>1</p></req>`, 2, "")
	if paged || !exhausted {
		t.Fatalf("expected static XML page 2 without pageParam to exhaust, got (%v, %v)", paged, exhausted)
	}

	// DecodePageCursor rejects negative, zero, > 100000, and math.MaxInt payloads.
	for _, badPayload := range []string{
		`{"p":0}`,
		`{"p":-5}`,
		`{"p":100001}`,
		fmt.Sprintf(`{"p":%d}`, math.MaxInt),
	} {
		tok := base64.RawURLEncoding.EncodeToString([]byte(badPayload))
		if p, _, ok := explore.DecodePageCursor(tok); ok {
			t.Fatalf("expected DecodePageCursor(%s) to fail, got page=%d", badPayload, p)
		}
	}
	maxValid := explore.EncodePageCursor(100000, "ok")
	if p, fp, ok := explore.DecodePageCursor(maxValid); !ok || p != 100000 || fp != "ok" {
		t.Fatalf("expected page 100000 cursor to succeed, got (%d, %q, %v)", p, fp, ok)
	}
}
