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
