package textnorm

import (
	"fmt"
	"math/rand/v2"
	"strings"
	"testing"
	"unicode"
)

func foldFullwidthRef(s string) string {
	if s == "" {
		return ""
	}
	var b strings.Builder
	b.Grow(len(s))
	for _, r := range s {
		switch {
		case r == '\u3000' || r == '\u00A0' || r == '\u2007' || r == '\u202F' || r == '\u2009' || r == '\u200A':
			b.WriteByte(' ')
		case r == '\u200B' || r == '\u200C' || r == '\u200D' || r == '\uFEFF':
			continue
		case r >= '\uFF01' && r <= '\uFF5E':
			b.WriteRune(r - 0xFEE0)
		default:
			if rep, ok := compatMultiMap[r]; ok {
				b.WriteString(rep)
			} else {
				b.WriteRune(r)
			}
		}
	}
	return strings.TrimSpace(b.String())
}

func foldTradToSimpRef(s string) string {
	if s == "" {
		return ""
	}
	changed := false
	for _, r := range s {
		if _, ok := tradToSimpRune[r]; ok {
			changed = true
			break
		}
	}
	if !changed {
		return s
	}
	var b strings.Builder
	b.Grow(len(s))
	for _, r := range s {
		if simp, ok := tradToSimpRune[r]; ok {
			b.WriteRune(simp)
		} else {
			b.WriteRune(r)
		}
	}
	return b.String()
}

func collapseMatchRunesRef(s string) string {
	var b strings.Builder
	b.Grow(len(s))
	prevSpace := true
	prevCJK := false
	prevTechBase := false
	for _, r := range strings.ToLower(s) {
		if (r == '+' || r == '#') && prevTechBase {
			b.WriteRune(r)
			prevSpace = false
			prevCJK = false
			prevTechBase = true
			continue
		}
		if unicode.IsSpace(r) || unicode.IsPunct(r) || unicode.IsSymbol(r) {
			if !prevSpace && !prevCJK {
				b.WriteByte(' ')
			}
			prevSpace = true
			prevTechBase = false
			continue
		}
		isCJK := unicode.Is(unicode.Han, r) ||
			unicode.Is(unicode.Hiragana, r) ||
			unicode.Is(unicode.Katakana, r) ||
			unicode.Is(unicode.Hangul, r)
		if isCJK && prevSpace && b.Len() > 0 {
			cur := b.String()
			if strings.HasSuffix(cur, " ") {
				b.Reset()
				b.WriteString(strings.TrimSuffix(cur, " "))
			}
		}
		b.WriteRune(r)
		prevSpace = false
		prevCJK = isCJK
		prevTechBase = IsASCIIAlnum(r)
	}
	return strings.TrimSpace(SpaceRunRe.ReplaceAllString(b.String(), " "))
}

func TestASCIIByteAndPairParity(t *testing.T) {
	// All 128 ASCII singletons.
	for b := range 128 {
		s := string([]byte{byte(b)})
		if got, want := FoldFullwidth(s), foldFullwidthRef(s); got != want {
			t.Fatalf("FoldFullwidth(%q) = %q, want %q", s, got, want)
		}
		if got, want := FoldTradToSimp(s), foldTradToSimpRef(s); got != want {
			t.Fatalf("FoldTradToSimp(%q) = %q, want %q", s, got, want)
		}
		if got, want := CollapseMatchRunes(s), collapseMatchRunesRef(s); got != want {
			t.Fatalf("CollapseMatchRunes(%q) = %q, want %q", s, got, want)
		}
	}

	// All 16,384 ASCII byte pairs.
	buf := make([]byte, 2)
	for a := range 128 {
		buf[0] = byte(a)
		for b := range 128 {
			buf[1] = byte(b)
			s := string(buf)
			if got, want := FoldFullwidth(s), foldFullwidthRef(s); got != want {
				t.Fatalf("FoldFullwidth(%q) = %q, want %q", s, got, want)
			}
			if got, want := CollapseMatchRunes(s), collapseMatchRunesRef(s); got != want {
				t.Fatalf("CollapseMatchRunes(%q) = %q, want %q", s, got, want)
			}
		}
	}

	// Targeted ASCII triples involving spaces, casing, '+', '#', digits, punctuation.
	interesting := []byte{'a', 'A', 'z', 'Z', '0', ' ', '\t', '+', '#', '-', '.', '_', '!', '\x01', '\x7f'}
	tri := make([]byte, 3)
	for _, a := range interesting {
		tri[0] = a
		for _, b := range interesting {
			tri[1] = b
			for _, c := range interesting {
				tri[2] = c
				s := string(tri)
				if got, want := FoldFullwidth(s), foldFullwidthRef(s); got != want {
					t.Fatalf("FoldFullwidth(%q) = %q, want %q", s, got, want)
				}
				if got, want := CollapseMatchRunes(s), collapseMatchRunesRef(s); got != want {
					t.Fatalf("CollapseMatchRunes(%q) = %q, want %q", s, got, want)
				}
			}
		}
	}
}

