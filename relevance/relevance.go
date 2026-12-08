// Package relevance provides CJK + Latin book title/author normalization,
// built-in Traditional-to-Simplified Chinese folding, placeholder hygiene scrubbing,
// distinct-source consensus calculation, and deterministic relevance scoring and ranking.
package relevance

import (
	"cmp"
	"regexp"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/fengyuanluo/bookroom-sdk/internal/textnorm"
)

// NormalizerVersion identifies the canonical normalization and scoring ruleset
// version for external cache invalidation.
const NormalizerVersion = textnorm.NormalizerVersion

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

// Scorer holds reusable options and thread-safe bounded normalization caches
// for scrubbing and relevance scoring.
type Scorer struct {
	cfg    config
	caches *scorerCaches
}

// New creates a Scorer with the given options and bounded thread-safe memoization caches.
func New(opts ...Option) *Scorer {
	return &Scorer{
		cfg:    buildConfig(opts),
		caches: newScorerCaches(),
	}
}

func newUncachedScorer(opts ...Option) *Scorer {
	return &Scorer{cfg: buildConfig(opts)}
}

func buildConfig(opts []Option) config {
	var cfg config
	for _, opt := range opts {
		if opt != nil {
			opt(&cfg)
		}
	}
	return cfg
}

func (s *Scorer) hasCustomConfig() bool {
	return s != nil && (s.cfg.normalizer != nil || s.cfg.hasCustomMarkers)
}

var defaultScorer = &Scorer{caches: newScorerCaches()}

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
	cached, copied := s.scrubAuthorSlice(authors)
	if len(cached) == 0 {
		return nil
	}
	if copied {
		return cached
	}
	return slices.Clone(cached)
}

func (s *Scorer) scrubAuthorSlice(authors []string) (out []string, fresh bool) {
	if len(authors) == 0 {
		return nil, true
	}
	if s == nil {
		s = defaultScorer
	}
	if s.caches != nil && s.caches.scrubAuthors != nil {
		if cached, hit, cacheable := s.caches.scrubAuthors.getSlice(authors, maxShortCacheBytes); hit {
			return cached, false
		} else if cacheable {
			computed := s.scrubAuthorListUncached(authors)
			s.caches.scrubAuthors.setSlice(authors, maxShortCacheBytes, computed)
			return computed, false
		}
	}
	return s.scrubAuthorListUncached(authors), true
}

