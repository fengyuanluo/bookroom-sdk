package relevance_test

import (
	"strings"
	"testing"

	"github.com/fengyuanluo/bookroom-sdk/relevance"
)

func TestHygieneAndNormalization(t *testing.T) {
	if got := relevance.NormalizeTitleForMatch("《三体》【精校版】(全本)"); got != relevance.NormalizeTitleForMatch("三体") {
		t.Fatalf("NormalizeTitleForMatch = %q, want %q", got, relevance.NormalizeTitleForMatch("三体"))
	}
	if got := relevance.NormalizeTitleForMatch("Ｈａｒｒｙ　Ｐｏｔｔｅｒ [EPUB]"); got != relevance.NormalizeTitleForMatch("Harry Potter") {
		t.Fatalf("fullwidth Latin NormalizeTitleForMatch = %q", got)
	}
	if relevance.NormalizeTitleForMatch("三体 第1部") == relevance.NormalizeTitleForMatch("三体 第2部") {
		t.Fatal("distinct CJK volume markers must not normalize to equal keys")
	}
	if relevance.NormalizeTitleForMatch("Dune (Vol. 1)") == relevance.NormalizeTitleForMatch("Dune (Vol. 2)") {
		t.Fatal("distinct English volume markers must not normalize to equal keys")
	}

	for _, junk := range []string{"", "未知", "未知作者", "佚名", "匿名", "暂无简介", "N/A", "Unknown", "---", "無"} {
		if got := relevance.ScrubPlaceholder(junk); got != "" {
			t.Fatalf("ScrubPlaceholder(%q) = %q, want empty", junk, got)
		}
	}
	if got := relevance.ScrubPlaceholder("　Ｈａｒｒｙ　"); got != "Harry" {
		t.Fatalf("ScrubPlaceholder preserves case and folds fullwidth, got %q", got)
	}

	list := relevance.ScrubList([]string{"玄幻", "暂无", "玄幻", "修真", "N/A"})
	if len(list) != 2 || list[0] != "玄幻" || list[1] != "修真" {
		t.Fatalf("ScrubList = %#v", list)
	}

	authors := relevance.ScrubAuthorList([]string{
		"未知",
		"作者：张三；佚名 / 李四",
		"zhangsan",
		"ZHANGSAN",
		"bad\nline",
	})
	if len(authors) != 3 || authors[0] != "张三" || authors[1] != "李四" || authors[2] != "zhangsan" {
		t.Fatalf("ScrubAuthorList = %#v", authors)
	}

	if got := relevance.NormalizeAuthorForMatch([]string{"[美] 弗兰克 著", "乙", "未知", "甲"}); got != "弗兰克|乙|甲" && got != "甲|乙|弗兰克" {
		// ASCII/CJK UTF-8 sort order: '乙' (U+4E59) < '弗' (U+5F17) < '甲' (U+7532)
		if got != "乙|弗兰克|甲" {
			t.Fatalf("NormalizeAuthorForMatch = %q", got)
		}
	}
}

