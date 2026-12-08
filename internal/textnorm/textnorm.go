// Package textnorm provides shared zero-dependency Unicode compatibility folding,
// Traditional-to-Simplified Chinese folding, ISBN-13 normalization, volume marker extraction,
// and canonical title/author match normalization shared by protocol and relevance.
package textnorm

import (
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"
)

// NormalizerVersion identifies the canonical text normalization and tokenization
// behavior for downstream cross-version cache keying. Bump whenever normalization
// tables, volume/edition folding, or match-rune collapsing changes.
const NormalizerVersion = "textnorm/v2"

func init() {
	// `乾` only simplifies to `干` inside explicit dry-sense phrases (T2S_PHRASES);
	// single-rune `乾` (e.g. "乾坤大挪移") must stay unmapped to match TypeScript `cjkNormalize.ts`.
	delete(tradToSimpRune, '乾')
}

var t2sPhrases = [][2]string{
	{"乾乾淨淨", "干干净净"},
	{"乾乾脆脆", "干干脆脆"},
	{"乾燥", "干燥"},
	{"乾淨", "干净"},
	{"乾杯", "干杯"},
	{"餅乾", "饼干"},
	{"乾脆", "干脆"},
	{"乾旱", "干旱"},
	{"乾涸", "干涸"},
	{"乾枯", "干枯"},
	{"乾糧", "干粮"},
	{"乾貨", "干货"},
	{"肉乾", "肉干"},
	{"葡萄乾", "葡萄干"},
	{"風乾", "风干"},
	{"烘乾", "烘干"},
	{"晾乾", "晾干"},
	{"擦乾", "擦干"},
	{"擰乾", "拧干"},
	{"吸乾", "吸干"},
	{"抽乾", "抽干"},
	{"反覆", "反复"},
	{"回覆", "回复"},
	{"答覆", "答复"},
	{"申覆", "申复"},
	{"函覆", "函复"},
	{"示覆", "示复"},
	{"項鍊", "项链"},
	{"手鍊", "手链"},
	{"鐵鍊", "铁链"},
	{"拉鍊", "拉链"},
	{"金鍊", "金链"},
	{"銀鍊", "银链"},
	{"鎖鍊", "锁链"},
	{"藉口", "借口"},
	{"憑藉", "凭借"},
	{"一目瞭然", "一目了然"},
}

var authorDotCommaReplacer = strings.NewReplacer(".", " ", ",", " ", "·", " ")

var (
	BracketBlockRe      = regexp.MustCompile(`[【\[（(]([^】\]）)]*)[】\]）)]`)
	CJKVolRe            = regexp.MustCompile(`第\s*[0-9一二三四五六七八九十百千万两]+\s*[部卷册冊集回季]`)
	EnVolRe             = regexp.MustCompile(`(?i)\b(?:vol\.?|volume|book|part|pt\.?)\s*([0-9]+|[ivxlcdm]+)\b`)
	EnVolWordRe         = regexp.MustCompile(`(?i)\b(?:vol\.?|volume)\s*([0-9]+|[ivxlcdm]+)\b`)
	SplitPartRe         = regexp.MustCompile(`(?:[（(]([上中下全])[）)]|\s([上中下全])[册部卷]?$)`)
	EditionTailRe       = regexp.MustCompile(`(?i)(?:精校版?|校[对對]版?|全本|完[结結]版?|未[删刪][节節]版?|[实實][体體]版?|出版版?|珍藏版?|典藏版?|插[图圖]版?|修[订訂]版?|文字版?|排版版?|手打版?|合集|epub|txt|pdf|mobi|azw3?)$`)
	AuthorLabelPrefixRe = regexp.MustCompile(`(?i)^(?:作\s*者|author)\s*[:：]\s*`)
	AuthorTagRe         = regexp.MustCompile(`^[【\[（(][^】\]）)]{1,8}[】\]）)]\s*`)
	AuthorRoleRe        = regexp.MustCompile(`\s*(?:著|编著|编|译|整理|绘|原著)$`)
	MultiSepRe          = regexp.MustCompile(`[;；、&/]+`)
	SpaceRunRe          = regexp.MustCompile(`\s+`)

	BookMarkReplacer = strings.NewReplacer(
		"《", " ", "》", " ",
		"〈", " ", "〉", " ",
		"「", " ", "」", " ",
		"『", " ", "』", " ",
	)
)

