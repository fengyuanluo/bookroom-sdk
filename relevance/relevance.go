// Package relevance provides CJK + Latin book title/author normalization,
// placeholder hygiene scrubbing, and deterministic relevance scoring and ranking.
package relevance

import (
	"regexp"
	"slices"
	"sort"
	"strings"
	"unicode"
	"unicode/utf8"
)

var (
	bracketBlockRe      = regexp.MustCompile(`[【\[（(]([^】\]）)]*)[】\]）)]`)
	cjkVolRe            = regexp.MustCompile(`第\s*[0-9一二三四五六七八九十百千万两]+\s*[部卷册集回季]`)
	enVolRe             = regexp.MustCompile(`(?i)\b(?:vol\.?|volume|book|part|pt\.?)\s*([0-9]+|[ivxlcdm]+)\b`)
	editionTailRe       = regexp.MustCompile(`(?i)(?:精校版?|校对版?|全本|完结版?|完本|未删节版?|实体版?|出版版?|珍藏版?|典藏版?|插图版?|修订版?|文字版?|排版版?|手打版?|合集|epub|txt|pdf|mobi|azw3?)$`)
	authorLabelPrefixRe = regexp.MustCompile(`(?i)^(?:作\s*者|author)\s*[:：]\s*`)
	authorTagRe         = regexp.MustCompile(`^[【\[（(][^】\]）)]{1,8}[】\]）)]\s*`)
	authorRoleRe        = regexp.MustCompile(`\s*(?:著|编著|编|译|整理|绘|原著)$`)
	multiSepRe          = regexp.MustCompile(`[;；、&/]+`)
	spaceRunRe          = regexp.MustCompile(`\s+`)

	bookMarkReplacer = strings.NewReplacer(
		"《", " ", "》", " ",
		"〈", " ", "〉", " ",
		"「", " ", "」", " ",
		"『", " ", "』", " ",
	)
)

// Candidate captures the metadata fields evaluated by Score and Rank.
type Candidate struct {
	Title          string
	Authors        []string
	Description    string
	Tier           string
	Cached         bool
	HasCover       bool
	AlternateCount int
}

type config struct {
	normalizer func(string) string
}

// Option configures normalization or scoring behavior.
type Option func(*config)

// WithNormalizer injects a custom text normalizer (for example, an OpenCC
// Traditional-to-Simplified converter) applied after built-in fullwidth folding.
func WithNormalizer(fn func(string) string) Option {
	return func(c *config) {
		c.normalizer = fn
	}
}

// Scorer holds reusable options for normalization, scrubbing, and scoring.
type Scorer struct {
	cfg config
}

// New creates a Scorer with the given options.
func New(opts ...Option) *Scorer {
	var cfg config
	for _, opt := range opts {
		if opt != nil {
			opt(&cfg)
		}
	}
	return &Scorer{cfg: cfg}
}

var defaultScorer = &Scorer{}

// foldFullwidth converts Unicode fullwidth ASCII variants and ideographic space to halfwidth
// and trims surrounding whitespace, without changing letter case.
func foldFullwidth(s string) string {
	if s == "" {
		return ""
	}
	var b strings.Builder
	b.Grow(len(s))
	for _, r := range s {
		switch {
		case r == '\u3000' || r == '\u00A0':
			b.WriteByte(' ')
		case r == '\u200B' || r == '\uFEFF':
			continue
		case r >= '\uFF01' && r <= '\uFF5E':
			b.WriteRune(r - 0xFEE0)
		default:
			b.WriteRune(r)
		}
	}
	return strings.TrimSpace(b.String())
}

func (s *Scorer) normalizeText(raw string) string {
	folded := foldFullwidth(raw)
	if folded == "" {
		return ""
	}
	if s != nil && s.cfg.normalizer != nil {
		converted := s.cfg.normalizer(folded)
		return foldFullwidth(converted)
	}
	return folded
}

func (s *Scorer) isJunkPlaceholder(raw string) bool {
	t := strings.ToLower(s.normalizeText(raw))
	switch t {
	case "",
		"未知", "未知作者", "佚名", "匿名", "无名", "無名", "网络作者", "網路作者",
		"暂无", "暫無", "暂无简介", "暫無簡介", "暂无介绍", "暫無介紹",
		"无", "無", "无简介", "無簡介",
		"n/a", "na", "null", "none", "nil", "unknown", "unknown author",
		"anonymous", "anon", "-", "--", "---":
		return true
	default:
		return false
	}
}

func (s *Scorer) scrubPlaceholder(raw string) string {
	t := foldFullwidth(raw)
	if s.isJunkPlaceholder(t) {
		return ""
	}
	return t
}