func TestScoringAndRankingCJKAndLatin(t *testing.T) {
	type item struct {
		ID   string
		Cand relevance.Candidate
	}

	items := []item{
		{ID: "desc", Cand: relevance.Candidate{Title: "无关书名", Authors: []string{"旁人"}, Description: "推荐三体全集"}},
		{ID: "cont", Cand: relevance.Candidate{Title: "重读三体笔记", Authors: []string{"读者"}}},
		{ID: "pref", Cand: relevance.Candidate{Title: "三体全集精校", Authors: []string{"匿名"}}},
		{ID: "auth", Cand: relevance.Candidate{Title: "球状闪电", Authors: []string{"刘慈欣"}}},
		{ID: "exact_low", Cand: relevance.Candidate{Title: "三体", Tier: "online"}},
		{ID: "exact_hi", Cand: relevance.Candidate{Title: "《三体》", Authors: []string{"刘慈欣"}, Tier: "cached", Cached: true, HasCover: true, AlternateCount: 2}},
		{ID: "spam", Cand: relevance.Candidate{Title: "三体" + strings.Repeat("广告", 35)}},
	}

	ranked := relevance.Rank("三体", items, func(it item) relevance.Candidate { return it.Cand })
	gotOrder := make([]string, len(ranked))
	for i, it := range ranked {
		gotOrder[i] = it.ID
	}
	wantOrder := []string{"exact_hi", "exact_low", "pref", "cont", "spam", "desc", "auth"}
	for i := range wantOrder {
		if gotOrder[i] != wantOrder[i] {
			t.Fatalf("rank order = %v, want %v", gotOrder, wantOrder)
		}
	}

	// Author match beats unrelated title
	sAuth := relevance.Score("刘慈欣", items[3].Cand)
	sOther := relevance.Score("刘慈欣", items[2].Cand)
	if sAuth <= sOther {
		t.Fatalf("expected author match (%v) > unrelated (%v)", sAuth, sOther)
	}

	// Combined title + author query boost
	sCombined := relevance.Score("三体 刘慈欣", items[5].Cand)
	sTitleOnly := relevance.Score("三体 刘慈欣", items[4].Cand)
	if sCombined <= sTitleOnly {
		t.Fatalf("expected title+author match (%v) > title-only (%v)", sCombined, sTitleOnly)
	}

	// Latin multi-token matching
	dune := relevance.Candidate{Title: "Dune Messiah", Authors: []string{"Frank Herbert"}}
	partial := relevance.Candidate{Title: "Messiah", Authors: []string{"Other"}}
	if relevance.Score("Dune Herbert", dune) <= relevance.Score("Dune Herbert", partial) {
		t.Fatal("expected combined Latin title+author score to beat partial match")
	}
}

func TestWithNormalizerOption(t *testing.T) {
	t2s := strings.NewReplacer("詭", "诡", "體", "体").Replace
	tradBook := relevance.Candidate{Title: "《詭秘之主》", Authors: []string{"愛潛水的烏賊"}}
	plainBook := relevance.Candidate{Title: "诡秘之主前传"}

	s1 := relevance.Score("诡秘之主", tradBook, relevance.WithNormalizer(t2s))
	s2 := relevance.Score("诡秘之主", plainBook, relevance.WithNormalizer(t2s))
	if s1 <= s2 {
		t.Fatalf("expected exact normalized trad match (%v) > prefix (%v)", s1, s2)
	}

	sc := relevance.New(relevance.WithNormalizer(t2s))
	if got := sc.NormalizeTitleForMatch("《三體》"); got != "三体" {
		t.Fatalf("Scorer.NormalizeTitleForMatch = %q, want 三体", got)
	}
}

