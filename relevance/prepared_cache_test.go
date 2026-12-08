package relevance

import (
	"fmt"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"
)

func testCorpus() (queries []string, candidates []Candidate) {
	queries = []string{
		"",
		"   ",
		"《》",
		"---",
		"三体",
		"《三体》",
		"三体 刘慈欣",
		"刘慈欣 三体",
		"三体刘慈欣",
		"刘慈欣三体",
		"三體",
		"詭秘之主",
		"三体同人",
		"三体深度解读",
		"三体 第2部",
		"刘慈欣",
		"慈欣",
		"克苏鲁",
		"科幻",
		"时间简史",
		"时间 简史",
		"随笔",
		"解析几何",
		"几何",
		"Dune",
		"Dune Messiah",
		"Dune Frank Herbert",
		"Dune Herbert",
		"Dune (Vol. 1)",
		"Dune summary",
		"Harry Potter",
		"a tale",
		"go",
		"go book",
		"C++",
		"C# Guide",
		"A + B",
		"7536692935",
		"978-7-5366-9293-0",
		"9780143127741",
		"暂无",
		"未知",
		"Vol. 2",
		"关于我在异世界转生后",
		"關於我在異世界轉生後",
		"ab cd",
		"alpha beta gamma",
		"12345",
		"foo",
		"bar",
		"编程指南",
	}

	longTitle := "关于我在异世界转生后在地下城寻求邂逅顺便拯救世界并开了一家书店这件事的全部记录与考据第一部"
	veryLongTitle := strings.Repeat("Three Body 超长标题测试 ", 60) // > 1024 bytes (bypasses short-key cache)
	longDesc := strings.Repeat("三体科幻宇宙背景与黑暗森林法则详细解析说明 ", 80)

	candidates = []Candidate{
		{Title: "《三体》", Authors: []string{"刘慈欣"}, ISBN: "978-7-5366-9293-0", Tags: []string{"科幻", "雨果奖"}, Description: "地球往事三部曲第一部", Tier: "cached", Cached: true, HasCover: true, UniqueProviders: 4, TieBreakKey: "w1"},
		{Title: "《三體》", Authors: []string{"劉慈欣"}, Tier: "online", UniqueProviders: 2, TieBreakKey: "w2"},
		{Title: "三体 第2部：黑暗森林", Authors: []string{"刘慈欣"}, Tier: "file", HasCover: true, UniqueProviders: 1, TieBreakKey: "w3"},
		{Title: "三体（同人）", Authors: []string{"同人作者"}, Tier: "cached", Cached: true, HasCover: true, UniqueProviders: 8},
		{Title: "三体深度解读", Authors: []string{"评论家"}, Cached: true, UniqueProviders: 5},
		{Title: "三体：解析", Authors: []string{"学者"}, AlternateCount: 3},
		{Title: "《解析几何》", Authors: []string{"数学家"}, Tags: []string{"数学", "教材"}},
		{Title: "重读三体笔记", Authors: []string{"书评人"}, Description: "重读随笔"},
		{Title: "三体全集刘慈欣访谈", Authors: []string{"路人"}, Tags: []string{"访谈"}},
		{Title: "球状闪电", Authors: []string{"刘慈欣"}, Tags: []string{"科幻", "克苏鲁"}},
		{Title: "未知书", Authors: []string{"慈欣"}},
		{Title: "随笔集", Authors: []string{"作者：佚名"}, Tags: []string{"暂无", "克苏鲁"}, Description: "探讨时间简史的书评与推荐三体全集", UniqueProviders: 5, Cached: true, HasCover: true},
		{Title: "简史研究", Authors: []string{"未知"}, Description: "暂无简介"},
		{Title: "《詭秘之主》", Authors: []string{"愛潛水的烏賊"}, Tags: []string{"奇幻", "克苏鲁"}, UniqueProviders: 3},
		{Title: "诡秘之主前传", Authors: []string{"爱潜水的乌贼"}},
		{Title: "Dune", Authors: []string{"Frank Herbert"}, ISBN: "9780143127741", Tags: []string{"sci-fi"}, UniqueProviders: 6, Cached: true},
		{Title: "Dune Messiah", Authors: []string{"Frank Herbert"}, UniqueProviders: 3},
		{Title: "Dune (Vol. 2)", Authors: []string{"Herbert, Frank"}},
		{Title: "Dune Summary", Authors: []string{"Helper"}},
		{Title: "Dune: Study Guide", Authors: []string{"Coach"}},
		{Title: "Harry Potter: And the Very Long Descriptive Subtitle Edition", Authors: []string{"J. K. Rowling"}},
		{Title: "A Tale", Authors: []string{"Writer"}},
		{Title: "Cat Tale", Authors: []string{"Writer"}},
		{Title: "Go Programming", Authors: []string{"Alan", "Brian"}},
		{Title: "Django Book", Authors: []string{"Adrian"}},
		{Title: "Fruit", Authors: []string{"Chef"}, Tags: []string{"mango"}},
		{Title: "C++ Primer", Authors: []string{"Stanley Lippman", "Josee Lajoie", "Barbara Moo"}, Tags: []string{"C++", "programming"}},
		{Title: "C Programming", Authors: []string{"K", "R"}},
		{Title: "C# Guide", Authors: []string{"MS"}},
		{Title: "abc", Authors: []string{"d"}},
		{Title: "Alpha\nNewline", Authors: []string{"bad\nauthor"}},
		{Title: longTitle, Authors: []string{"轻小说作者"}},
		{Title: longTitle + " 第2卷", Authors: []string{"轻小说作者"}},
		{Title: veryLongTitle, Authors: []string{strings.Repeat("超长作者名字", 25)}},
		{Title: "长简介作品", Description: longDesc, Tags: []string{"a", "b", "c", "d", "e"}},
		{Title: "A", Authors: []string{"B", "C", "D", "E", "F"}}, // >4 authors skips +40 combo bonus
		{Title: "Multi Sep Author", Authors: []string{"作者：张三; 李四/王五、赵六"}},
		{Title: "Placeholder Author", Authors: []string{"未知作者", "N/A", "-"}},
		{Title: "Empty", Authors: nil, Tags: nil},
		{Title: "Duplicate Author List", Authors: []string{"刘慈欣", "刘慈欣"}},
		{Title: "Weird Null Prefix", Authors: []string{"\x00foo"}},
		{Title: "a|b Author Single", Authors: []string{"a|b"}},
		{Title: "a b Author Split", Authors: []string{"a", "b"}},
		{Title: "Tag Exact", Authors: []string{"路人"}, Tags: []string{"C++", "Go", "科幻"}},
		{Title: "Tag Multi Token", Authors: []string{"路人"}, Tags: []string{"alpha beta", "gamma"}},
		{Title: "ISBN Match Unrelated Name", ISBN: "0-14-312774-8"},
		{Title: "Dune", Authors: []string{"Frank Herbert"}, AlternateCount: 4, Tier: "file"},
		{Title: "《三体》（修訂版）", Authors: []string{"【中】刘慈欣（著）"}},
		{Title: "三体 第1冊", Authors: []string{"刘慈欣"}},
		{Title: "三体 第2冊", Authors: []string{"刘慈欣"}},
		{Title: "Three-Body Problem", ISBN: "978-7-5366-9293-0"},
		{Title: "Alpha Beta", Authors: []string{"Gamma"}, Tags: []string{"alpha", "beta", "gamma"}},
		{Title: "Empty Tag Case", Tags: []string{"", " ", "---"}},
		{Title: "CJK + Eng 编程指南", Authors: []string{"a", "1:b"}},
		{Title: "Prefix Collision", Authors: []string{"a1", "b"}},
		{Title: "bar foo", Description: "Ｄｕｎｅ　Ｓｕｍｍａｒｙ"},
	}
	return queries, candidates
}