var compatMultiMap = map[rune]string{
	'ﬀ': "ff",
	'ﬁ': "fi",
	'ﬂ': "fl",
	'ﬃ': "ffi",
	'ﬄ': "ffl",
	'ﬅ': "st",
	'ﬆ': "st",
	'Ⅰ': "I",
	'Ⅱ': "II",
	'Ⅲ': "III",
	'Ⅳ': "IV",
	'Ⅴ': "V",
	'Ⅵ': "VI",
	'Ⅶ': "VII",
	'Ⅷ': "VIII",
	'Ⅸ': "IX",
	'Ⅹ': "X",
	'Ⅺ': "XI",
	'Ⅻ': "XII",
	'ⅰ': "i",
	'ⅱ': "ii",
	'ⅲ': "iii",
	'ⅳ': "iv",
	'ⅴ': "v",
	'ⅵ': "vi",
	'ⅶ': "vii",
	'ⅷ': "viii",
	'ⅸ': "ix",
	'ⅹ': "x",
	'ⅺ': "xi",
	'ⅻ': "xii",
	'²': "2",
	'³': "3",
	'¹': "1",
	'⁰': "0",
}

func isASCII(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] >= utf8.RuneSelf {
			return false
		}
	}
	return true
}

var asciiCollapseSep = func() [utf8.RuneSelf]bool {
	var tbl [utf8.RuneSelf]bool
	for i := range tbl {
		r := rune(i)
		tbl[i] = unicode.IsSpace(r) || unicode.IsPunct(r) || unicode.IsSymbol(r)
	}
	return tbl
}()