func TestRelevanceRegressionFixes(t *testing.T) {
	// 1. Long light-novel / academic exact & prefix titles (>60 runes) are not penalized -400.
	longTitle := "关于我在异世界转生后在地下城寻求邂逅顺便拯救世界并开了一家书店这件事的全部记录与考据第一部"
	longPrefixMatch := longTitle + " 第2卷"
	shortPrefix := longTitle[:20] + "衍生"
	sExactLong := relevance.Score(longTitle, relevance.Candidate{Title: longTitle})
	sPrefixLong := relevance.Score(longTitle, relevance.Candidate{Title: longPrefixMatch})
	sPrefixShort := relevance.Score(longTitle[:20], relevance.Candidate{Title: shortPrefix})
	if sExactLong < 1000 {
		t.Fatalf("expected exact >60 rune title score >= 1000 (no -400 penalty), got %v", sExactLong)
	}
	if sPrefixLong <= 500 || sExactLong <= sPrefixShort {
		t.Fatalf("expected long exact (%v) > short prefix (%v) and long prefix (%v) > 500", sExactLong, sPrefixShort, sPrefixLong)
	}

	// 2. Zero-match works get NO consensus/quality bonus (+138), so real description/partial matches win.
	zeroMatchHighQuality := relevance.Candidate{
		Title:          "完全无关的畅销书",
		Authors:        []string{"知名作家"},
		Description:    "没有任何关系",
		Tier:           "cached",
		Cached:         true,
		HasCover:       true,
		AlternateCount: 6,
	}
	descMatchLowQuality := relevance.Candidate{
		Title:       "随笔集",
		Description: "探讨时间简史的书评",
	}
	partialLowQuality := relevance.Candidate{
		Title: "简史研究",
	}
	if s := relevance.Score("时间 简史", zeroMatchHighQuality); s != 0 {
		t.Fatalf("expected zero-match work to score 0, got %v", s)
	}
	if relevance.Score("时间简史", descMatchLowQuality) <= relevance.Score("时间简史", zeroMatchHighQuality) {
		t.Fatal("expected description match to outrank zero-match cached work")
	}
	if relevance.Score("时间 简史", partialLowQuality) <= relevance.Score("时间 简史", zeroMatchHighQuality) {
		t.Fatal("expected partial token match to outrank zero-match cached work")
	}

	// 3. Combined "<title> <author>" and spaceless CJK "<title><author>" ranking.
	trueWork := relevance.Candidate{Title: "三体", Authors: []string{"刘慈欣"}}
	titleContainsAuthor := relevance.Candidate{Title: "三体全集刘慈欣访谈", Authors: []string{"路人"}}
	titleOnly := relevance.Candidate{Title: "三体", Authors: []string{"路人"}}

	sTrue := relevance.Score("三体 刘慈欣", trueWork)
	sDerivative := relevance.Score("三体 刘慈欣", titleContainsAuthor)
	sOnly := relevance.Score("三体 刘慈欣", titleOnly)
	if sTrue <= sDerivative || sTrue <= sOnly {
		t.Fatalf("expected true work (%v) > derivative (%v) and title-only (%v)", sTrue, sDerivative, sOnly)
	}
	sSpacelessTrue := relevance.Score("三体刘慈欣", trueWork)
	sSpacelessOther := relevance.Score("三体刘慈欣", titleOnly)
	if sSpacelessTrue <= sSpacelessOther || sSpacelessTrue < 300 {
		t.Fatalf("expected spaceless CJK match (%v) > unrelated author (%v)", sSpacelessTrue, sSpacelessOther)
	}

	// 4. Short ASCII tokens enforce word boundaries (avoiding "a" matching "cat").
	if relevance.Score("a tale", relevance.Candidate{Title: "A Tale"}) <= relevance.Score("a tale", relevance.Candidate{Title: "Cat Tale"}) {
		t.Fatal("expected word-boundary match 'A Tale' > 'Cat Tale' for query 'a tale'")
	}
	if relevance.Score("go book", relevance.Candidate{Title: "Go Book"}) <= relevance.Score("go book", relevance.Candidate{Title: "Django Book"}) {
		t.Fatal("expected word-boundary match 'Go Book' > 'Django Book' for query 'go book'")
	}

	// 5. Tech tokens C++ / C# / F# preserve '+' and '#'.
	if relevance.NormalizeTitleForMatch("C++") != "c++" || relevance.NormalizeTitleForMatch("C#") != "c#" || relevance.NormalizeTitleForMatch("C") != "c" {
		t.Fatalf("unexpected tech token normalization: c++=%q c#=%q c=%q",
			relevance.NormalizeTitleForMatch("C++"),
			relevance.NormalizeTitleForMatch("C#"),
			relevance.NormalizeTitleForMatch("C"))
	}
	if relevance.Score("C++", relevance.Candidate{Title: "C++ Primer"}) <= relevance.Score("C++", relevance.Candidate{Title: "C Programming"}) {
		t.Fatal("expected C++ query to match C++ Primer above C Programming")
	}
	if relevance.Score("C++", relevance.Candidate{Title: "C Programming"}) != 0 {
		t.Fatal("expected C++ query not to match plain C Programming")
	}
	if relevance.Score("C# Guide", relevance.Candidate{Title: "C# Guide"}) <= relevance.Score("C# Guide", relevance.Candidate{Title: "C Guide"}) {
		t.Fatal("expected C# Guide to outrank C Guide")
	}
	if relevance.NormalizeTitleForMatch("A + B") != "a b" {
		t.Fatalf("expected standalone + to still normalize away, got %q", relevance.NormalizeTitleForMatch("A + B"))
	}

	// 6. Traditional volume & edition folding without OpenCC.
	if relevance.NormalizeTitleForMatch("Dune (Vol. 1)") != relevance.NormalizeTitleForMatch("Dune (Volume 1)") {
		t.Fatalf("expected Vol. 1 == Volume 1: %q vs %q",
			relevance.NormalizeTitleForMatch("Dune (Vol. 1)"),
			relevance.NormalizeTitleForMatch("Dune (Volume 1)"))
	}
	if relevance.NormalizeTitleForMatch("《三体》（修訂版）") != relevance.NormalizeTitleForMatch("三体") {
		t.Fatalf("expected traditional edition tag stripped, got %q", relevance.NormalizeTitleForMatch("《三体》（修訂版）"))
	}
	if relevance.NormalizeTitleForMatch("三体 第1冊") == relevance.NormalizeTitleForMatch("三体 第2冊") {
		t.Fatal("distinct traditional volume markers must not merge")
	}
}