func TestPreparedQueryAndCacheParity(t *testing.T) {
	queries, candidates := testCorpus()
	pairs := len(queries) * len(candidates)
	if pairs < 2700 {
		t.Fatalf("expected >= 2700 parity test pairs, got %d", pairs)
	}

	customNorm := strings.NewReplacer("體", "体", "詭", "诡", "劉", "刘", "烏", "乌", "賊", "贼", "編", "编").Replace
	configs := []struct {
		name     string
		uncached *Scorer
		cached   *Scorer
		opts     []Option
	}{
		{
			name:     "default",
			uncached: newUncachedScorer(),
			cached:   New(),
		},
		{
			name:     "custom_normalizer_and_markers",
			uncached: newUncachedScorer(WithNormalizer(customNorm), WithDerivativeMarkers([]string{"同人", "编程指南"})),
			cached:   New(WithNormalizer(customNorm), WithDerivativeMarkers([]string{"同人", "编程指南"})),
			opts:     []Option{WithNormalizer(customNorm), WithDerivativeMarkers([]string{"同人", "编程指南"})},
		},
	}

	for _, cfg := range configs {
		t.Run(cfg.name, func(t *testing.T) {
			wantDetails := make([][]ScoreBreakdown, len(queries))
			for qi, q := range queries {
				row := make([]ScoreBreakdown, len(candidates))
				for ci, c := range candidates {
					row[ci] = cfg.uncached.ScoreDetail(q, c)
				}
				wantDetails[qi] = row
			}
			// Two full passes: pass 1 populates bounded caches, pass 2 exercises warmed cache hits.
			for pass := range 2 {
				for qi, q := range queries {
					pqMethod := cfg.cached.PrepareQuery(q)
					pqTop := PrepareQuery(q, cfg.opts...)
					for ci, c := range candidates {
						want := wantDetails[qi][ci]
						if got := cfg.cached.ScoreDetail(q, c); !reflect.DeepEqual(got, want) {
							t.Fatalf("pass=%d cached ScoreDetail mismatch q=%q cand=%+v:\n got=%+v\nwant=%+v", pass, q, c, got, want)
						}
						if got := cfg.cached.ScorePrepared(pqMethod, c); !reflect.DeepEqual(got, want) {
							t.Fatalf("pass=%d Scorer.ScorePrepared mismatch q=%q cand=%+v:\n got=%+v\nwant=%+v", pass, q, c, got, want)
						}
						if got := ScorePrepared(pqTop, c); !reflect.DeepEqual(got, want) {
							t.Fatalf("pass=%d ScorePrepared mismatch q=%q cand=%+v:\n got=%+v\nwant=%+v", pass, q, c, got, want)
						}
					}
				}
			}

			// Verify Rank / RankWithScorer parity against uncached RankWithScorer.
			for _, q := range []string{"三体", "三体 刘慈欣", "Dune", "go", "978-7-5366-9293-0"} {
				wantRanked := RankWithScorer(cfg.uncached, q, candidates, func(c Candidate) Candidate { return c })
				gotRanked := RankWithScorer(cfg.cached, q, candidates, func(c Candidate) Candidate { return c })
				if !reflect.DeepEqual(gotRanked, wantRanked) {
					t.Fatalf("RankWithScorer mismatch for q=%q", q)
				}
			}
		})
	}

	// Cross-scorer PreparedQuery fallback safety + zero-value PreparedQuery safety.
	customScorer := New(WithNormalizer(customNorm), WithDerivativeMarkers([]string{"笔记"}))
	defaultScorerInst := New()
	pqDefault := defaultScorerInst.PrepareQuery("三体")
	derivCand := Candidate{Title: "重读三体笔记", Authors: []string{"书评人"}}
	wantCustom := customScorer.ScoreDetail("三体", derivCand)
	if got := customScorer.ScorePrepared(pqDefault, derivCand); !reflect.DeepEqual(got, wantCustom) {
		t.Fatalf("cross-scorer ScorePrepared mismatch: got=%+v want=%+v", got, wantCustom)
	}
	zeroPQ := PreparedQuery{}
	if got := ScorePrepared(zeroPQ, Candidate{Title: "三体同人"}); got.Bucket != BucketNone || !got.IsDerivative {
		t.Fatalf("zero PreparedQuery = %+v, want BucketNone with IsDerivative=true", got)
	}
	var nilScorer *Scorer
	pqNil := nilScorer.PrepareQuery("三体")
	if got := nilScorer.ScorePrepared(pqNil, candidates[0]); !reflect.DeepEqual(got, ScoreDetail("三体", candidates[0])) {
		t.Fatalf("nil Scorer ScorePrepared mismatch: got=%+v", got)
	}
}