// FoldFullwidth converts Unicode fullwidth ASCII variants, compatibility ligatures,
// Roman numeral codepoints, and non-ASCII spaces to canonical halfwidth forms and trims
// surrounding whitespace, preserving letter case.
func FoldFullwidth(s string) string {
	if s == "" {
		return ""
	}
	if isASCII(s) {
		return strings.TrimSpace(s)
	}
	needsRewrite := false
	for _, r := range s {
		if r < utf8.RuneSelf {
			continue
		}
		if r == utf8.RuneError ||
			r == '\u3000' || r == '\u00A0' || r == '\u2007' || r == '\u202F' || r == '\u2009' || r == '\u200A' ||
			r == '\u200B' || r == '\u200C' || r == '\u200D' || r == '\uFEFF' ||
			(r >= '\uFF01' && r <= '\uFF5E') {
			needsRewrite = true
			break
		}
		if _, ok := compatMultiMap[r]; ok {
			needsRewrite = true
			break
		}
	}
	if !needsRewrite {
		return strings.TrimSpace(s)
	}
	var b strings.Builder
	b.Grow(len(s))
	for _, r := range s {
		if r < utf8.RuneSelf {
			b.WriteByte(byte(r))
			continue
		}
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

// FoldTradToSimp maps Traditional Chinese characters to Simplified Chinese using
// the context-sensitive T2S phrase pass followed by the OpenCC-derived rune table.
func FoldTradToSimp(s string) string {
	if s == "" || isASCII(s) {
		return s
	}
	hasPhraseTrigger := false
	for _, r := range s {
		if r == '乾' || r == '覆' || r == '鍊' || r == '藉' || r == '瞭' {
			hasPhraseTrigger = true
			break
		}
	}
	text := s
	if hasPhraseTrigger {
		for i := range t2sPhrases {
			if strings.Contains(text, t2sPhrases[i][0]) {
				text = strings.ReplaceAll(text, t2sPhrases[i][0], t2sPhrases[i][1])
			}
		}
	}

	needsRuneMap := false
	for _, r := range text {
		if r < utf8.RuneSelf {
			continue
		}
		if _, ok := tradToSimpRune[r]; ok {
			needsRuneMap = true
			break
		}
	}
	if !needsRuneMap {
		return text
	}
	var b strings.Builder
	b.Grow(len(text))
	for _, r := range text {
		if r < utf8.RuneSelf {
			b.WriteByte(byte(r))
			continue
		}
		if simp, ok := tradToSimpRune[r]; ok {
			b.WriteRune(simp)
		} else {
			b.WriteRune(r)
		}
	}
	return b.String()
}

// NormalizeText applies fullwidth/compatibility folding, built-in Traditional->Simplified
// folding, and an optional custom normalizer (such as OpenCC).
func NormalizeText(raw string, custom func(string) string) string {
	folded := FoldFullwidth(raw)
	if folded == "" {
		return ""
	}
	folded = FoldTradToSimp(folded)
	if custom != nil {
		folded = FoldFullwidth(custom(folded))
	}
	return folded
}

// IsJunkPlaceholder reports whether raw is a common scraper placeholder string.
func IsJunkPlaceholder(raw string, custom func(string) string) bool {
	t := strings.ToLower(NormalizeText(raw, custom))
	switch t {
	case "",
		"未知", "未知作者", "佚名", "匿名", "无名", "网络作者",
		"暂无", "暂无简介", "暂无介绍",
		"无", "无简介",
		"n/a", "na", "null", "none", "nil", "unknown", "unknown author",
		"anonymous", "anon", "-", "--", "---":
		return true
	default:
		return false
	}
}

// CollapseMatchRunes lowercases s and normalizes punctuation/whitespace boundaries
// consistently across CJK and Latin scripts in single-pass O(N) time.
func CollapseMatchRunes(s string) string {
	if s == "" {
		return ""
	}
	if isASCII(s) {
		return collapseMatchASCII(s)
	}
	var b strings.Builder
	b.Grow(len(s))
	prevSpace := true
	prevCJK := false
	prevTechBase := false
	pendingSpace := false
	for _, r := range s {
		if r < utf8.RuneSelf {
			if r >= 'A' && r <= 'Z' {
				r += 'a' - 'A'
			}
			if (r == '+' || r == '#') && prevTechBase {
				b.WriteByte(byte(r))
				prevSpace = false
				prevCJK = false
				prevTechBase = true
				pendingSpace = false
				continue
			}
			if asciiCollapseSep[r] {
				if !prevSpace && !prevCJK {
					pendingSpace = true
				}
				prevSpace = true
				prevTechBase = false
				continue
			}
			if pendingSpace {
				b.WriteByte(' ')
				pendingSpace = false
			}
			b.WriteByte(byte(r))
			prevSpace = false
			prevCJK = false
			prevTechBase = IsASCIIAlnum(r)
			continue
		}
		r = unicode.ToLower(r)
		if unicode.IsSpace(r) || unicode.IsPunct(r) || unicode.IsSymbol(r) {
			if !prevSpace && !prevCJK {
				pendingSpace = true
			}
			prevSpace = true
			prevTechBase = false
			continue
		}
		isCJK := unicode.Is(unicode.Han, r) ||
			unicode.Is(unicode.Hiragana, r) ||
			unicode.Is(unicode.Katakana, r) ||
			unicode.Is(unicode.Hangul, r)
		if pendingSpace {
			if !isCJK {
				b.WriteByte(' ')
			}
			pendingSpace = false
		}
		b.WriteRune(r)
		prevSpace = false
		prevCJK = isCJK
		prevTechBase = false
	}
	return b.String()
}

func collapseMatchASCII(s string) string {
	// Zero-alloc fast check: true when s is already lowercase canonical match form.
	clean := true
	prevSpace := true
	prevTechBase := false
	for i := 0; i < len(s); i++ {
		c := s[i]
		if (c == '+' || c == '#') && prevTechBase {
			prevSpace = false
			prevTechBase = true
			continue
		}
		if c == ' ' {
			if prevSpace {
				clean = false
				break
			}
			prevSpace = true
			prevTechBase = false
			continue
		}
		if (c >= 'a' && c <= 'z') || (c >= '0' && c <= '9') {
			prevSpace = false
			prevTechBase = true
			continue
		}
		clean = false
		break
	}
	if clean && !prevSpace {
		return s
	}

	var out strings.Builder
	out.Grow(len(s))
	prevSpace = true
	prevTechBase = false
	pendingSpace := false
	for i := 0; i < len(s); i++ {
		c := s[i]
		if c >= 'A' && c <= 'Z' {
			c += 'a' - 'A'
		}
		if (c == '+' || c == '#') && prevTechBase {
			out.WriteByte(c)
			prevSpace = false
			prevTechBase = true
			pendingSpace = false
			continue
		}
		if asciiCollapseSep[c] {
			if !prevSpace {
				pendingSpace = true
			}
			prevSpace = true
			prevTechBase = false
			continue
		}
		if pendingSpace {
			out.WriteByte(' ')
			pendingSpace = false
		}
		out.WriteByte(c)
		prevSpace = false
		prevTechBase = (c >= 'a' && c <= 'z') || (c >= '0' && c <= '9')
	}
	return out.String()
}

// IsASCIIAlnum reports whether r is an ASCII letter or digit.
func IsASCIIAlnum(r rune) bool {
	return (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9')
}

// NormalizeTitleForMatch strips book marks, bracketed edition tags (preserving volume markers),
// edition tails, and punctuation/whitespace for cross-engine grouping and relevance matching.
func NormalizeTitleForMatch(title string, custom func(string) string) string {
	simp := NormalizeText(title, custom)
	if simp == "" {
		return ""
	}
	stripped := BookMarkReplacer.Replace(simp)

	withoutBrackets := stripped
	if strings.ContainsAny(stripped, "【[(（") {
		withoutBrackets = BracketBlockRe.ReplaceAllStringFunc(stripped, func(block string) string {
			var inner string
			runes := []rune(block)
			if len(runes) >= 2 {
				inner = strings.TrimSpace(string(runes[1 : len(runes)-1]))
			}
			if inner == "" {
				return " "
			}
			if CJKVolRe.MatchString(inner) || EnVolRe.MatchString(inner) || inner == "上" || inner == "中" || inner == "下" || inner == "全" {
				return " " + inner + " "
			}
			return " "
		})
	}

	candidate := strings.TrimSpace(withoutBrackets)
	if candidate == "" {
		candidate = strings.TrimSpace(BracketBlockRe.ReplaceAllString(stripped, " $1 "))
	}

	for range 2 {
		trimmed := strings.TrimSpace(EditionTailRe.ReplaceAllString(candidate, ""))
		trimmed = strings.TrimRight(trimmed, "-_.:· ")
		if trimmed == "" || trimmed == candidate {
			break
		}
		candidate = trimmed
	}

	candidate = EnVolWordRe.ReplaceAllString(candidate, "vol $1")
	return CollapseMatchRunes(candidate)
}

func lastNameFirstLangSupported(langCode string) bool {
	switch langCode {
	case "ar", "bo", "de", "en", "es", "fr", "hi", "it", "nl", "pl", "pt", "ru", "th", "tr", "uk":
		return true
	default:
		return false
	}
}

func isAuthorInitialWord(word string) bool {
	if len(word) < 2 {
		return false
	}
	runes := []rune(word)
	if len(runes)%2 != 0 {
		return false
	}
	for i := 0; i < len(runes); i += 2 {
		if !unicode.IsLetter(runes[i]) || runes[i+1] != '.' {
			return false
		}
	}
	return true
}

func isAuthorListConjunction(langCode, word, next string) bool {
	if next == "" {
		return false
	}
	switch langCode {
	case "bo", "en":
		return word == "and"
	case "de":
		return word == "und"
	case "es":
		if strings.HasPrefix(next, "i") || strings.HasPrefix(next, "I") ||
			strings.HasPrefix(next, "í") || strings.HasPrefix(next, "Í") ||
			strings.HasPrefix(next, "hi") || strings.HasPrefix(next, "Hi") ||
			strings.HasPrefix(next, "HI") || strings.HasPrefix(next, "hí") || strings.HasPrefix(next, "Hí") {
			return word == "e"
		}
		return word == "y"
	case "fr":
		return word == "et"
	case "hi":
		return word == "और"
	case "it", "pt":
		return word == "e"
	case "nl":
		return word == "en"
	case "pl":
		return word == "i"
	case "ru":
		return word == "и"
	case "tr":
		return word == "ve"
	case "uk":
		return word == "і"
	default:
		return false
	}
}

// IsLastNameFirst reports whether name represents one person written "Last, First"
// matching BookRoom-Reader `utils/book.ts:isLastNameFirst`.
func IsLastNameFirst(name, bookLang string) bool {
	langCode := strings.TrimSpace(bookLang)
	if i := strings.IndexByte(langCode, '-'); i >= 0 {
		langCode = langCode[:i]
	}
	langCode = strings.ToLower(langCode)
	if langCode == "" {
		langCode = "en"
	}
	if !lastNameFirstLangSupported(langCode) {
		return false
	}
	for _, r := range name {
		if r == '&' ||
			unicode.Is(unicode.Han, r) ||
			unicode.Is(unicode.Hiragana, r) ||
			unicode.Is(unicode.Katakana, r) ||
			unicode.Is(unicode.Hangul, r) {
			return false
		}
	}
	first, rest, hasComma := strings.Cut(name, ",")
	if !hasComma || strings.ContainsRune(rest, ',') {
		return false
	}
	lastWords := strings.Fields(first)
	givenWords := strings.Fields(rest)
	if len(lastWords) == 0 || len(lastWords) > 3 || len(givenWords) == 0 || len(givenWords) > 3 {
		return false
	}
	var words [6]string
	n := copy(words[:], lastWords)
	n += copy(words[n:], givenWords)
	for i := 0; i < n-1; i++ {
		if isAuthorListConjunction(langCode, words[i], words[i+1]) {
			return false
		}
	}
	return len(lastWords) == 1 || len(givenWords) == 1 || isAuthorInitialWord(givenWords[len(givenWords)-1])
}

// SplitAuthorSegments splits raw multi-author strings cleanly on separators and commas while keeping
// single "Last, First" author names intact (`BookRoom-Reader/workGrouping.ts:splitAuthorSegments`).
func SplitAuthorSegments(raw, lang string) []string {
	var out []string
	for _, part := range MultiSepRe.Split(raw, -1) {
		trimmed := strings.TrimSpace(part)
		if trimmed == "" {
			continue
		}
		if IsLastNameFirst(trimmed, lang) {
			out = append(out, trimmed)
			continue
		}
		for _, sub := range strings.Split(trimmed, ",") {
			if s := strings.TrimSpace(sub); s != "" {
				out = append(out, s)
			}
		}
	}
	return out
}

// NormalizeAuthorForMatchWithLang splits multi-author strings, strips labels/tags/roles, inverts
// "Last, First" names, and returns a canonical sorted match key separated by '|'.
func NormalizeAuthorForMatchWithLang(authors []string, lang string, custom func(string) string) string {
	if len(authors) == 0 {
		return ""
	}
	var parts []string
	for _, raw := range authors {
		if raw == "" || strings.ContainsAny(raw, "\r\n") || utf8.RuneCountInString(strings.TrimSpace(raw)) > 80 || IsJunkPlaceholder(raw, custom) {
			continue
		}
		for _, seg := range SplitAuthorSegments(raw, lang) {
			step := NormalizeText(seg, custom)
			if IsJunkPlaceholder(step, custom) {
				continue
			}
			step = strings.TrimSpace(AuthorLabelPrefixRe.ReplaceAllString(step, ""))
			step = strings.TrimSpace(AuthorTagRe.ReplaceAllString(step, ""))
			step = strings.TrimSpace(AuthorRoleRe.ReplaceAllString(step, ""))
			if IsJunkPlaceholder(step, custom) {
				continue
			}
			if IsLastNameFirst(step, lang) {
				if last, given, ok := strings.Cut(step, ","); ok {
					last, given = strings.TrimSpace(last), strings.TrimSpace(given)
					if last != "" && given != "" {
						step = given + " " + last
					}
				}
			}
			normed := CollapseMatchRunes(authorDotCommaReplacer.Replace(step))
			if normed == "" || utf8.RuneCountInString(normed) > 60 || IsJunkPlaceholder(normed, custom) {
				continue
			}
			if !slices.Contains(parts, normed) {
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

// NormalizeAuthorForMatch strips nationality/role tags and junk placeholders, inverts "Last, First"
// names, and returns a canonical sorted multi-author match key separated by '|'.
func NormalizeAuthorForMatch(authors []string, custom func(string) string) string {
	return NormalizeAuthorForMatchWithLang(authors, "", custom)
}

// NormalizeISBN validates an ISBN-10 or ISBN-13 (hyphens and spaces allowed) and returns
// the canonical 13-digit ISBN-13 string.
func NormalizeISBN(s string) (string, bool) {
	folded := FoldFullwidth(s)
	var b strings.Builder
	for _, r := range folded {
		switch {
		case r >= '0' && r <= '9':
			b.WriteRune(r)
		case r == 'x' || r == 'X':
			b.WriteByte('X')
		case r == '-' || r == ' ':
		default:
			return "", false
		}
	}
	d := b.String()
	switch len(d) {
	case 13:
		if (strings.HasPrefix(d, "978") || strings.HasPrefix(d, "979")) && !strings.Contains(d, "X") && isbn13Check(d[:12]) == d[12] {
			return d, true
		}
	case 10:
		if !strings.Contains(d[:9], "X") && isbn10Check(d[:9]) == d[9] {
			core := "978" + d[:9]
			return core + string(isbn13Check(core)), true
		}
	}
	return "", false
}

func isbn13Check(first12 string) byte {
	sum := 0
	for i := range 12 {
		w := 1
		if i%2 == 1 {
			w = 3
		}
		sum += int(first12[i]-'0') * w
	}
	return byte('0' + (10-sum%10)%10)
}

func isbn10Check(first9 string) byte {
	sum := 0
	for i := range 9 {
		sum += int(first9[i]-'0') * (10 - i)
	}
	c := (11 - sum%11) % 11
	if c == 10 {
		return 'X'
	}
	return byte('0' + c)
}

// ExtractVolumeMarker extracts normalized volume/part markers so distinct volumes never
// collapse into a single workKey.
func ExtractVolumeMarker(title string, seriesIndex *float64, custom func(string) string) string {
	simp := NormalizeText(title, custom)
	var markers []string
	if simp != "" {
		if m := CJKVolRe.FindString(simp); m != "" {
			markers = append(markers, strings.ReplaceAll(m, " ", ""))
		}
		if m := EnVolRe.FindStringSubmatch(simp); len(m) > 1 {
			markers = append(markers, "vol:"+strings.ToLower(m[1]))
		}
		if m := SplitPartRe.FindStringSubmatch(simp); len(m) > 2 {
			tok := m[1]
			if tok == "" {
				tok = m[2]
			}
			if tok != "" {
				markers = append(markers, "part:"+tok)
			}
		}
	}
	if seriesIndex != nil {
		markers = append(markers, "idx:"+strconv.FormatFloat(*seriesIndex, 'f', -1, 64))
	}
	return strings.Join(markers, "|")
}

// SplitSubtitle splits rawTitle into main title and subtitle only when a clear subtitle
// separator (`:`, `：`, `—`, `–`, ` - `) appears outside brackets and after at least 2 runes.
func SplitSubtitle(rawTitle string, custom func(string) string) (mainPart, subtitle string, hasSubtitle bool) {
	simp := NormalizeText(rawTitle, custom)
	if simp == "" {
		return "", "", false
	}
	runes := []rune(simp)
	depth := 0
	for i, r := range runes {
		switch r {
		case '(', '（', '[', '【', '《':
			depth++
		case ')', '）', ']', '】', '》':
			if depth > 0 {
				depth--
			}
		}
		if depth > 0 || i < 2 || i >= len(runes)-1 {
			continue
		}
		switch r {
		case ':', '：', '—', '–':
			left := strings.TrimSpace(string(runes[:i]))
			right := strings.TrimSpace(string(runes[i+1:]))
			if utf8.RuneCountInString(left) >= 2 && right != "" {
				return left, right, true
			}
		case '-':
			if runes[i-1] == ' ' && runes[i+1] == ' ' {
				left := strings.TrimSpace(string(runes[:i]))
				right := strings.TrimSpace(string(runes[i+1:]))
				if utf8.RuneCountInString(left) >= 2 && right != "" {
					return left, right, true
				}
			}
		}
	}
	return simp, "", false
}