func TestUniqueProvidersVsAlternateCount(t *testing.T) {
	// UniqueProviders > 0 uses distinct-source consensus: min(120, max(0, UniqueProviders-1)*20)
	// and ignores AlternateCount so same-source multi-format editions do not inflate score.
	sameSourceManyFormats := relevance.Candidate{
		Title:           "三体",
		UniqueProviders: 1,
		AlternateCount:  6,
	}
	threeSources := relevance.Candidate{
		Title:           "三体",
		UniqueProviders: 3,
		AlternateCount:  0,
	}
	tenSources := relevance.Candidate{
		Title:           "三体",
		UniqueProviders: 10,
	}
	legacyAlternates := relevance.Candidate{
		Title:           "三体",
		UniqueProviders: 0,
		AlternateCount:  2,
	}

	d1 := relevance.ScoreDetail("三体", sameSourceManyFormats)
	d3 := relevance.ScoreDetail("三体", threeSources)
	d10 := relevance.ScoreDetail("三体", tenSources)
	dLegacy := relevance.ScoreDetail("三体", legacyAlternates)

	if d1.QualityBonus != 0 || d1.Score != 1000 {
		t.Fatalf("UniqueProviders=1 should yield 0 consensus bonus even with AlternateCount=6, got %+v", d1)
	}
	if d3.QualityBonus != 40 || d3.Score != 1040 {
		t.Fatalf("UniqueProviders=3 should yield 40 consensus bonus, got %+v", d3)
	}
	if d10.QualityBonus != 120 || d10.Score != 1120 {
		t.Fatalf("UniqueProviders=10 should cap consensus bonus at 120, got %+v", d10)
	}
	if dLegacy.QualityBonus != 30 || dLegacy.Score != 1030 {
		t.Fatalf("UniqueProviders=0 should fall back to AlternateCount*15=30, got %+v", dLegacy)
	}
	if d3.Score <= d1.Score {
		t.Fatalf("3 unique sources (%v) must outrank 1 source with 6 alternates (%v)", d3.Score, d1.Score)
	}
}