func TestCacheBoundedMemoryAndIsolation(t *testing.T) {
	if NormalizerVersion == "" {
		t.Fatal("NormalizerVersion must be non-empty")
	}

	sc := New()
	const totalItems = 38000 // Exceeds all per-cache caps (32768, 16384, 4096)
	pq := sc.PrepareQuery("Unique Book Title")
	for i := range totalItems {
		title := fmt.Sprintf("Unique Book Title %d (Vol. %d)", i, i%9+1)
		author := fmt.Sprintf("Author %d", i)
		tag := fmt.Sprintf("tag-%d", i)
		desc := fmt.Sprintf("Description paragraph about %d", i)
		c := Candidate{
			Title:       title,
			Authors:     []string{author},
			Tags:        []string{tag},
			Description: desc,
		}
		_ = sc.ScorePrepared(pq, c)
		_ = sc.ScrubAuthorList(c.Authors)
	}

	checkBound := func(name string, got, capLimit int) {
		t.Helper()
		if got == 0 {
			t.Fatalf("%s unexpectedly empty after %d items", name, totalItems)
		}
		if got > capLimit {
			t.Fatalf("%s len %d exceeded capacity bound %d", name, got, capLimit)
		}
	}
	checkBound("titles", sc.caches.titles.len(), sc.caches.titles.capacity())
	checkBound("mainMetrics", sc.caches.mainMetrics.len(), sc.caches.mainMetrics.capacity())
	checkBound("derivs", sc.caches.derivs.len(), sc.caches.derivs.capacity())
	checkBound("authors", sc.caches.authors.len(), sc.caches.authors.capacity())
	checkBound("scrubAuthors", sc.caches.scrubAuthors.len(), sc.caches.scrubAuthors.capacity())
	checkBound("tags", sc.caches.tags.len(), sc.caches.tags.capacity())
	checkBound("descs", sc.caches.descs.len(), sc.caches.descs.capacity())

	// Oversized keys must not enter caches.
	isolated := New()
	oversizedTitle := strings.Repeat("A", maxShortCacheBytes+1)
	oversizedDesc := strings.Repeat("B", maxDescCacheBytes+1)
	_ = isolated.ScoreDetail("AAA", Candidate{
		Title:       oversizedTitle,
		Authors:     []string{oversizedTitle},
		Tags:        []string{oversizedTitle},
		Description: oversizedDesc,
	})
	if isolated.caches.titles.len() != 1 { // only the short query "AAA" may be cached, NOT oversizedTitle
		t.Fatalf("oversized title should not be cached; titles.len=%d", isolated.caches.titles.len())
	}
	if isolated.caches.mainMetrics.len() != 0 {
		t.Fatalf("oversized mainMetrics should not be cached; len=%d", isolated.caches.mainMetrics.len())
	}
	if isolated.caches.authors.len() != 1 { // only query author "AAA", NOT oversized author
		t.Fatalf("oversized author should not be cached; authors.len=%d", isolated.caches.authors.len())
	}
	if isolated.caches.tags.len() != 0 {
		t.Fatalf("oversized tags should not be cached; len=%d", isolated.caches.tags.len())
	}
	if isolated.caches.descs.len() != 0 {
		t.Fatalf("oversized desc should not be cached; len=%d", isolated.caches.descs.len())
	}

	// Verify ScrubAuthorList anti-aliasing: mutating returned slice must not poison cache.
	authIn := []string{"Alice"}
	got1 := isolated.ScrubAuthorList(authIn)
	got1[0] = "CORRUPTED"
	got2 := isolated.ScrubAuthorList(authIn)
	if !slices.Equal(got2, []string{"Alice"}) {
		t.Fatalf("cached ScrubAuthorList aliased caller slice: %v", got2)
	}

	// Verify sliceCacheKey collision immunity.
	if isolated.NormalizeAuthorForMatch([]string{"a|b"}) == isolated.NormalizeAuthorForMatch([]string{"a", "b"}) {
		t.Fatal("distinct author slices collided")
	}
	k1, ok1 := sliceCacheKey([]string{"a", "1:b"}, maxShortCacheBytes)
	k2, ok2 := sliceCacheKey([]string{"a1", "b"}, maxShortCacheBytes)
	if !ok1 || !ok2 || k1 == k2 {
		t.Fatalf("sliceCacheKey collided: %q vs %q", k1, k2)
	}
	k3, ok3 := sliceCacheKey([]string{"\x00foo"}, maxShortCacheBytes)
	k4, ok4 := sliceCacheKey([]string{"foo"}, maxShortCacheBytes)
	if !ok3 || !ok4 || k3 == k4 {
		t.Fatalf("sliceCacheKey NUL prefix collided: %q vs %q", k3, k4)
	}

	// Scorer isolation: distinct custom normalizers must not interfere.
	sMap := New(WithNormalizer(strings.NewReplacer("foo", "xyz").Replace))
	sPlain := New()
	if sMap.NormalizeTitleForMatch("foo") != "xyz" || sPlain.NormalizeTitleForMatch("foo") != "foo" {
		t.Fatal("Scorer custom normalizer isolation failed")
	}
}