func TestMixedUnicodeAndEdgeCaseParity(t *testing.T) {
	cases := []string{
		"",
		" ",
		"   ---   ",
		"\u3000\u00A0\u200B\uFEFF",
		"\u200B  Dune  \uFEFF",
		"Ｄｕｎｅ　Ｖｏｌ．１",
		"ﬁﬂﬃﬄﬅﬆ ⅠⅡⅢⅣ ⅹⅺⅻ ²³¹⁰",
		"《詭秘之主》",
		"《三体》",
		"三体 世界",
		"三体 - 世界",
		"foo 世界",
		"世界 foo",
		"世界 - bar",
		"foo 世界 bar",
		"foo 世界-bar",
		"foo 世界 bar baz",
		"C++",
		"C++ 语言",
		"C++语言",
		"C# Guide",
		"A + B",
		"foo  -  bar",
		"foo\tbar\nbaz",
		"日本語 カタカナ ひらがな 한국어",
		"ÀÈÌÒÙ ΣΤΡ ИВАН",
		"\u0130stanbul", // U+0130 Latin Capital I With Dot Above
		"\u212Aelvin",   // Kelvin sign U+212A
		string([]byte{'a', 0xff, ' ', 0xfe}) + "世",
		strings.Repeat("三体 世界 ", 64),
		strings.Repeat("Dune (Vol. 1): Study Guide - ", 32),
	}

	// Add 2,500 randomized mixed CJK/ASCII/compat/punctuation strings for parity.
	fragments := []string{
		"a", "B", "z", "0", " ", "  ", "\t", "-", ".", "_", ":", "/", "+", "#",
		"《", "》", "（", "）", "(", ")", "世", "界", "體", "詭", "主", "の", "カ", "한",
		"\u3000", "\u00A0", "\u200B", "\uFEFF", "Ａ", "ｂ", "ﬁ", "Ⅲ", "²", "Σ",
	}
	rng := rand.New(rand.NewPCG(20261208, 1))
	for range 2500 {
		n := 1 + rng.IntN(16)
		var b strings.Builder
		for range n {
			b.WriteString(fragments[rng.IntN(len(fragments))])
		}
		cases = append(cases, b.String())
	}

	for i, s := range cases {
		if got, want := FoldFullwidth(s), foldFullwidthRef(s); got != want {
			t.Fatalf("case %d FoldFullwidth(%q) = %q, want %q", i, s, got, want)
		}
		if got, want := FoldTradToSimp(s), foldTradToSimpRef(s); got != want {
			t.Fatalf("case %d FoldTradToSimp(%q) = %q, want %q", i, s, got, want)
		}
		if got, want := CollapseMatchRunes(s), collapseMatchRunesRef(s); got != want {
			t.Fatalf("case %d CollapseMatchRunes(%q) = %q, want %q", i, s, got, want)
		}
		if got, want := NormalizeText(s, nil), foldTradToSimpRef(foldFullwidthRef(s)); got != want {
			t.Fatalf("case %d NormalizeText(%q) = %q, want %q", i, s, got, want)
		}
	}
}

