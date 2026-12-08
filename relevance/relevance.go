// Package relevance provides CJK + Latin book title/author normalization,
// built-in Traditional-to-Simplified Chinese folding, placeholder hygiene scrubbing,
// distinct-source consensus calculation, and deterministic relevance scoring and ranking.
package relevance

import (
	"cmp"
	"regexp"
	"slices"
	"sort"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/fengyuanluo/bookroom-sdk/internal/textnorm"
)

var (
	asciiDerivativeRe   = regexp.MustCompile(`(?i)(?:^|[^a-z0-9])(?:fanfics?|fan[\s_-]*fiction|summary|summaries|study[\s_-]+guides?|companion|analysis|reviews?|workbooks?)(?:$|[^a-z0-9])`)
	derivativeTailSetRe = regexp.MustCompile(`^(?:[集篇版册冊卷部0-9\s\-_.:·)）\]】》]*)$`)

	unconditionalCJKDerivatives = []string{
		"同人",
		"剧透", "劇透",
		"番外合集",
		"资料集", "資料集",
		"设定集", "設定集",
		"读书笔记", "讀書筆記",
	}

	contextualCJKDerivatives = []string{
		"解读", "解讀",
		"解析",
		"攻略",
		"导读", "導讀",
		"书评", "書評",
	}
)

// MatchBucket classifies how strongly a candidate matched the search query.
type MatchBucket int

const (
	// BucketNone indicates zero match (score <= 0, no quality/consensus bonuses).
	BucketNone MatchBucket = 0
	// BucketMetadata indicates a description/metadata-only match.
	BucketMetadata MatchBucket = 1
	// BucketContains indicates a title-contains, author-contains, or tag match.
	BucketContains MatchBucket = 2
	// BucketStrong indicates a title prefix, multi-token all-in-title, or strong title+author match.
	BucketStrong MatchBucket = 3
	// BucketExact indicates an exact normalized title, exact ISBN, exact normalized author,
	// or exact title+author split.
	BucketExact MatchBucket = 4
)

// String returns a human-readable MatchBucket name.
func (b MatchBucket) String() string {
	switch b {
	case BucketExact:
		return "exact"
	case BucketStrong:
		return "strong"
	case BucketContains:
		return "contains"
	case BucketMetadata:
		return "metadata"
	default:
		return "none"
	}
}

// ScoreBreakdown captures the match bucket, component scores, penalties, and final score.
type ScoreBreakdown struct {
	Bucket            MatchBucket
	Score             float64
	TitleScore        float64
	AuthorScore       float64
	TagScore          float64
	DescriptionScore  float64
	QualityBonus      float64
	NoisePenalty      float64
	DerivativePenalty float64
	IsDerivative      bool
	PrecisionMatch    bool
}

// Candidate captures the metadata fields evaluated by Score, ScoreDetail, and Rank.
type Candidate struct {
	Title           string
	Authors         []string
	ISBN            string
	Description     string
	Tags            []string
	Tier            string
	Cached          bool
	HasCover        bool
	AlternateCount  int
	UniqueProviders int
	TieBreakKey     string
}

type config struct {
	normalizer        func(string) string
	derivativeMarkers []string
	hasCustomMarkers  bool
}

// Option configures normalization or scoring behavior.
type Option func(*config)

// WithNormalizer injects a custom text normalizer (for example, an OpenCC
// Traditional-to-Simplified converter) applied after built-in fullwidth and
// Traditional-to-Simplified character folding.
func WithNormalizer(fn func(string) string) Option {
	return func(c *config) {
		c.normalizer = fn
	}
}