func TestScoreDetailBucketsAndPrecisionMatch(t *testing.T) {
	cases := []struct {
		name          string
		query         string
		cand          relevance.Candidate
		wantBucket    relevance.MatchBucket
		wantPrecision bool
	}{
		{
			name:          "exact_title",
			query:         "三体",
			cand:          relevance.Candidate{Title: "《三体》"},
			wantBucket:    relevance.BucketExact,
			wantPrecision: true,
		},
		{
			name:          "exact_author",
			query:         "刘慈欣",
			cand:          relevance.Candidate{Title: "球状闪电", Authors: []string{"刘慈欣"}},
			wantBucket:    relevance.BucketExact,
			wantPrecision: true,
		},
		{
			name:          "exact_title_author_split_spaced",
			query:         "三体 刘慈欣",
			cand:          relevance.Candidate{Title: "三体", Authors: []string{"刘慈欣"}},
			wantBucket:    relevance.BucketExact,
			wantPrecision: true,
		},
		{
			name:          "exact_author_title_split_spaced",
			query:         "刘慈欣 三体",
			cand:          relevance.Candidate{Title: "三体", Authors: []string{"刘慈欣"}},
			wantBucket:    relevance.BucketExact,
			wantPrecision: true,
		},
		{
			name:          "exact_title_author_split_spaceless",
			query:         "三体刘慈欣",
			cand:          relevance.Candidate{Title: "三体", Authors: []string{"刘慈欣"}},
			wantBucket:    relevance.BucketExact,
			wantPrecision: true,
		},
		{
			name:          "exact_latin_title_author_split",
			query:         "Dune Frank Herbert",
			cand:          relevance.Candidate{Title: "Dune", Authors: []string{"Frank Herbert"}},
			wantBucket:    relevance.BucketExact,
			wantPrecision: true,
		},
		{
			name:          "non_boundary_split_not_exact",
			query:         "ab cd",
			cand:          relevance.Candidate{Title: "abc", Authors: []string{"d"}},
			wantBucket:    relevance.BucketNone,
			wantPrecision: false,
		},
		{
			name:          "strong_title_prefix",
			query:         "三体",
			cand:          relevance.Candidate{Title: "三体 第2部"},
			wantBucket:    relevance.BucketStrong,
			wantPrecision: true,
		},
		{
			name:          "strong_multi_token_all_in_title",
			query:         "三体 刘慈欣",
			cand:          relevance.Candidate{Title: "三体全集刘慈欣访谈", Authors: []string{"路人"}},
			wantBucket:    relevance.BucketStrong,
			wantPrecision: true,
		},
		{
			name:          "strong_title_author_combined",
			query:         "Dune Herbert",
			cand:          relevance.Candidate{Title: "Dune Messiah", Authors: []string{"Frank Herbert"}},
			wantBucket:    relevance.BucketStrong,
			wantPrecision: true,
		},
		{
			name:          "contains_title",
			query:         "三体",
			cand:          relevance.Candidate{Title: "重读三体笔记"},
			wantBucket:    relevance.BucketContains,
			wantPrecision: true,
		},
		{
			name:          "contains_author",
			query:         "慈欣",
			cand:          relevance.Candidate{Title: "未知书", Authors: []string{"刘慈欣"}},
			wantBucket:    relevance.BucketContains,
			wantPrecision: true,
		},
		{
			name:          "contains_tag_match",
			query:         "克苏鲁",
			cand:          relevance.Candidate{Title: "无关书名", Tags: []string{"暂无", "克苏鲁", "奇幻"}},
			wantBucket:    relevance.BucketContains,
			wantPrecision: true,
		},
		{
			name:          "tag_short_ascii_bounded",
			query:         "go",
			cand:          relevance.Candidate{Title: "Fruit", Tags: []string{"mango"}},
			wantBucket:    relevance.BucketNone,
			wantPrecision: false,
		},
		{
			name:          "metadata_description_only",
			query:         "三体",
			cand:          relevance.Candidate{Title: "随笔集", Description: "推荐三体全集", UniqueProviders: 5, Cached: true, HasCover: true},
			wantBucket:    relevance.BucketMetadata,
			wantPrecision: false,
		},
		{
			name:          "placeholder_description_ignored",
			query:         "暂无",
			cand:          relevance.Candidate{Title: "无关书名", Description: "暂无简介"},
			wantBucket:    relevance.BucketNone,
			wantPrecision: false,
		},
		{
			name:          "zero_match_no_bonus",
			query:         "三体",
			cand:          relevance.Candidate{Title: "完全无关", Authors: []string{"旁人"}, UniqueProviders: 8, Cached: true, HasCover: true},
			wantBucket:    relevance.BucketNone,
			wantPrecision: false,
		},
		{
			name:          "blank_query",
			query:         "   ",
			cand:          relevance.Candidate{Title: "三体"},
			wantBucket:    relevance.BucketNone,
			wantPrecision: false,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			d := relevance.ScoreDetail(tc.query, tc.cand)
			if d.Bucket != tc.wantBucket {
				t.Fatalf("Bucket = %v (%d), want %v (%d); detail=%+v", d.Bucket, d.Bucket, tc.wantBucket, tc.wantBucket, d)
			}
			if d.PrecisionMatch != tc.wantPrecision || relevance.IsPrecisionMatch(tc.query, tc.cand) != tc.wantPrecision {
				t.Fatalf("PrecisionMatch = %v, want %v; detail=%+v", d.PrecisionMatch, tc.wantPrecision, d)
			}
			if tc.wantBucket == relevance.BucketNone && (d.Score > 0 || d.QualityBonus != 0) {
				t.Fatalf("BucketNone must have score <= 0 and QualityBonus == 0, got %+v", d)
			}
			if d.Score != relevance.Score(tc.query, tc.cand) {
				t.Fatalf("ScoreDetail.Score (%v) != Score (%v)", d.Score, relevance.Score(tc.query, tc.cand))
			}
		})
	}
}

