package relevance

import (
	"fmt"
	"testing"
)

func buildBenchCandidates(n int) []Candidate {
	titles := []string{
		"《三体》",
		"三体 第2部：黑暗森林",
		"三体（同人）",
		"球状闪电",
		"《詭秘之主》（修訂版）",
		"Dune",
		"Dune Messiah",
		"Harry Potter: And the Sorcerer's Stone",
		"Go Programming Language",
		"C++ Primer",
	}
	authors := [][]string{
		{"刘慈欣"},
		{"愛潛水的烏賊"},
		{"Frank Herbert"},
		{"J. K. Rowling"},
		{"Alan Donovan", "Brian Kernighan"},
	}
	tags := [][]string{
		{"科幻", "雨果奖"},
		{"奇幻", "克苏鲁"},
		{"sci-fi"},
		{"programming", "C++"},
		nil,
	}
	descs := []string{
		"",
		"地球往事三部曲",
		"A science fiction classic exploring civilization.",
	}
	out := make([]Candidate, n)
	for i := range n {
		// Make titles/authors repeat cleanly across 10k realistic catalog shapes while keeping unique suffixes too.
		t := titles[i%len(titles)]
		if i%3 == 0 {
			t = fmt.Sprintf("%s 第%d部", t, i%2000+1)
		}
		out[i] = Candidate{
			Title:           t,
			Authors:         authors[i%len(authors)],
			Tags:            tags[i%len(tags)],
			Description:     descs[i%len(descs)],
			Tier:            "cached",
			Cached:          i%2 == 0,
			HasCover:        i%3 == 0,
			UniqueProviders: i%5 + 1,
			TieBreakKey:     fmt.Sprintf("w-%06d", i),
		}
	}
	return out
}

func BenchmarkScoreUncachedVsPrepared(b *testing.B) {
	c := Candidate{
		Title:           "《三体》 第2部：黑暗森林",
		Authors:         []string{"刘慈欣"},
		Tags:            []string{"科幻", "雨果奖"},
		Description:     "地球往事三部曲第二部",
		Tier:            "cached",
		Cached:          true,
		HasCover:        true,
		UniqueProviders: 4,
	}
	b.Run("uncached_ScoreDetail", func(b *testing.B) {
		sc := newUncachedScorer()
		b.ReportAllocs()
		b.ResetTimer()
		for range b.N {
			_ = sc.ScoreDetail("三体 刘慈欣", c)
		}
	})
	b.Run("warm_ScorePrepared", func(b *testing.B) {
		sc := New()
		pq := sc.PrepareQuery("三体 刘慈欣")
		_ = sc.ScorePrepared(pq, c)
		b.ReportAllocs()
		b.ResetTimer()
		for range b.N {
			_ = sc.ScorePrepared(pq, c)
		}
	})
}

func BenchmarkRankCatalog(b *testing.B) {
	for _, size := range []int{2000, 20000} {
		items := buildBenchCandidates(size)
		b.Run(fmt.Sprintf("uncached_%d", size), func(b *testing.B) {
			sc := newUncachedScorer()
			b.ReportAllocs()
			b.ResetTimer()
			for range b.N {
				_ = RankWithScorer(sc, "三体 刘慈欣", items, func(c Candidate) Candidate { return c })
			}
		})
		b.Run(fmt.Sprintf("warm_%d", size), func(b *testing.B) {
			sc := New()
			_ = RankWithScorer(sc, "三体 刘慈欣", items, func(c Candidate) Candidate { return c })
			b.ReportAllocs()
			b.ResetTimer()
			for range b.N {
				_ = RankWithScorer(sc, "三体 刘慈欣", items, func(c Candidate) Candidate { return c })
			}
		})
	}
}