func (s *Scorer) scrubAuthorListUncached(authors []string) []string {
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
		for _, seg := range textnorm.SplitAuthorSegments(trimmedRaw, "") {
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

func (s *Scorer) normTitleCached(title string) titleNormEntry {
	if title == "" {
		return titleNormEntry{}
	}
	if s == nil {
		s = defaultScorer
	}
	if s.caches != nil && s.caches.titles != nil && len(title) <= maxShortCacheBytes {
		if cached, ok := s.caches.titles.get(title); ok {
			return cached
		}
	}
	norm := textnorm.NormalizeTitleForMatch(title, s.cfg.normalizer)
	compact := compactMatchForm(norm)
	entry := titleNormEntry{
		norm:         norm,
		compact:      compact,
		normRunes:    utf8.RuneCountInString(norm),
		compactRunes: utf8.RuneCountInString(compact),
		rawTrimRunes: utf8.RuneCountInString(strings.TrimSpace(title)),
	}
	if s.caches != nil && s.caches.titles != nil && len(title) <= maxShortCacheBytes {
		s.caches.titles.set(title, entry)
	}
	return entry
}

func (s *Scorer) normalizeTitleForMatch(title string) string {
	return s.normTitleCached(title).norm
}

func (s *Scorer) authorsCached(authors []string) authorNormEntry {
	if len(authors) == 0 {
		return authorNormEntry{}
	}
	if s == nil {
		s = defaultScorer
	}
	if s.caches != nil && s.caches.authors != nil {
		if cached, hit, cacheable := s.caches.authors.getSlice(authors, maxShortCacheBytes); hit {
			return cached
		} else if cacheable {
			entry := s.computeAuthorsUncached(authors)
			s.caches.authors.setSlice(authors, maxShortCacheBytes, entry)
			return entry
		}
	}
	return s.computeAuthorsUncached(authors)
}

func (s *Scorer) computeAuthorsUncached(authors []string) authorNormEntry {
	normJoined := textnorm.NormalizeAuthorForMatch(authors, s.cfg.normalizer)
	if normJoined == "" {
		return authorNormEntry{}
	}
	normAuthors := strings.Split(normJoined, "|")
	compactAuthors := make([]string, len(normAuthors))
	compactRunes := make([]int, len(normAuthors))
	for i, a := range normAuthors {
		ca := compactMatchForm(a)
		compactAuthors[i] = ca
		compactRunes[i] = utf8.RuneCountInString(ca)
	}
	return authorNormEntry{
		normJoined:         normJoined,
		normAuthors:        normAuthors,
		compactAuthors:     compactAuthors,
		compactAuthorRunes: compactRunes,
	}
}

func (s *Scorer) normalizeAuthorForMatch(authors []string) string {
	return s.authorsCached(authors).normJoined
}

func (s *Scorer) hasDerivativeMarker(title string) bool {
	if title == "" {
		return false
	}
	if s == nil {
		s = defaultScorer
	}
	if s.caches != nil && s.caches.derivs != nil && len(title) <= maxShortCacheBytes {
		if cached, ok := s.caches.derivs.get(title); ok {
			return cached
		}
	}
	res := s.hasDerivativeMarkerUncached(title)
	if s.caches != nil && s.caches.derivs != nil && len(title) <= maxShortCacheBytes {
		s.caches.derivs.set(title, res)
	}
	return res
}

func (s *Scorer) hasDerivativeMarkerUncached(title string) bool {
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
	if len(tags) == 0 {
		return nil, nil
	}
	if s == nil {
		s = defaultScorer
	}
	if s.caches != nil && s.caches.tags != nil {
		if cached, hit, cacheable := s.caches.tags.getSlice(tags, maxShortCacheBytes); hit {
			return cached.norm, cached.compact
		} else if cacheable {
			norm, compact := s.normalizeTagsUncached(tags)
			s.caches.tags.setSlice(tags, maxShortCacheBytes, tagNormEntry{norm: norm, compact: compact})
			return norm, compact
		}
	}
	return s.normalizeTagsUncached(tags)
}

func (s *Scorer) normalizeTagsUncached(tags []string) (normTags, compactTags []string) {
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

func (s *Scorer) descCached(desc string) descNormEntry {
	if desc == "" {
		return descNormEntry{}
	}
	if s == nil {
		s = defaultScorer
	}
	if s.caches != nil && s.caches.descs != nil && len(desc) <= maxDescCacheBytes {
		if cached, ok := s.caches.descs.get(desc); ok {
			return cached
		}
	}
	var entry descNormEntry
	if cleanDesc := s.scrubPlaceholder(desc); cleanDesc != "" {
		normDesc := textnorm.CollapseMatchRunes(s.normalizeText(cleanDesc))
		entry = descNormEntry{
			norm:    normDesc,
			compact: compactMatchForm(normDesc),
		}
	}
	if s.caches != nil && s.caches.descs != nil && len(desc) <= maxDescCacheBytes {
		s.caches.descs.set(desc, entry)
	}
	return entry
}

type tokenSplitPair struct {
	left  string
	right string
}

func isTokenBoundaryTitleAuthorSplitPairs(splits []tokenSplitPair, compactTitle string, compactAuthors []string) bool {
	if len(splits) == 0 || compactTitle == "" || len(compactAuthors) == 0 {
		return false
	}
	for _, sp := range splits {
		for _, ca := range compactAuthors {
			if ca == "" {
				continue
			}
			if (sp.left == compactTitle && sp.right == ca) || (sp.left == ca && sp.right == compactTitle) {
				return true
			}
		}
	}
	return false
}

func containsTagQuery(normTag, compactTag, normQuery, compactQuery string) bool {
	if isASCIIWord(compactQuery) && len(compactQuery) <= 2 {
		return containsBoundedASCIIToken(normTag, compactQuery)
	}
	return (normQuery != "" && strings.Contains(normTag, normQuery)) ||
		(compactQuery != "" && strings.Contains(compactTag, compactQuery))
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
	mm := s.mainMetricsCached(rawTitle)
	return mm.normMain, mm.compactMain, mm.hasSub, mm.hasVol
}

func (s *Scorer) mainMetricsCached(rawTitle string) mainMetricsEntry {
	if rawTitle == "" {
		return mainMetricsEntry{}
	}
	if s == nil {
		s = defaultScorer
	}
	if s.caches != nil && s.caches.mainMetrics != nil && len(rawTitle) <= maxShortCacheBytes {
		if cached, ok := s.caches.mainMetrics.get(rawTitle); ok {
			return cached
		}
	}
	custom := s.cfg.normalizer
	mainRaw, _, hasSub := textnorm.SplitSubtitle(rawTitle, custom)
	hasVol := textnorm.ExtractVolumeMarker(rawTitle, nil, custom) != ""

	mainClean := mainRaw
	if hasVol {
		mainClean = textnorm.CJKVolRe.ReplaceAllString(mainClean, " ")
		mainClean = textnorm.EnVolRe.ReplaceAllString(mainClean, " ")
		mainClean = textnorm.SplitPartRe.ReplaceAllString(mainClean, " ")
	}
	normMain := s.normalizeTitleForMatch(mainClean)
	compactMain := compactMatchForm(normMain)
	entry := mainMetricsEntry{
		normMain:         normMain,
		compactMain:      compactMain,
		normMainRunes:    utf8.RuneCountInString(normMain),
		compactMainRunes: utf8.RuneCountInString(compactMain),
		hasSub:           hasSub,
		hasVol:           hasVol,
	}
	if s.caches != nil && s.caches.mainMetrics != nil && len(rawTitle) <= maxShortCacheBytes {
		s.caches.mainMetrics.set(rawTitle, entry)
	}
	return entry
}

// PreparedQuery holds pre-normalized query state so repeated candidate scoring avoids
// re-running query normalization, tokenization, ISBN parsing, and derivative marker checks.
type PreparedQuery struct {
	rawQuery           string
	scorer             *Scorer
	prepared           bool
	empty              bool
	normQuery          string
	compactQuery       string
	normQueryRunes     int
	compactQueryRunes  int
	shortASCII         bool
	qISBN              string
	qIsISBN            bool
	normQueryAuthor    string
	compactQueryAuthor string
	tokens             []string
	tokenSplits        []tokenSplitPair
	queryHasVolume     bool
	queryHasDerivative bool
}

func (s *Scorer) prepareQuery(rawQuery string) PreparedQuery {
	if s == nil {
		s = defaultScorer
	}
	if strings.TrimSpace(rawQuery) == "" {
		return PreparedQuery{
			rawQuery: rawQuery,
			scorer:   s,
			prepared: true,
			empty:    true,
		}
	}
	tq := s.normTitleCached(rawQuery)
	if tq.norm == "" && tq.compact == "" {
		return PreparedQuery{
			rawQuery: rawQuery,
			scorer:   s,
			prepared: true,
			empty:    true,
		}
	}
	qISBN, qIsISBN := textnorm.NormalizeISBN(rawQuery)
	normQueryAuthor := s.normalizeAuthorForMatch([]string{rawQuery})
	compactQueryAuthor := compactMatchForm(normQueryAuthor)
	tokens := s.splitQueryTokens(rawQuery)
	var splits []tokenSplitPair
	if len(tokens) >= 2 {
		splits = make([]tokenSplitPair, 0, len(tokens)-1)
		for k := 1; k < len(tokens); k++ {
			left := strings.Join(tokens[:k], "")
			right := strings.Join(tokens[k:], "")
			if left != "" && right != "" {
				splits = append(splits, tokenSplitPair{left: left, right: right})
			}
		}
	}
	return PreparedQuery{
		rawQuery:           rawQuery,
		scorer:             s,
		prepared:           true,
		normQuery:          tq.norm,
		compactQuery:       tq.compact,
		normQueryRunes:     tq.normRunes,
		compactQueryRunes:  tq.compactRunes,
		shortASCII:         isASCIIWord(tq.compact) && len(tq.compact) <= 2,
		qISBN:              qISBN,
		qIsISBN:            qIsISBN,
		normQueryAuthor:    normQueryAuthor,
		compactQueryAuthor: compactQueryAuthor,
		tokens:             tokens,
		tokenSplits:        splits,
		queryHasVolume:     textnorm.ExtractVolumeMarker(rawQuery, nil, s.cfg.normalizer) != "",
		queryHasDerivative: s.hasDerivativeMarker(rawQuery),
	}
}

func (s *Scorer) scoreDetail(rawQuery string, c Candidate) ScoreBreakdown {
	if s == nil {
		s = defaultScorer
	}
	return s.scorePrepared(s.prepareQuery(rawQuery), c)
}

func (s *Scorer) scorePrepared(pq PreparedQuery, c Candidate) ScoreBreakdown {
	isDerivative := s.hasDerivativeMarker(c.Title)
	if !pq.prepared || pq.empty {
		return ScoreBreakdown{Bucket: BucketNone, IsDerivative: isDerivative}
	}

	isISBNExact := false
	if pq.qIsISBN && c.ISBN != "" {
		cISBN, cHasISBN := textnorm.NormalizeISBN(c.ISBN)
		isISBNExact = cHasISBN && pq.qISBN == cISBN
	}

	tn := s.normTitleCached(c.Title)
	normTitle := tn.norm
	compactTitle := tn.compact
	normTitleRunes := tn.normRunes
	compactTitleRunes := tn.compactRunes

	au := s.authorsCached(c.Authors)
	normAuthors := au.normAuthors
	compactAuthors := au.compactAuthors
	compactAuthorRunes := au.compactAuthorRunes

	isExactTitle := isISBNExact ||
		(normTitle != "" && pq.normQuery != "" && normTitle == pq.normQuery) ||
		(compactTitle != "" && pq.compactQuery != "" && compactTitle == pq.compactQuery)

	var (
		isTitlePrefix               bool
		allTokensInTitle            bool
		isStrongTitleAuthorCombined bool
		isExactTitleAuthorSplit     bool
	)

	mm := s.mainMetricsCached(c.Title)
	normMain := mm.normMain
	compactMain := mm.compactMain
	hasSub := mm.hasSub
	hasVol := mm.hasVol

	calcPrefixOrContainsPenalty := func(useCompact bool) float64 {
		var baseRunes, qLen int
		if useCompact {
			if compactMain != "" {
				baseRunes = mm.compactMainRunes
			} else {
				baseRunes = compactTitleRunes
			}
			qLen = pq.compactQueryRunes
		} else {
			if normMain != "" {
				baseRunes = mm.normMainRunes
			} else {
				baseRunes = normTitleRunes
			}
			qLen = pq.normQueryRunes
		}
		extra := max(0, baseRunes-qLen)
		pen := float64(min(120, extra*3))
		if hasVol && !pq.queryHasVolume {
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
	case hasBoundedPrefix(normTitle, pq.normQuery):
		isTitlePrefix = true
		titleScore = 700 - calcPrefixOrContainsPenalty(false)
	case !pq.shortASCII && hasBoundedPrefix(compactTitle, pq.compactQuery):
		isTitlePrefix = true
		titleScore = 700 - calcPrefixOrContainsPenalty(true)
	case containsQueryForm(normTitle, compactTitle, pq.normQuery, pq.compactQuery):
		baseRunes := mm.normMainRunes
		if normMain == "" {
			baseRunes = normTitleRunes
		}
		extra := max(0, baseRunes-pq.normQueryRunes)
		pen := float64(min(120, extra*2))
		if hasVol && !pq.queryHasVolume {
			pen += 20
		} else if hasSub {
			pen += 10
		}
		titleScore = 500 - pen
	case len(pq.tokens) > 1:
		inTitle := 0
		inCombined := 0
		for _, tok := range pq.tokens {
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
		if inTitle == len(pq.tokens) {
			allTokensInTitle = true
			titleScore = 420
		} else if inTitle > 0 && inCombined == len(pq.tokens) {
			isStrongTitleAuthorCombined = true
			titleScore = 340
		} else if inTitle > 0 {
			titleScore = 220 * float64(inTitle) / float64(len(pq.tokens))
		}
	}

	var (
		authorScore   float64
		isExactAuthor bool
	)
	for i, a := range normAuthors {
		ca := compactAuthors[i]
		if (pq.normQuery != "" && a == pq.normQuery) ||
			(pq.compactQuery != "" && ca == pq.compactQuery) ||
			(pq.normQueryAuthor != "" && a == pq.normQueryAuthor) ||
			(pq.compactQueryAuthor != "" && ca == pq.compactQueryAuthor) {
			authorScore = 850
			isExactAuthor = true
			break
		}
		if containsQueryForm(a, ca, pq.normQuery, pq.compactQuery) ||
			(pq.normQueryAuthor != "" && containsQueryForm(a, ca, pq.normQueryAuthor, pq.compactQueryAuthor)) {
			if authorScore < 300 {
				authorScore = 300
			}
			continue
		}
		// Reverse author substring match (e.g. query "刘慈欣" vs author "慈欣", or query "三体刘慈欣" vs author "刘慈欣").
		if compactAuthorRunes[i] >= 2 {
			matchedReverse := false
			if isASCIIWord(ca) && len(ca) <= 2 {
				matchedReverse = containsBoundedASCIIToken(pq.normQuery, ca) || containsBoundedASCIIToken(pq.normQueryAuthor, ca)
			} else {
				matchedReverse = (pq.normQuery != "" && strings.Contains(pq.normQuery, a)) ||
					(pq.compactQuery != "" && strings.Contains(pq.compactQuery, ca)) ||
					(pq.normQueryAuthor != "" && strings.Contains(pq.normQueryAuthor, a)) ||
					(pq.compactQueryAuthor != "" && strings.Contains(pq.compactQueryAuthor, ca))
			}
			if matchedReverse && authorScore < 200 {
				authorScore = 200
			}
		}
	}
	if authorScore < 300 && len(pq.tokens) > 1 && len(normAuthors) > 0 {
		for _, tok := range pq.tokens {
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

	if isTokenBoundaryTitleAuthorSplitPairs(pq.tokenSplits, compactTitle, compactAuthors) {
		isExactTitleAuthorSplit = true
	}

	// Boost multi-token "<title> <author>" matches when the title itself matches a query token exactly.
	if len(pq.tokens) > 1 && isStrongTitleAuthorCombined && authorScore >= 300 &&
		((normTitle != "" && slices.Contains(pq.tokens, normTitle)) || (compactTitle != "" && slices.Contains(pq.tokens, compactTitle))) {
		titleScore = 440
	}

	// Bidirectional spaceless CJK "<title><author>" or "<author><title>" queries (e.g. "三体刘慈欣" or "刘慈欣三体").
	if len(pq.tokens) <= 1 && !isExactTitle && !isExactAuthor &&
		compactTitle != "" && compactTitleRunes >= 2 {
		if matched, exactConcat := matchBidirectionalSpacelessSplitMetrics(pq.compactQuery, pq.compactQueryRunes, compactTitle, compactTitleRunes, compactAuthors, compactAuthorRunes); matched {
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
			if (pq.normQuery != "" && nt == pq.normQuery) ||
				(pq.compactQuery != "" && ct == pq.compactQuery) ||
				(pq.normQueryAuthor != "" && nt == pq.normQueryAuthor) {
				tagScore = 240
				break
			}
			if containsTagQuery(nt, ct, pq.normQuery, pq.compactQuery) && tagScore < 160 {
				tagScore = 160
			}
		}
		if tagScore == 0 && len(pq.tokens) > 1 {
			matched := 0
			for _, tok := range pq.tokens {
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
			if matched == len(pq.tokens) {
				tagScore = 180
			} else if matched > 0 {
				tagScore = 120 * float64(matched) / float64(len(pq.tokens))
			}
		}
	}

	var descScore float64
	if c.Description != "" {
		dn := s.descCached(c.Description)
		if dn.norm != "" && containsQueryForm(dn.norm, dn.compact, pq.normQuery, pq.compactQuery) {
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

	var derivativePenalty float64
	if isDerivative && !pq.queryHasDerivative {
		derivativePenalty = 280
		if bucket > BucketContains {
			bucket = BucketContains
		}
		if titleScore > 700 {
			titleScore = 680
		}
	}

	var noisePenalty float64
	rawTitleRunes := tn.rawTrimRunes
	excessBeyondQuery := max(0, rawTitleRunes-pq.normQueryRunes)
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

func matchBidirectionalSpacelessSplitMetrics(compactQuery string, queryRunes int, compactTitle string, titleRunes int, compactAuthors []string, compactAuthorRunes []int) (matched bool, exactConcat bool) {
	if compactQuery == "" || compactTitle == "" || len(compactAuthors) == 0 || titleRunes < 2 {
		return false, false
	}
	for i, ca := range compactAuthors {
		authorRunes := compactAuthorRunes[i]
		if authorRunes < 2 {
			continue
		}
		if len(compactQuery) == len(compactTitle)+len(ca) {
			if (strings.HasPrefix(compactQuery, compactTitle) && strings.HasSuffix(compactQuery, ca)) ||
				(strings.HasPrefix(compactQuery, ca) && strings.HasSuffix(compactQuery, compactTitle)) {
				return true, true
			}
		}
		if len(compactQuery) < len(compactTitle) && len(compactQuery) < len(ca) {
			continue
		}
		if idx := strings.Index(compactQuery, compactTitle); idx >= 0 {
			left := compactQuery[:idx]
			right := compactQuery[idx+len(compactTitle):]
			if !strings.Contains(ca, "\x00") {
				if strings.Contains(left, ca) || strings.Contains(right, ca) {
					return true, queryRunes == titleRunes+authorRunes
				}
			} else if strings.Contains(strings.Replace(compactQuery, compactTitle, "\x00", 1), ca) {
				return true, queryRunes == titleRunes+authorRunes
			}
		}
		if idx := strings.Index(compactQuery, ca); idx >= 0 {
			left := compactQuery[:idx]
			right := compactQuery[idx+len(ca):]
			if !strings.Contains(compactTitle, "\x00") {
				if strings.Contains(left, compactTitle) || strings.Contains(right, compactTitle) {
					return true, queryRunes == titleRunes+authorRunes
				}
			} else if strings.Contains(strings.Replace(compactQuery, ca, "\x00", 1), compactTitle) {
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
	if len(c.Authors) > 0 {
		if scrubbed, _ := s.scrubAuthorSlice(c.Authors); len(scrubbed) > 0 {
			bonus += 8
		}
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
	hasSpace := false
	for i := 0; i < len(s); i++ {
		b := s[i]
		if b >= utf8.RuneSelf {
			goto checkRunes
		}
		if b == ' ' || b == '\t' || b == '\n' || b == '\r' || b == '\v' || b == '\f' {
			hasSpace = true
			break
		}
	}
	if !hasSpace {
		return s
	}
	goto stripSpaces

checkRunes:
	for _, r := range s {
		if unicode.IsSpace(r) {
			hasSpace = true
			break
		}
	}
	if !hasSpace {
		return s
	}

stripSpaces:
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

// PrepareQuery precomputes normalized query forms, tokens, ISBN, and derivative
// flags using defaultScorer (or New(opts...) when options are provided).
func PrepareQuery(rawQuery string, opts ...Option) PreparedQuery {
	if len(opts) == 0 {
		return defaultScorer.PrepareQuery(rawQuery)
	}
	return New(opts...).PrepareQuery(rawQuery)
}

// ScorePrepared evaluates c against a PreparedQuery without repeating query normalization.
func ScorePrepared(pq PreparedQuery, c Candidate) ScoreBreakdown {
	sc := pq.scorer
	if sc == nil {
		sc = defaultScorer
	}
	return sc.ScorePrepared(pq, c)
}

// Score computes a deterministic CJK + Latin relevance score for c against rawQuery.
func Score(rawQuery string, c Candidate, opts ...Option) float64 {
	if len(opts) == 0 {
		return defaultScorer.score(rawQuery, c)
	}
	return newUncachedScorer(opts...).score(rawQuery, c)
}

// ScoreDetail evaluates c against rawQuery and returns the MatchBucket and score breakdown.
func ScoreDetail(rawQuery string, c Candidate, opts ...Option) ScoreBreakdown {
	if len(opts) == 0 {
		return defaultScorer.scoreDetail(rawQuery, c)
	}
	return newUncachedScorer(opts...).scoreDetail(rawQuery, c)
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
	if len(items) == 0 || strings.TrimSpace(rawQuery) == "" || extract == nil {
		return slices.Clone(items)
	}
	if s == nil {
		s = defaultScorer
	}
	pq := s.PrepareQuery(rawQuery)
	type scoredItem struct {
		idx    int
		bucket MatchBucket
		score  float64
		tieKey string
	}
	scored := make([]scoredItem, len(items))
	for i := range items {
		cand := extract(items[i])
		detail := s.scorePrepared(pq, cand)
		scored[i] = scoredItem{
			idx:    i,
			bucket: detail.Bucket,
			score:  detail.Score,
			tieKey: cand.TieBreakKey,
		}
	}
	slices.SortStableFunc(scored, func(a, b scoredItem) int {
		if a.bucket != b.bucket {
			return cmp.Compare(b.bucket, a.bucket)
		}
		if a.score > b.score {
			return -1
		}
		if a.score < b.score {
			return 1
		}
		if a.tieKey != "" && b.tieKey != "" && a.tieKey != b.tieKey {
			return cmp.Compare(a.tieKey, b.tieKey)
		}
		return 0
	})
	ranked := make([]T, len(items))
	for i, si := range scored {
		ranked[i] = items[si.idx]
	}
	return ranked
}

// PrepareQuery precomputes normalized query forms, tokens, ISBN, and derivative
// flags using this Scorer's configured normalizer and derivative markers.
func (s *Scorer) PrepareQuery(rawQuery string) PreparedQuery {
	return s.prepareQuery(rawQuery)
}

// ScorePrepared evaluates c against pq using this Scorer's configured normalizer
// and bounded caches (re-preparing pq if built by a differently configured Scorer).
func (s *Scorer) ScorePrepared(pq PreparedQuery, c Candidate) ScoreBreakdown {
	if s == nil {
		s = defaultScorer
	}
	if !pq.prepared {
		return ScoreBreakdown{Bucket: BucketNone, IsDerivative: s.hasDerivativeMarker(c.Title)}
	}
	if pq.scorer != s && (s.hasCustomConfig() || pq.scorer == nil || pq.scorer.hasCustomConfig()) {
		pq = s.prepareQuery(pq.rawQuery)
	}
	return s.scorePrepared(pq, c)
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