func TestHasDerivativeMarkerAndDemotion(t *testing.T) {
	positives := []string{
		"三体同人",
		"三体深度解读",
		"三體解讀",
		"三体剧情解析",
		"通关攻略",
		"全书剧透",
		"三体導讀",
		"三体书评集",
		"三体番外合集",
		"三体资料集",
		"三体设定集",
		"三体读书笔记",
		"Three Body Fanfic",
		"Dune Fan Fiction",
		"Dune_Summary",
		"Dune: Study Guide",
		"The Dune Companion",
		"Dune Analysis",
		"Book Review: Dune",
		"Dune Workbook",
		"Ｄｕｎｅ　Ｓｕｍｍａｒｙ",
	}
	for _, title := range positives {
		if !relevance.HasDerivativeMarker(title) {
			t.Fatalf("expected HasDerivativeMarker(%q) == true", title)
		}
	}

	negatives := []string{
		"三体",
		"三体 第2部：黑暗森林",
		"重读三体笔记",
		"The Preview",
		"Psychoanalysis Today",
		"Dune Messiah",
	}
	for _, title := range negatives {
		if relevance.HasDerivativeMarker(title) {
			t.Fatalf("expected HasDerivativeMarker(%q) == false", title)
		}
	}

	// Canonical works must strictly outrank high-consensus cached derivatives when query has no derivative marker.
	type namedCand struct {
		ID   string
		Cand relevance.Candidate
	}
	candidates := []namedCand{
		{ID: "fanfic_hi", Cand: relevance.Candidate{Title: "三体同人", Authors: []string{"同人作者"}, Tier: "cached", Cached: true, HasCover: true, UniqueProviders: 10}},
		{ID: "bracket_fanfic", Cand: relevance.Candidate{Title: "三体（同人）", Authors: []string{"作者"}, Tier: "cached", Cached: true, HasCover: true, UniqueProviders: 5}},
		{ID: "analysis_hi", Cand: relevance.Candidate{Title: "三体深度解读", Authors: []string{"学者"}, Tier: "cached", Cached: true, HasCover: true, UniqueProviders: 6}},
		{ID: "desc_only", Cand: relevance.Candidate{Title: "科幻杂志", Description: "专题：三体", UniqueProviders: 4}},
		{ID: "canon_vol", Cand: relevance.Candidate{Title: "三体 第2部", Tier: "online", UniqueProviders: 1}},
		{ID: "canon_exact", Cand: relevance.Candidate{Title: "《三体》", Tier: "online", UniqueProviders: 1}},
	}

	ranked := relevance.Rank("三体", candidates, func(it namedCand) relevance.Candidate { return it.Cand })
	got := make([]string, len(ranked))
	for i, it := range ranked {
		got[i] = it.ID
	}
	if got[0] != "canon_exact" || got[1] != "canon_vol" {
		t.Fatalf("expected canonical exact and volume first, got %v", got)
	}
	if got[len(got)-1] != "desc_only" {
		t.Fatalf("expected description-only last among matches, got %v", got)
	}

	fanficDetail := relevance.ScoreDetail("三体", candidates[0].Cand)
	bracketDetail := relevance.ScoreDetail("三体", candidates[1].Cand)
	canonVolDetail := relevance.ScoreDetail("三体", candidates[4].Cand)
	if !fanficDetail.IsDerivative || fanficDetail.DerivativePenalty != 280 || fanficDetail.Bucket > relevance.BucketContains {
		t.Fatalf("unexpected fanfic ScoreDetail: %+v", fanficDetail)
	}
	if bracketDetail.Score >= canonVolDetail.Score {
		t.Fatalf("bracketed derivative (%v) must score below canonical volume (%v)", bracketDetail.Score, canonVolDetail.Score)
	}

	// When query explicitly contains derivative marker, no demotion penalty is applied.
	qWithFanfic := relevance.ScoreDetail("三体同人", candidates[0].Cand)
	if qWithFanfic.DerivativePenalty != 0 || qWithFanfic.Bucket != relevance.BucketExact || qWithFanfic.Score < 1000 {
		t.Fatalf("expected no derivative penalty when query includes '同人', got %+v", qWithFanfic)
	}
	qWithAnalysis := relevance.ScoreDetail("三体深度解读", candidates[2].Cand)
	if qWithAnalysis.DerivativePenalty != 0 || qWithAnalysis.Bucket != relevance.BucketExact {
		t.Fatalf("expected no derivative penalty when query includes '解读', got %+v", qWithAnalysis)
	}
	duneSummary := relevance.Candidate{Title: "Dune Summary", Authors: []string{"Helper"}}
	if d := relevance.ScoreDetail("Dune summary", duneSummary); d.DerivativePenalty != 0 || d.Bucket != relevance.BucketExact {
		t.Fatalf("expected no derivative penalty when query includes 'summary', got %+v", d)
	}
	if d := relevance.ScoreDetail("Dune", duneSummary); d.DerivativePenalty != 280 || d.Bucket > relevance.BucketContains {
		t.Fatalf("expected derivative penalty for 'Dune Summary' on query 'Dune', got %+v", d)
	}
}