func (s *Scorer) scrubList(items []string) []string {
	if len(items) == 0 {
		return nil
	}
	seen := make(map[string]struct{}, len(items))
	out := make([]string, 0, len(items))
	for _, item := range items {
		clean := s.scrubPlaceholder(item)
		if clean == "" {
			continue
		}
		if _, ok := seen[clean]; ok {
			continue
		}
		seen[clean] = struct{}{}
		out = append(out, clean)
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

func (s *Scorer) scrubAuthorList(authors []string) []string {
	if len(authors) == 0 {
		return nil
	}
	out := make([]string, 0, len(authors))
	seen := make(map[string]struct{}, len(authors))
	for _, raw := range authors {
		trimmedRaw := strings.TrimSpace(raw)
		if s.isJunkPlaceholder(trimmedRaw) || strings.ContainsAny(trimmedRaw, "\r\n") || utf8.RuneCountInString(trimmedRaw) > 60 {
			continue
		}
		for _, seg := range multiSepRe.Split(trimmedRaw, -1) {
			step1 := s.scrubPlaceholder(seg)
			clean := s.scrubPlaceholder(authorLabelPrefixRe.ReplaceAllString(step1, ""))
			if clean == "" || utf8.RuneCountInString(clean) > 30 {
				continue
			}
			key := strings.ToLower(clean)
			if _, ok := seen[key]; ok {
				continue
			}
			seen[key] = struct{}{}
			out = append(out, clean)
		}
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

func (s *Scorer) normalizeTitleForMatch(title string) string {
	simp := s.normalizeText(title)
	if simp == "" {
		return ""
	}
	stripped := bookMarkReplacer.Replace(simp)

	withoutBrackets := bracketBlockRe.ReplaceAllStringFunc(stripped, func(block string) string {
		var inner string
		runes := []rune(block)
		if len(runes) >= 2 {
			inner = strings.TrimSpace(string(runes[1 : len(runes)-1]))
		}
		if inner == "" {
			return " "
		}
		if cjkVolRe.MatchString(inner) || enVolRe.MatchString(inner) || inner == "上" || inner == "中" || inner == "下" {
			return " " + inner + " "
		}
		return " "
	})

	candidate := strings.TrimSpace(withoutBrackets)
	if candidate == "" {
		candidate = strings.TrimSpace(bracketBlockRe.ReplaceAllString(stripped, " $1 "))
	}

	for range 2 {
		trimmed := strings.TrimSpace(editionTailRe.ReplaceAllString(candidate, ""))
		trimmed = strings.TrimRight(trimmed, "-_.:· ")
		if trimmed == "" || trimmed == candidate {
			break
		}
		candidate = trimmed
	}

	return collapseMatchRunes(candidate)
}

func (s *Scorer) normalizeAuthorForMatch(authors []string) string {
	if len(authors) == 0 {
		return ""
	}
	var parts []string
	for _, raw := range authors {
		if s.isJunkPlaceholder(raw) {
			continue
		}
		for _, seg := range multiSepRe.Split(raw, -1) {
			simp := s.normalizeText(seg)
			simp = authorTagRe.ReplaceAllString(simp, "")
			simp = authorRoleRe.ReplaceAllString(simp, "")
			simp = strings.TrimSpace(simp)
			if s.isJunkPlaceholder(simp) {
				continue
			}
			normed := collapseMatchRunes(simp)
			if normed != "" && !slices.Contains(parts, normed) {
				parts = append(parts, normed)
			}
		}
	}
	if len(parts) == 0 {
		return ""
	}
	slices.Sort(parts)
	return strings.Join(parts, "|")
}

func (s *Scorer) score(rawQuery string, c Candidate) float64 {
	if strings.TrimSpace(rawQuery) == "" {
		return 0
	}
	normQuery := s.normalizeTitleForMatch(rawQuery)
	compactQuery := compactMatchForm(normQuery)
	if normQuery == "" && compactQuery == "" {
		return 0
	}

	normQueryAuthor := s.normalizeAuthorForMatch([]string{rawQuery})
	compactQueryAuthor := compactMatchForm(normQueryAuthor)

	normTitle := s.normalizeTitleForMatch(c.Title)
	compactTitle := compactMatchForm(normTitle)

	normAuthorsJoined := s.normalizeAuthorForMatch(c.Authors)
	var normAuthors, compactAuthors []string
	if normAuthorsJoined != "" {
		normAuthors = strings.Split(normAuthorsJoined, "|")
		compactAuthors = make([]string, len(normAuthors))
		for i, a := range normAuthors {
			compactAuthors[i] = compactMatchForm(a)
		}
	}
	compactAuthorsJoined := compactMatchForm(strings.ReplaceAll(normAuthorsJoined, "|", " "))

	tokens := s.splitQueryTokens(rawQuery)

	var titleScore float64
	switch {
	case (normTitle != "" && normQuery != "" && normTitle == normQuery) ||
		(compactTitle != "" && compactQuery != "" && compactTitle == compactQuery):
		titleScore = 1000
	case normQuery != "" && strings.HasPrefix(normTitle, normQuery):
		extra := max(0, utf8.RuneCountInString(normTitle)-utf8.RuneCountInString(normQuery))
		titleScore = 700 - float64(min(120, extra*3))
	case compactQuery != "" && strings.HasPrefix(compactTitle, compactQuery):
		extra := max(0, utf8.RuneCountInString(compactTitle)-utf8.RuneCountInString(compactQuery))
		titleScore = 700 - float64(min(120, extra*3))
	case normQuery != "" && strings.Contains(normTitle, normQuery):
		extra := max(0, utf8.RuneCountInString(normTitle)-utf8.RuneCountInString(normQuery))
		titleScore = 500 - float64(min(120, extra*2))
	case compactQuery != "" && strings.Contains(compactTitle, compactQuery):
		extra := max(0, utf8.RuneCountInString(compactTitle)-utf8.RuneCountInString(compactQuery))
		titleScore = 500 - float64(min(120, extra*2))
	case len(tokens) > 1:
		inTitle := 0
		inCombined := 0
		for _, tok := range tokens {
			if tok == "" {
				continue
			}
			if strings.Contains(compactTitle, tok) || strings.Contains(normTitle, tok) {
				inTitle++
				inCombined++
				continue
			}
			if strings.Contains(compactAuthorsJoined, tok) || strings.Contains(normAuthorsJoined, tok) {
				inCombined++
			}
		}
		if inTitle == len(tokens) {
			titleScore = 420
		} else if inCombined == len(tokens) {
			titleScore = 340
		} else if inCombined > 0 {
			titleScore = 220 * float64(inCombined) / float64(len(tokens))
		}
	}

	var authorScore float64
	for i, a := range normAuthors {
		ca := compactAuthors[i]
		if (normQuery != "" && a == normQuery) ||
			(compactQuery != "" && ca == compactQuery) ||
			(normQueryAuthor != "" && a == normQueryAuthor) ||
			(compactQueryAuthor != "" && ca == compactQueryAuthor) {
			authorScore = 850
			break
		}
		if (normQuery != "" && strings.Contains(a, normQuery)) ||
			(compactQuery != "" && strings.Contains(ca, compactQuery)) ||
			(normQueryAuthor != "" && strings.Contains(a, normQueryAuthor)) {
			authorScore = 300
		}
	}

	var descScore float64
	if c.Description != "" {
		normDesc := collapseMatchRunes(s.normalizeText(c.Description))
		compactDesc := compactMatchForm(normDesc)
		if (normQuery != "" && strings.Contains(normDesc, normQuery)) ||
			(compactQuery != "" && strings.Contains(compactDesc, compactQuery)) {
			descScore = 50
		}
	}

	primaryMatch := max(titleScore, authorScore)
	if titleScore > 0 && authorScore > 0 && len(normAuthors) <= 4 {
		primaryMatch += 40
	}

	var noisePenalty float64
	rawTitleRunes := utf8.RuneCountInString(strings.TrimSpace(c.Title))
	normTitleRunes := utf8.RuneCountInString(normTitle)
	if strings.ContainsAny(c.Title, "\r\n") || rawTitleRunes > 60 {
		noisePenalty += 400
	} else if extraNoise := rawTitleRunes - normTitleRunes; extraNoise > 12 {
		noisePenalty += float64(min(120, (extraNoise-12)*3))
	}

	return primaryMatch + descScore + s.consensusAndQualityBonus(c) - noisePenalty
}

func (s *Scorer) consensusAndQualityBonus(c Candidate) float64 {
	bonus := float64(min(90, c.AlternateCount*15))
	tier := strings.ToLower(strings.TrimSpace(c.Tier))
	switch {
	case tier == "cached" || c.Cached:
		bonus += 30
	case tier == "file":
		bonus += 20
	}
	if c.HasCover {
		bonus += 10
	}
	if len(s.scrubAuthorList(c.Authors)) > 0 {
		bonus += 8
	}
	return bonus
}

func (s *Scorer) splitQueryTokens(rawQuery string) []string {
	simp := s.normalizeText(rawQuery)
	if simp == "" {
		return nil
	}
	parts := strings.FieldsFunc(simp, func(r rune) bool {
		return unicode.IsSpace(r) || unicode.IsPunct(r) || unicode.IsSymbol(r)
	})
	if len(parts) == 0 {
		return nil
	}
	out := make([]string, 0, len(parts))
	for _, p := range parts {
		tok := compactMatchForm(collapseMatchRunes(p))
		if tok != "" && !slices.Contains(out, tok) {
			out = append(out, tok)
		}
	}
	return out
}

func compactMatchForm(s string) string {
	if s == "" {
		return ""
	}
	var b strings.Builder
	b.Grow(len(s))
	for _, r := range s {
		if unicode.IsSpace(r) {
			continue
		}
		b.WriteRune(r)
	}
	return b.String()
}

func collapseMatchRunes(s string) string {
	var b strings.Builder
	b.Grow(len(s))
	prevSpace := true
	prevCJK := false
	for _, r := range strings.ToLower(s) {
		if unicode.IsSpace(r) || unicode.IsPunct(r) || unicode.IsSymbol(r) {
			if !prevSpace && !prevCJK {
				b.WriteByte(' ')
			}
			prevSpace = true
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
	}
	return strings.TrimSpace(spaceRunRe.ReplaceAllString(b.String(), " "))
}

// ScrubPlaceholder trims and normalizes s, returning "" if s is a common scraper placeholder.
func ScrubPlaceholder(s string) string {
	return defaultScorer.scrubPlaceholder(s)
}

// ScrubList trims, deduplicates, and removes placeholder strings from items.
func ScrubList(items []string) []string {
	return defaultScorer.scrubList(items)
}

// ScrubAuthorList removes junk placeholders, splits multi-author separators, strips
// "作者:" prefixes, and deduplicates authors for display.
func ScrubAuthorList(authors []string) []string {
	return defaultScorer.scrubAuthorList(authors)
}

// NormalizeTitleForMatch strips book marks, bracketed edition tags (preserving volume markers),
// and punctuation/whitespace for cross-engine grouping and relevance matching.
func NormalizeTitleForMatch(title string) string {
	return defaultScorer.normalizeTitleForMatch(title)
}

// NormalizeAuthorForMatch strips nationality/role tags and junk placeholders and returns a
// canonical sorted multi-author match key separated by '|'.
func NormalizeAuthorForMatch(authors []string) string {
	return defaultScorer.normalizeAuthorForMatch(authors)
}

// Score computes a deterministic CJK + Latin relevance score for c against rawQuery.
func Score(rawQuery string, c Candidate, opts ...Option) float64 {
	if len(opts) == 0 {
		return defaultScorer.score(rawQuery, c)
	}
	return New(opts...).score(rawQuery, c)
}

// Rank scores and stably sorts a cloned copy of items in descending relevance order.
func Rank[T any](rawQuery string, items []T, extract func(T) Candidate, opts ...Option) []T {
	out := slices.Clone(items)
	if len(out) == 0 || strings.TrimSpace(rawQuery) == "" || extract == nil {
		return out
	}
	sc := defaultScorer
	if len(opts) > 0 {
		sc = New(opts...)
	}
	type scoredItem struct {
		item  T
		score float64
	}
	scored := make([]scoredItem, len(out))
	for i, it := range out {
		scored[i] = scoredItem{
			item:  it,
			score: sc.score(rawQuery, extract(it)),
		}
	}
	sort.SliceStable(scored, func(i, j int) bool {
		return scored[i].score > scored[j].score
	})
	for i := range scored {
		out[i] = scored[i].item
	}
	return out
}

// ScrubPlaceholder runs ScrubPlaceholder using this Scorer's configured normalizer.
func (s *Scorer) ScrubPlaceholder(raw string) string {
	return s.scrubPlaceholder(raw)
}

// ScrubList runs ScrubList using this Scorer's configured normalizer.
func (s *Scorer) ScrubList(items []string) []string {
	return s.scrubList(items)
}

// ScrubAuthorList runs ScrubAuthorList using this Scorer's configured normalizer.
func (s *Scorer) ScrubAuthorList(authors []string) []string {
	return s.scrubAuthorList(authors)
}

// NormalizeTitleForMatch runs NormalizeTitleForMatch using this Scorer's configured normalizer.
func (s *Scorer) NormalizeTitleForMatch(title string) string {
	return s.normalizeTitleForMatch(title)
}

// NormalizeAuthorForMatch runs NormalizeAuthorForMatch using this Scorer's configured normalizer.
func (s *Scorer) NormalizeAuthorForMatch(authors []string) string {
	return s.normalizeAuthorForMatch(authors)
}

// Score runs Score using this Scorer's configured normalizer.
func (s *Scorer) Score(rawQuery string, c Candidate) float64 {
	return s.score(rawQuery, c)
}
