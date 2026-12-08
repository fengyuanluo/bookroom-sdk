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
const NormalizerVersion = "textnorm/v1"

var (
	BracketBlockRe      = regexp.MustCompile(`[【\[（(]([^】\]）)]*)[】\]）)]`)
	CJKVolRe            = regexp.MustCompile(`第\s*[0-9一二三四五六七八九十百千万两]+\s*[部卷册冊集回季]`)
	EnVolRe             = regexp.MustCompile(`(?i)\b(?:vol\.?|volume|book|part|pt\.?)\s*([0-9]+|[ivxlcdm]+)\b`)
	EnVolWordRe         = regexp.MustCompile(`(?i)\b(?:vol\.?|volume)\s*([0-9]+|[ivxlcdm]+)\b`)
	SplitPartRe         = regexp.MustCompile(`(?:[（(]([上中下])[）)]|\s([上中下])[册部卷]?$)`)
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
// the built-in OpenCC-derived rune table.
func FoldTradToSimp(s string) string {
	if s == "" || isASCII(s) {
		return s
	}
	changed := false
	for _, r := range s {
		if r < utf8.RuneSelf {
			continue
		}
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
			if CJKVolRe.MatchString(inner) || EnVolRe.MatchString(inner) || inner == "上" || inner == "中" || inner == "下" {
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

// NormalizeAuthorForMatch strips nationality/role tags and junk placeholders and returns a
// canonical sorted multi-author match key separated by '|'.
func NormalizeAuthorForMatch(authors []string, custom func(string) string) string {
	if len(authors) == 0 {
		return ""
	}
	var parts []string
	for _, raw := range authors {
		if IsJunkPlaceholder(raw, custom) {
			continue
		}
		for _, seg := range MultiSepRe.Split(raw, -1) {
			simp := NormalizeText(seg, custom)
			simp = AuthorTagRe.ReplaceAllString(simp, "")
			simp = AuthorRoleRe.ReplaceAllString(simp, "")
			simp = strings.TrimSpace(simp)
			if IsJunkPlaceholder(simp, custom) {
				continue
			}
			normed := CollapseMatchRunes(simp)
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