func TestScorerMethodsBucketsAndTieStability(t *testing.T) {
	t2s := strings.NewReplacer("體", "体", "劉", "刘", "解", "解", "讀", "读").Replace
	sc := relevance.New(relevance.WithNormalizer(t2s))

	tradExact := relevance.Candidate{Title: "《三體》", Authors: []string{"劉慈欣"}, UniqueProviders: 1}
	tradDeriv := relevance.Candidate{Title: "三體解讀", Authors: []string{"評論家"}, UniqueProviders: 4, Cached: true}
	if !sc.IsPrecisionMatch("三体", tradExact) {
		t.Fatal("expected Scorer.IsPrecisionMatch true for Traditional title")
	}
	if !sc.HasDerivativeMarker("三體解讀") {
		t.Fatal("expected Scorer.HasDerivativeMarker true for Traditional '解讀'")
	}
	rankedCands := sc.Rank("三体", []relevance.Candidate{tradDeriv, tradExact})
	if rankedCands[0].Title != "《三體》" {
		t.Fatalf("expected Scorer.Rank to put canonical Traditional exact match first, got %+v", rankedCands)
	}

	// Tie preservation on identical bucket + score.
	type tieItem struct {
		ID   string
		Cand relevance.Candidate
	}
	ties := []tieItem{
		{ID: "first", Cand: relevance.Candidate{Title: "三体", UniqueProviders: 2}},
		{ID: "second", Cand: relevance.Candidate{Title: "三体", UniqueProviders: 2}},
		{ID: "zero_a", Cand: relevance.Candidate{Title: "无关A"}},
		{ID: "zero_b", Cand: relevance.Candidate{Title: "无关B"}},
	}
	rankedTies := relevance.RankWithScorer(sc, "三体", ties, func(it tieItem) relevance.Candidate { return it.Cand })
	if rankedTies[0].ID != "first" || rankedTies[1].ID != "second" || rankedTies[2].ID != "zero_a" || rankedTies[3].ID != "zero_b" {
		t.Fatalf("expected stable tie order, got %+v", rankedTies)
	}
}