func TestConcurrentScorePreparedRace(t *testing.T) {
	queries, candidates := testCorpus()
	sc := New()
	pq := sc.PrepareQuery("三体 刘慈欣")

	const workers = 8
	var wg sync.WaitGroup
	wg.Add(workers)
	for g := range workers {
		go func(id int) {
			defer wg.Done()
			for iter := range 250 {
				q := queries[(id*31+iter)%len(queries)]
				c := candidates[(id*17+iter)%len(candidates)]
				if iter%5 == 0 {
					// Exercise eviction & insertion under concurrent readers.
					c.Title = fmt.Sprintf("Concurrent Title %d-%d", id, iter)
				}
				_ = sc.ScorePrepared(pq, c)
				_ = sc.ScoreDetail(q, c)
				_ = sc.HasDerivativeMarker(c.Title)
				_ = sc.NormalizeTitleForMatch(c.Title)
				_ = sc.NormalizeAuthorForMatch(c.Authors)
				_ = sc.ScrubAuthorList(c.Authors)
			}
			_ = sc.Rank("三体", candidates[:16])
		}(g)
	}
	wg.Wait()
}

func TestPreparedWarmScoreAllocBudget(t *testing.T) {
	sc := New()
	pq := sc.PrepareQuery("三体")
	cands := []Candidate{
		{
			Title:           "《三体》",
			Authors:         []string{"刘慈欣"},
			Tags:            []string{"科幻"},
			Description:     "地球往事",
			Tier:            "cached",
			Cached:          true,
			HasCover:        true,
			UniqueProviders: 4,
		},
		{
			Title:   "球状闪电",
			Authors: []string{"刘慈欣"},
		},
		{
			Title:   "Dune Messiah",
			Authors: []string{"Frank Herbert"},
			Tags:    []string{"sci-fi"},
		},
		{
			Title:           "《三体》 第2部：黑暗森林",
			Authors:         []string{"刘慈欣", "Ken Liu"},
			Tags:            []string{"科幻", "雨果奖"},
			Description:     "地球往事三部曲第二部",
			Tier:            "cached",
			Cached:          true,
			HasCover:        true,
			UniqueProviders: 4,
		},
	}

	// Warm caches.
	for _, c := range cands {
		_ = sc.ScorePrepared(pq, c)
	}

	// Deterministic machine-independent regression gate: warm ScorePrepared must perform 0 heap allocations.
	for _, c := range cands {
		allocs := testing.AllocsPerRun(50, func() {
			_ = sc.ScorePrepared(pq, c)
		})
		if allocs > 0 {
			t.Fatalf("warm ScorePrepared(%q) allocs = %v, want 0", c.Title, allocs)
		}
	}
}