func TestTextnormFastPathAllocs(t *testing.T) {
	asciiInputs := []string{
		"Harry Potter and the Chamber of Secrets",
		"dune messiah",
		"c++",
		"c# guide",
	}
	for _, s := range asciiInputs {
		if n := testing.AllocsPerRun(50, func() { _ = FoldFullwidth(s) }); n != 0 {
			t.Fatalf("FoldFullwidth(%q) allocs = %v, want 0", s, n)
		}
		if n := testing.AllocsPerRun(50, func() { _ = FoldTradToSimp(s) }); n != 0 {
			t.Fatalf("FoldTradToSimp(%q) allocs = %v, want 0", s, n)
		}
	}
	for _, s := range []string{"harry potter", "dune", "c++", "c# guide"} {
		if n := testing.AllocsPerRun(50, func() { _ = CollapseMatchRunes(s) }); n != 0 {
			t.Fatalf("CollapseMatchRunes(%q) allocs = %v, want 0", s, n)
		}
	}
	for _, s := range []string{"三体", "《诡秘之主》", "刘慈欣"} {
		if n := testing.AllocsPerRun(50, func() { _ = FoldFullwidth(s) }); n != 0 {
			t.Fatalf("FoldFullwidth(%q) allocs = %v, want 0", s, n)
		}
		if n := testing.AllocsPerRun(50, func() { _ = FoldTradToSimp(s) }); n != 0 {
			t.Fatalf("FoldTradToSimp(%q) allocs = %v, want 0", s, n)
		}
	}

	// Verify CollapseMatchRunes stays bounded in allocations regardless of repeated CJK/space transitions.
	longMixed := strings.Repeat("foo 世界 ", 400)
	if allocs := testing.AllocsPerRun(20, func() { _ = CollapseMatchRunes(longMixed) }); allocs > 2 {
		t.Fatalf("CollapseMatchRunes(longMixed) allocs = %v, want <= 2 (O(N) single pass)", allocs)
	}
	if NormalizerVersion == "" {
		t.Fatal("NormalizerVersion must be non-empty")
	}
}

func BenchmarkCollapseMatchRunes(b *testing.B) {
	samples := []struct {
		name string
		in   string
	}{
		{name: "ascii_clean", in: "harry potter and the sorcerer stone"},
		{name: "ascii_punct", in: "Harry Potter: And the Sorcerer's Stone (Vol. 1)!"},
		{name: "cjk_short", in: "三体 第2部：黑暗森林"},
		{name: "cjk_long_mixed", in: strings.Repeat("Three Body 三体 - World 世界 ", 64)},
	}
	for _, sc := range samples {
		b.Run(sc.name, func(b *testing.B) {
			b.ReportAllocs()
			for range b.N {
				_ = CollapseMatchRunes(sc.in)
			}
		})
	}
}

func BenchmarkFoldFastPaths(b *testing.B) {
	b.Run("ascii_fullwidth_trad", func(b *testing.B) {
		b.ReportAllocs()
		const s = "Dune Messiah"
		for range b.N {
			_ = NormalizeText(s, nil)
		}
	})
	b.Run("simp_cjk_text", func(b *testing.B) {
		b.ReportAllocs()
		const s = "球状闪电"
		for range b.N {
			_ = NormalizeText(s, nil)
		}
	})
	b.Run("trad_cjk_text", func(b *testing.B) {
		b.ReportAllocs()
		const s = "《詭秘之主》（修訂版）"
		for range b.N {
			_ = NormalizeText(s, nil)
		}
	})
}

func Example_normalizerVersion() {
	fmt.Println(NormalizerVersion != "")
	// Output: true
}