// WithDerivativeMarkers overrides the default CJK contextual derivative marker list.
func WithDerivativeMarkers(markers []string) Option {
	return func(c *config) {
		c.derivativeMarkers = slices.Clone(markers)
		c.hasCustomMarkers = true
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

// Consensus computes the canonical distinct provider count from a slice of source/provider
// identifiers (trimmed, case-insensitive, ignoring empty entries).
func Consensus(providers []string) int {
	if len(providers) == 0 {
		return 0
	}
	seen := make(map[string]struct{}, len(providers))
	for _, p := range providers {
		norm := strings.ToLower(strings.TrimSpace(p))
		if norm == "" {
			continue
		}
		seen[norm] = struct{}{}
	}
	return len(seen)
}

// ConsensusBonus computes the canonical consensus bonus (`min(120, max(0, uniqueProviders-1)*20)`).
func ConsensusBonus(uniqueProviders int) float64 {
	if uniqueProviders <= 1 {
		return 0
	}
	return float64(min(120, (uniqueProviders-1)*20))
}

func (s *Scorer) normalizeText(raw string) string {
	var custom func(string) string
	if s != nil {
		custom = s.cfg.normalizer
	}
	return textnorm.NormalizeText(raw, custom)
}

func (s *Scorer) isJunkPlaceholder(raw string) bool {
	var custom func(string) string
	if s != nil {
		custom = s.cfg.normalizer
	}
	return textnorm.IsJunkPlaceholder(raw, custom)
}

func (s *Scorer) scrubPlaceholder(raw string) string {
	t := textnorm.FoldFullwidth(raw)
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
		for _, seg := range textnorm.MultiSepRe.Split(trimmedRaw, -1) {
			step1 := s.scrubPlaceholder(seg)
			clean := s.scrubPlaceholder(textnorm.AuthorLabelPrefixRe.ReplaceAllString(step1, ""))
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
	var custom func(string) string
	if s != nil {
		custom = s.cfg.normalizer
	}
	return textnorm.NormalizeTitleForMatch(title, custom)
}

func (s *Scorer) normalizeAuthorForMatch(authors []string) string {
	var custom func(string) string
	if s != nil {
		custom = s.cfg.normalizer
	}
	return textnorm.NormalizeAuthorForMatch(authors, custom)
}

func (s *Scorer) hasDerivativeMarker(title string) bool {
	norm := s.normalizeText(title)
	if norm == "" {
		return false
	}
	if s != nil && s.cfg.hasCustomMarkers {
		for _, marker := range s.cfg.derivativeMarkers {
			if marker != "" && hasContextualMarker(norm, s.normalizeText(marker)) {
				return true
			}
		}
		return asciiDerivativeRe.MatchString(norm)
	}
	for _, marker := range unconditionalCJKDerivatives {
		if strings.Contains(norm, marker) {
			return true
		}
	}
	for _, marker := range contextualCJKDerivatives {
		if hasContextualMarker(norm, marker) {
			return true
		}
	}
	return asciiDerivativeRe.MatchString(norm)
}

func hasContextualMarker(normTitle, marker string) bool {
	if marker == "" || !strings.Contains(normTitle, marker) {
		return false
	}
	// Strip book title marks (《》, 〈〉, 「」, 『』) so 《解析几何》 is not treated as punctuation-delimited.
	cleaned := strings.TrimSpace(textnorm.BookMarkReplacer.Replace(normTitle))
	if cleaned == "" || !strings.Contains(cleaned, marker) {
		return false
	}
	// 1. Inside brackets: e.g. 三体（解析） or [导读]
	for _, m := range textnorm.BracketBlockRe.FindAllStringSubmatch(cleaned, -1) {
		if len(m) > 1 && strings.Contains(m[1], marker) {
			return true
		}
	}
	// 2. Inside a subtitle after `:`, `：`, `—`, `–`, ` - `, `·`, or whitespace.
	if _, sub, ok := textnorm.SplitSubtitle(cleaned, nil); ok && strings.Contains(sub, marker) {
		return true
	}
	// 3. Suffix position (end of title, or followed only by collection/edition/volume suffixes),
	//    or preceded by whitespace/delimiter punctuation (e.g. "Book Review: Dune", "三体 导读").
	start := 0
	for {
		idx := strings.Index(cleaned[start:], marker)
		if idx < 0 {
			break
		}
		pos := start + idx
		after := cleaned[pos+len(marker):]
		if derivativeTailSetRe.MatchString(after) {
			return true
		}
		if pos > 0 {
			prevRune, _ := utf8.DecodeLastRuneInString(cleaned[:pos])
			if unicode.IsSpace(prevRune) || prevRune == ':' || prevRune == '：' || prevRune == '-' || prevRune == '—' || prevRune == '–' || prevRune == '·' || prevRune == '/' {
				return true
			}
		}
		start = pos + len(marker)
	}
	return false
}

func (s *Scorer) normalizeTagsForMatch(tags []string) (normTags, compactTags []string) {
	cleaned := s.scrubList(tags)
	if len(cleaned) == 0 {
		return nil, nil
	}
	normTags = make([]string, 0, len(cleaned))
	compactTags = make([]string, 0, len(cleaned))
	for _, raw := range cleaned {
		nt := textnorm.CollapseMatchRunes(s.normalizeText(raw))
		if nt == "" {
			continue
		}
		ct := compactMatchForm(nt)
		if slices.Contains(normTags, nt) {
			continue
		}
		normTags = append(normTags, nt)
		compactTags = append(compactTags, ct)
	}
	return normTags, compactTags
}

func containsTagQuery(normTag, compactTag, normQuery, compactQuery string) bool {
	if isASCIIWord(compactQuery) && len(compactQuery) <= 2 {
		return containsBoundedASCIIToken(normTag, compactQuery)
	}
	return (normQuery != "" && strings.Contains(normTag, normQuery)) ||
		(compactQuery != "" && strings.Contains(compactTag, compactQuery))
}

func isTokenBoundaryTitleAuthorSplit(tokens []string, compactTitle string, compactAuthors []string) bool {
	if len(tokens) < 2 || compactTitle == "" || len(compactAuthors) == 0 {
		return false
	}
	for k := 1; k < len(tokens); k++ {
		left := strings.Join(tokens[:k], "")
		right := strings.Join(tokens[k:], "")
		if left == "" || right == "" {
			continue
		}
		for _, ca := range compactAuthors {
			if ca == "" {
				continue
			}
			if (left == compactTitle && right == ca) || (left == ca && right == compactTitle) {
				return true
			}
		}
	}
	return false
}

func hasBoundedPrefix(haystack, prefix string) bool {
	if haystack == "" || prefix == "" || !strings.HasPrefix(haystack, prefix) {
		return false
	}
	if isASCIIWord(prefix) && len(prefix) <= 2 && len(haystack) > len(prefix) {
		return !isASCIITokenByte(haystack[len(prefix)])
	}
	return true
}

func containsQueryForm(normHaystack, compactHaystack, normQuery, compactQuery string) bool {
	if isASCIIWord(compactQuery) && len(compactQuery) <= 2 {
		return containsBoundedASCIIToken(normHaystack, compactQuery)
	}
	return (normQuery != "" && strings.Contains(normHaystack, normQuery)) ||
		(compactQuery != "" && strings.Contains(compactHaystack, compactQuery))
}

func (s *Scorer) mainTitlePenaltyMetrics(rawTitle string) (normMain, compactMain string, hasSub, hasVol bool) {
	var custom func(string) string
	if s != nil {
		custom = s.cfg.normalizer
	}
	mainRaw, _, hasSub := textnorm.SplitSubtitle(rawTitle, custom)
	hasVol = textnorm.ExtractVolumeMarker(rawTitle, nil, custom) != ""

	mainClean := mainRaw
	if hasVol {
		mainClean = textnorm.CJKVolRe.ReplaceAllString(mainClean, " ")
		mainClean = textnorm.EnVolRe.ReplaceAllString(mainClean, " ")
		mainClean = textnorm.SplitPartRe.ReplaceAllString(mainClean, " ")
	}
	normMain = s.normalizeTitleForMatch(mainClean)
	compactMain = compactMatchForm(normMain)
	return normMain, compactMain, hasSub, hasVol
}

func (s *Scorer) scoreDetail(rawQuery string, c Candidate) ScoreBreakdown {
	isDerivative := s.hasDerivativeMarker(c.Title)
	if strings.TrimSpace(rawQuery) == "" {
		return ScoreBreakdown{Bucket: BucketNone, IsDerivative: isDerivative}
	}
	normQuery := s.normalizeTitleForMatch(rawQuery)
	compactQuery := compactMatchForm(normQuery)
	if normQuery == "" && compactQuery == "" {
		return ScoreBreakdown{Bucket: BucketNone, IsDerivative: isDerivative}
	}

	var custom func(string) string
	if s != nil {
		custom = s.cfg.normalizer
	}
	qISBN, qIsISBN := textnorm.NormalizeISBN(rawQuery)
	cISBN, cHasISBN := textnorm.NormalizeISBN(c.ISBN)
	isISBNExact := qIsISBN && cHasISBN && qISBN == cISBN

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

	tokens := s.splitQueryTokens(rawQuery)
	queryHasVolume := textnorm.ExtractVolumeMarker(rawQuery, nil, custom) != ""

	isExactTitle := isISBNExact ||
		(normTitle != "" && normQuery != "" && normTitle == normQuery) ||
		(compactTitle != "" && compactQuery != "" && compactTitle == compactQuery)

	var (
		isTitlePrefix               bool
		allTokensInTitle            bool
		isStrongTitleAuthorCombined bool
		isExactTitleAuthorSplit     bool
	)

	normMain, compactMain, hasSub, hasVol := s.mainTitlePenaltyMetrics(c.Title)
	calcPrefixOrContainsPenalty := func(fullNorm string, fullCompact string, useCompact bool) float64 {
		baseTitle := normMain
		if useCompact {
			baseTitle = compactMain
		}
		if baseTitle == "" {
			baseTitle = fullNorm
			if useCompact {
				baseTitle = fullCompact
			}
		}
		qLen := utf8.RuneCountInString(normQuery)
		if useCompact {
			qLen = utf8.RuneCountInString(compactQuery)
		}
		extra := max(0, utf8.RuneCountInString(baseTitle)-qLen)
		pen := float64(min(120, extra*3))
		if hasVol && !queryHasVolume {
			pen += 30
		} else if hasSub {
			pen += 10
		}
		return pen
	}

	var titleScore float64
	switch {
	case isExactTitle:
		titleScore = 1000
	case hasBoundedPrefix(normTitle, normQuery):
		isTitlePrefix = true
		titleScore = 700 - calcPrefixOrContainsPenalty(normTitle, compactTitle, false)
	case !(isASCIIWord(compactQuery) && len(compactQuery) <= 2) && hasBoundedPrefix(compactTitle, compactQuery):
		isTitlePrefix = true
		titleScore = 700 - calcPrefixOrContainsPenalty(normTitle, compactTitle, true)
	case containsQueryForm(normTitle, compactTitle, normQuery, compactQuery):
		base := normMain
		if base == "" {
			base = normTitle
		}
		extra := max(0, utf8.RuneCountInString(base)-utf8.RuneCountInString(normQuery))
		pen := float64(min(120, extra*2))
		if hasVol && !queryHasVolume {
			pen += 20
		} else if hasSub {
			pen += 10
		}
		titleScore = 500 - pen
	case len(tokens) > 1:
		inTitle := 0
		inCombined := 0
		for _, tok := range tokens {
			if tok == "" {
				continue
			}
			if containsToken(normTitle, compactTitle, tok) {
				inTitle++
				inCombined++
				continue
			}
			for i := range normAuthors {
				if containsToken(normAuthors[i], compactAuthors[i], tok) {
					inCombined++
					break
				}
			}
		}
		if inTitle == len(tokens) {
			allTokensInTitle = true
			titleScore = 420
		} else if inTitle > 0 && inCombined == len(tokens) {
			isStrongTitleAuthorCombined = true
			titleScore = 340
		} else if inTitle > 0 {
			titleScore = 220 * float64(inTitle) / float64(len(tokens))
		}
	}

	var (
		authorScore   float64
		isExactAuthor bool
	)
	for i, a := range normAuthors {
		ca := compactAuthors[i]
		if (normQuery != "" && a == normQuery) ||
			(compactQuery != "" && ca == compactQuery) ||
			(normQueryAuthor != "" && a == normQueryAuthor) ||
			(compactQueryAuthor != "" && ca == compactQueryAuthor) {
			authorScore = 850
			isExactAuthor = true
			break
		}
		if containsQueryForm(a, ca, normQuery, compactQuery) ||
			(normQueryAuthor != "" && containsQueryForm(a, ca, normQueryAuthor, compactQueryAuthor)) {
			if authorScore < 300 {
				authorScore = 300
			}
			continue
		}
		// Reverse author substring match (e.g. query "刘慈欣" vs author "慈欣", or query "三体刘慈欣" vs author "刘慈欣").
		if utf8.RuneCountInString(ca) >= 2 {
			matchedReverse := false
			if isASCIIWord(ca) && len(ca) <= 2 {
				matchedReverse = containsBoundedASCIIToken(normQuery, ca) || containsBoundedASCIIToken(normQueryAuthor, ca)
			} else {
				matchedReverse = (normQuery != "" && strings.Contains(normQuery, a)) ||
					(compactQuery != "" && strings.Contains(compactQuery, ca)) ||
					(normQueryAuthor != "" && strings.Contains(normQueryAuthor, a)) ||
					(compactQueryAuthor != "" && strings.Contains(compactQueryAuthor, ca))
			}
			if matchedReverse && authorScore < 200 {
				authorScore = 200
			}
		}
	}
	if authorScore < 300 && len(tokens) > 1 && len(normAuthors) > 0 {
		for _, tok := range tokens {
			if tok == "" {
				continue
			}
			for i, a := range normAuthors {
				ca := compactAuthors[i]
				if a == tok || ca == tok {
					authorScore = 300
					break
				}
				if containsToken(a, ca, tok) && authorScore < 200 {
					authorScore = 200
				}
			}
			if authorScore >= 300 {
				break
			}
		}
	}

	if isTokenBoundaryTitleAuthorSplit(tokens, compactTitle, compactAuthors) {
		isExactTitleAuthorSplit = true
	}

	// Boost multi-token "<title> <author>" matches when the title itself matches a query token exactly.
	if len(tokens) > 1 && isStrongTitleAuthorCombined && authorScore >= 300 &&
		((normTitle != "" && slices.Contains(tokens, normTitle)) || (compactTitle != "" && slices.Contains(tokens, compactTitle))) {
		titleScore = 440
	}

	// Bidirectional spaceless CJK "<title><author>" or "<author><title>" queries (e.g. "三体刘慈欣" or "刘慈欣三体").
	if len(tokens) <= 1 && !isExactTitle && !isExactAuthor &&
		compactTitle != "" && utf8.RuneCountInString(compactTitle) >= 2 {
		if matched, exactConcat := matchBidirectionalSpacelessSplit(compactQuery, compactTitle, compactAuthors); matched {
			if authorScore < 300 {
				authorScore = 300
			}
			if exactConcat {
				isExactTitleAuthorSplit = true
				if titleScore < 440 {
					titleScore = 440
				}
			} else {
				isStrongTitleAuthorCombined = true
				if titleScore < 340 {
					titleScore = 340
				}
			}
		}
	}

	var tagScore float64
	normTags, compactTags := s.normalizeTagsForMatch(c.Tags)
	if len(normTags) > 0 {
		for i, nt := range normTags {
			ct := compactTags[i]
			if (normQuery != "" && nt == normQuery) ||
				(compactQuery != "" && ct == compactQuery) ||
				(normQueryAuthor != "" && nt == normQueryAuthor) {
				tagScore = 240
				break
			}
			if containsTagQuery(nt, ct, normQuery, compactQuery) && tagScore < 160 {
				tagScore = 160
			}
		}
		if tagScore == 0 && len(tokens) > 1 {
			matched := 0
			for _, tok := range tokens {
				if tok == "" {
					continue
				}
				for i, nt := range normTags {
					if containsToken(nt, compactTags[i], tok) {
						matched++
						break
					}
				}
			}
			if matched == len(tokens) {
				tagScore = 180
			} else if matched > 0 {
				tagScore = 120 * float64(matched) / float64(len(tokens))
			}
		}
	}

	var descScore float64
	if cleanDesc := s.scrubPlaceholder(c.Description); cleanDesc != "" {
		normDesc := textnorm.CollapseMatchRunes(s.normalizeText(cleanDesc))
		compactDesc := compactMatchForm(normDesc)
		if containsQueryForm(normDesc, compactDesc, normQuery, compactQuery) {
			descScore = 50
		}
	}

	var bucket MatchBucket
	switch {
	case isExactTitle || isExactAuthor || isExactTitleAuthorSplit:
		bucket = BucketExact
	case isTitlePrefix || allTokensInTitle || isStrongTitleAuthorCombined:
		bucket = BucketStrong
	case titleScore > 0 || authorScore > 0 || tagScore > 0:
		bucket = BucketContains
	case descScore > 0:
		bucket = BucketMetadata
	default:
		return ScoreBreakdown{
			Bucket:       BucketNone,
			IsDerivative: isDerivative,
		}
	}

	queryHasDerivative := s.hasDerivativeMarker(rawQuery)
	var derivativePenalty float64
	if isDerivative && !queryHasDerivative {
		derivativePenalty = 280
		if bucket > BucketContains {
			bucket = BucketContains
		}
		if titleScore > 700 {
			titleScore = 680
		}
	}

	var noisePenalty float64
	rawTitleRunes := utf8.RuneCountInString(strings.TrimSpace(c.Title))
	normTitleRunes := utf8.RuneCountInString(normTitle)
	excessBeyondQuery := max(0, rawTitleRunes-utf8.RuneCountInString(normQuery))
	if strings.ContainsAny(c.Title, "\r\n") || (!isExactTitle && rawTitleRunes > 60 && excessBeyondQuery > 30) {
		noisePenalty += 400
		if bucket > BucketContains {
			bucket = BucketContains
		}
	} else if extraNoise := rawTitleRunes - normTitleRunes; extraNoise > 12 {
		noisePenalty += float64(min(120, (extraNoise-12)*3))
	}

	primaryMatch := max(titleScore, max(authorScore, tagScore))
	if titleScore > 0 && authorScore > 0 && len(normAuthors) <= 4 {
		primaryMatch += 40
	}

	qualityBonus := s.consensusAndQualityBonus(c)
	total := primaryMatch + descScore + qualityBonus - noisePenalty - derivativePenalty

	return ScoreBreakdown{
		Bucket:            bucket,
		Score:             total,
		TitleScore:        titleScore,
		AuthorScore:       authorScore,
		TagScore:          tagScore,
		DescriptionScore:  descScore,
		QualityBonus:      qualityBonus,
		NoisePenalty:      noisePenalty,
		DerivativePenalty: derivativePenalty,
		IsDerivative:      isDerivative,
		PrecisionMatch:    bucket >= BucketContains,
	}
}

func matchBidirectionalSpacelessSplit(compactQuery, compactTitle string, compactAuthors []string) (matched bool, exactConcat bool) {
	if compactQuery == "" || compactTitle == "" || len(compactAuthors) == 0 {
		return false, false
	}
	titleRunes := utf8.RuneCountInString(compactTitle)
	queryRunes := utf8.RuneCountInString(compactQuery)
	if titleRunes < 2 {
		return false, false
	}
	for _, ca := range compactAuthors {
		authorRunes := utf8.RuneCountInString(ca)
		if authorRunes < 2 {
			continue
		}
		if compactQuery == compactTitle+ca || compactQuery == ca+compactTitle {
			return true, true
		}
		if strings.Contains(compactQuery, compactTitle) {
			rest := strings.Replace(compactQuery, compactTitle, "\x00", 1)
			if strings.Contains(rest, ca) {
				return true, queryRunes == titleRunes+authorRunes
			}
		}
		if strings.Contains(compactQuery, ca) {
			rest := strings.Replace(compactQuery, ca, "\x00", 1)
			if strings.Contains(rest, compactTitle) {
				return true, queryRunes == titleRunes+authorRunes
			}
		}
	}
	return false, false
}

func (s *Scorer) score(rawQuery string, c Candidate) float64 {
	return s.scoreDetail(rawQuery, c).Score
}

func (s *Scorer) consensusAndQualityBonus(c Candidate) float64 {
	var bonus float64
	if c.UniqueProviders > 0 {
		bonus = ConsensusBonus(c.UniqueProviders)
	} else if c.AlternateCount > 0 {
		bonus = float64(min(90, c.AlternateCount*15))
	}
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
	var parts []string
	var cur strings.Builder
	prevTechBase := false
	flush := func() {
		if cur.Len() > 0 {
			parts = append(parts, cur.String())
			cur.Reset()
		}
		prevTechBase = false
	}
	for _, r := range simp {
		if (r == '+' || r == '#') && prevTechBase {
			cur.WriteRune(r)
			prevTechBase = true
			continue
		}
		if unicode.IsSpace(r) || unicode.IsPunct(r) || unicode.IsSymbol(r) {
			flush()
			continue
		}
		cur.WriteRune(r)
		prevTechBase = textnorm.IsASCIIAlnum(r)
	}
	flush()
	if len(parts) == 0 {
		return nil
	}
	out := make([]string, 0, len(parts))
	for _, p := range parts {
		tok := compactMatchForm(textnorm.CollapseMatchRunes(p))
		if tok != "" && !slices.Contains(out, tok) {
			out = append(out, tok)
		}
	}
	return out
}

func isASCIIWord(s string) bool {
	if s == "" {
		return false
	}
	for i := 0; i < len(s); i++ {
		if !isASCIITokenByte(s[i]) {
			return false
		}
	}
	return true
}

func isASCIITokenByte(b byte) bool {
	return (b >= 'a' && b <= 'z') || (b >= 'A' && b <= 'Z') || (b >= '0' && b <= '9') || b == '+' || b == '#'
}

func containsBoundedASCIIToken(haystack, tok string) bool {
	if haystack == "" || tok == "" {
		return false
	}
	start := 0
	for start <= len(haystack)-len(tok) {
		idx := strings.Index(haystack[start:], tok)
		if idx < 0 {
			return false
		}
		pos := start + idx
		leftOK := pos == 0 || !isASCIITokenByte(haystack[pos-1])
		rightPos := pos + len(tok)
		rightOK := rightPos == len(haystack) || !isASCIITokenByte(haystack[rightPos])
		if leftOK && rightOK {
			return true
		}
		start = pos + 1
	}
	return false
}

func containsToken(norm, compact, tok string) bool {
	if tok == "" {
		return false
	}
	if isASCIIWord(tok) && len(tok) <= 2 {
		return containsBoundedASCIIToken(norm, tok)
	}
	return strings.Contains(compact, tok) || strings.Contains(norm, tok)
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

// HasDerivativeMarker reports whether title contains a derivative, fanfic, commentary,
// summary, or study-guide marker in a derivative context.
func HasDerivativeMarker(title string) bool {
	return defaultScorer.hasDerivativeMarker(title)
}

// Score computes a deterministic CJK + Latin relevance score for c against rawQuery.
func Score(rawQuery string, c Candidate, opts ...Option) float64 {
	if len(opts) == 0 {
		return defaultScorer.score(rawQuery, c)
	}
	return New(opts...).score(rawQuery, c)
}

// ScoreDetail evaluates c against rawQuery and returns the MatchBucket and score breakdown.
func ScoreDetail(rawQuery string, c Candidate, opts ...Option) ScoreBreakdown {
	if len(opts) == 0 {
		return defaultScorer.scoreDetail(rawQuery, c)
	}
	return New(opts...).scoreDetail(rawQuery, c)
}

// IsPrecisionMatch reports whether c satisfies precision search (Bucket >= BucketContains:
// title, author, or tag match — excluding description-only or zero-match candidates).
func IsPrecisionMatch(rawQuery string, c Candidate, opts ...Option) bool {
	return ScoreDetail(rawQuery, c, opts...).PrecisionMatch
}

// Rank scores and stably sorts a cloned copy of items primarily by descending MatchBucket,
// then descending relevance score, then optional TieBreakKey (when populated on both items).
func Rank[T any](rawQuery string, items []T, extract func(T) Candidate, opts ...Option) []T {
	sc := defaultScorer
	if len(opts) > 0 {
		sc = New(opts...)
	}
	return RankWithScorer(sc, rawQuery, items, extract)
}

// RankWithScorer scores and stably sorts a cloned copy of items using s.
func RankWithScorer[T any](s *Scorer, rawQuery string, items []T, extract func(T) Candidate) []T {
	out := slices.Clone(items)
	if len(out) == 0 || strings.TrimSpace(rawQuery) == "" || extract == nil {
		return out
	}
	if s == nil {
		s = defaultScorer
	}
	type scoredItem struct {
		item   T
		detail ScoreBreakdown
		tieKey string
	}
	scored := make([]scoredItem, len(out))
	for i, it := range out {
		cand := extract(it)
		scored[i] = scoredItem{
			item:   it,
			detail: s.scoreDetail(rawQuery, cand),
			tieKey: cand.TieBreakKey,
		}
	}
	sort.SliceStable(scored, func(i, j int) bool {
		if scored[i].detail.Bucket != scored[j].detail.Bucket {
			return scored[i].detail.Bucket > scored[j].detail.Bucket
		}
		if scored[i].detail.Score != scored[j].detail.Score {
			return scored[i].detail.Score > scored[j].detail.Score
		}
		if scored[i].tieKey != "" && scored[j].tieKey != "" && scored[i].tieKey != scored[j].tieKey {
			return cmp.Compare(scored[i].tieKey, scored[j].tieKey) < 0
		}
		return false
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

// HasDerivativeMarker runs HasDerivativeMarker using this Scorer's configured normalizer.
func (s *Scorer) HasDerivativeMarker(title string) bool {
	return s.hasDerivativeMarker(title)
}

// Score runs Score using this Scorer's configured normalizer.
func (s *Scorer) Score(rawQuery string, c Candidate) float64 {
	return s.score(rawQuery, c)
}

// ScoreDetail runs ScoreDetail using this Scorer's configured normalizer.
func (s *Scorer) ScoreDetail(rawQuery string, c Candidate) ScoreBreakdown {
	return s.scoreDetail(rawQuery, c)
}

// IsPrecisionMatch runs IsPrecisionMatch using this Scorer's configured normalizer.
func (s *Scorer) IsPrecisionMatch(rawQuery string, c Candidate) bool {
	return s.scoreDetail(rawQuery, c).PrecisionMatch
}

// Rank scores and stably sorts a cloned copy of candidates using this Scorer.
func (s *Scorer) Rank(rawQuery string, candidates []Candidate) []Candidate {
	return RankWithScorer(s, rawQuery, candidates, func(c Candidate) Candidate { return c })
}