func TestWave0RelevanceAuditFixes(t *testing.T) {
	// SDK-REL-006: Built-in Traditional->Simplified folding works without external WithNormalizer.
	trad := relevance.Candidate{Title: "《詭秘之主》", Authors: []string{"愛潛水的烏賊"}}
	dTrad := relevance.ScoreDetail("诡秘之主", trad)
	if dTrad.Bucket != relevance.BucketExact || dTrad.Score < 1000 {
		t.Fatalf("expected built-in Trad->Simp exact match, got %+v", dTrad)
	}

	// SDK-WIRE-003: Candidate.ISBN exact match scores BucketExact.
	isbnCand := relevance.Candidate{Title: "Three-Body Problem", ISBN: "978-7-5366-9293-0"}
	dISBN := relevance.ScoreDetail("7536692935", isbnCand)
	if dISBN.Bucket != relevance.BucketExact || !dISBN.PrecisionMatch || dISBN.Score < 1000 {
		t.Fatalf("expected ISBN-10/ISBN-13 exact match, got %+v", dISBN)
	}

	// SDK-REL-001: Main-title-only length penalty + fixed small volume penalty.
	// "Dune Messiah" (sequel) outranks "Dune (Vol. 2)" (volume suffix), and long subtitle does not crush main-title match.
	messiah := relevance.ScoreDetail("Dune", relevance.Candidate{Title: "Dune Messiah"})
	vol2 := relevance.ScoreDetail("Dune", relevance.Candidate{Title: "Dune (Vol. 2)"})
	subLong := relevance.ScoreDetail("Harry Potter", relevance.Candidate{Title: "Harry Potter: And the Very Long Descriptive Subtitle Edition"})
	if messiah.Score <= vol2.Score {
		t.Fatalf("expected Dune Messiah (%v) > Dune (Vol. 2) (%v)", messiah.Score, vol2.Score)
	}
	if subLong.Bucket != relevance.BucketStrong || subLong.Score < 680 {
		t.Fatalf("expected subtitle match not to suffer linear subtitle length penalty, got %+v", subLong)
	}

	// SDK-REL-002: Bidirectional spaceless CJK "<title><author>" and "<author><title>".
	threeBody := relevance.Candidate{Title: "三体", Authors: []string{"刘慈欣"}}
	if d := relevance.ScoreDetail("刘慈欣三体", threeBody); d.Bucket != relevance.BucketExact {
		t.Fatalf("expected reverse spaceless <author><title> BucketExact, got %+v", d)
	}
	if d := relevance.ScoreDetail("三体刘慈欣", threeBody); d.Bucket != relevance.BucketExact {
		t.Fatalf("expected spaceless <title><author> BucketExact, got %+v", d)
	}
	// R5: "三体刘慈欣" -> unrelated book by 刘慈欣 beats unrelated author with matching title.
	wandering := relevance.Candidate{Title: "球状闪电", Authors: []string{"刘慈欣"}}
	if d := relevance.ScoreDetail("三体刘慈欣", wandering); !d.PrecisionMatch || d.Bucket < relevance.BucketContains {
		t.Fatalf("expected author in spaceless query to match PrecisionMatch, got %+v", d)
	}

	// SDK-REL-003: <=2-byte ASCII bounded-token match ("go" does NOT match "Django Book").
	if d := relevance.ScoreDetail("go", relevance.Candidate{Title: "Django Book"}); d.Bucket != relevance.BucketNone || d.Score != 0 {
		t.Fatalf("expected 'go' not to match 'Django Book', got %+v", d)
	}
	if d := relevance.ScoreDetail("go", relevance.Candidate{Title: "Go Programming"}); d.Bucket != relevance.BucketStrong {
		t.Fatalf("expected 'go' to prefix-match 'Go Programming', got %+v", d)
	}

	// SDK-REL-004: Contextual derivative demotion — 《解析几何》 is NOT demoted.
	if relevance.HasDerivativeMarker("解析几何") || relevance.HasDerivativeMarker("《解析几何》") {
		t.Fatal("《解析几何》 must NOT be flagged as derivative")
	}
	if d := relevance.ScoreDetail("几何", relevance.Candidate{Title: "《解析几何》"}); d.IsDerivative || d.DerivativePenalty != 0 {
		t.Fatalf("expected 《解析几何》 to have zero derivative penalty, got %+v", d)
	}
	for _, deriv := range []string{"三体（解析）", "三体：解析", "三体剧情解析", "微积分导读", "通关攻略"} {
		if !relevance.HasDerivativeMarker(deriv) {
			t.Fatalf("expected contextual derivative %q to be flagged", deriv)
		}
	}

	// SDK-REL-005: Reverse author substring match (len >= 2).
	if d := relevance.ScoreDetail("刘慈欣", relevance.Candidate{Title: "球状闪电", Authors: []string{"慈欣"}}); !d.PrecisionMatch || d.Bucket != relevance.BucketContains {
		t.Fatalf("expected reverse author substring match for 慈欣 in 刘慈欣, got %+v", d)
	}
	if d := relevance.ScoreDetail("刘", relevance.Candidate{Title: "球状闪电", Authors: []string{"刘慈欣"}}); !d.PrecisionMatch {
		t.Fatalf("expected forward author substring match for 刘 in 刘慈欣, got %+v", d)
	}

	// CLI-SEARCH-014: Canonical Consensus helper.
	if got := relevance.Consensus([]string{"zlib", "ZLIB", " legado:1 ", "", "tg"}); got != 3 {
		t.Fatalf("Consensus = %d, want 3", got)
	}
	if got := relevance.ConsensusBonus(3); got != 40 {
		t.Fatalf("ConsensusBonus(3) = %v, want 40", got)
	}
}
