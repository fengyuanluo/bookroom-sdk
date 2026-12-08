// Package explore implements Legado-E and legado-with-MD3 explore kind parsing,
// flexbox row/span layout calculation, pagination template substitution, and page cursors.
package explore

import (
	"bytes"
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	stdhash "hash"
	"io"
	"math"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/fengyuanluo/bookroom-sdk/protocol"
)

const maxExploreCursorPage = 100000

var (
	legacySepRe   = regexp.MustCompile(`(&&|\r?\n)+`)
	pageListTagRe = regexp.MustCompile(`<([^<>]+)>`)
)

// DefaultFlexChildStyle returns Legado's default flexbox child layout parameters.
func DefaultFlexChildStyle() protocol.FlexChildStyle {
	return protocol.FlexChildStyle{
		LayoutFlexGrow:         0,
		LayoutFlexShrink:       1,
		LayoutAlignSelf:        "auto",
		LayoutFlexBasisPercent: -1,
		LayoutWrapBefore:       false,
	}
}

// RawKind mirrors Legado-E / legado-with-MD3 ExploreKind rules before conversion to protocol.ExploreKind.
type RawKind struct {
	Title    string                   `json:"title"`
	URL      string                   `json:"url,omitempty"`
	Type     string                   `json:"type,omitempty"`
	Action   string                   `json:"action,omitempty"`
	Chars    []string                 `json:"chars,omitempty"`
	Default  string                   `json:"default,omitempty"`
	ViewName string                   `json:"viewName,omitempty"`
	Style    *protocol.FlexChildStyle `json:"style,omitempty"`
}

// EffectiveStyle returns Style if non-nil, otherwise DefaultFlexChildStyle().
func (k RawKind) EffectiveStyle() protocol.FlexChildStyle {
	if k.Style != nil {
		return *k.Style
	}
	return DefaultFlexChildStyle()
}

type flexScalar[T any] struct {
	set bool
	val T
}

func unmarshalFlex[T any](data []byte, typeName string, parseStr func(string) (T, bool, error), parseRaw func([]byte) (T, bool, error)) (T, bool, error) {
	var zero T
	trimmed := bytes.TrimSpace(data)
	if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) {
		return zero, false, nil
	}
	if trimmed[0] == '"' {
		var s string
		if err := json.Unmarshal(trimmed, &s); err != nil {
			return zero, false, err
		}
		return parseStr(s)
	}
	if v, ok, err := parseRaw(trimmed); err != nil {
		return zero, false, err
	} else if ok {
		return v, true, nil
	}
	return zero, false, fmt.Errorf("explore: cannot coerce %s into %s", string(trimmed), typeName)
}

func parseTrimmedScalar[T any](s string, parse func(string) (T, error)) (T, bool, error) {
	var zero T
	s = strings.TrimSpace(s)
	if s == "" {
		return zero, false, nil
	}
	v, err := parse(s)
	if err != nil {
		return zero, false, err
	}
	return v, true, nil
}

type flexString string

func (fs *flexString) UnmarshalJSON(data []byte) error {
	val, _, err := unmarshalFlex(data, "string",
		func(s string) (string, bool, error) { return s, true, nil },
		func(trimmed []byte) (string, bool, error) {
			switch {
			case bytes.Equal(trimmed, []byte("true")):
				return "true", true, nil
			case bytes.Equal(trimmed, []byte("false")):
				return "false", true, nil
			case trimmed[0] == '-' || (trimmed[0] >= '0' && trimmed[0] <= '9'):
				var num json.Number
				dec := json.NewDecoder(bytes.NewReader(trimmed))
				dec.UseNumber()
				if err := dec.Decode(&num); err == nil {
					var extra any
					if dec.Decode(&extra) == io.EOF {
						return num.String(), true, nil
					}
				}
			}
			return "", false, nil
		},
	)
	if err != nil {
		return err
	}
	*fs = flexString(val)
	return nil
}

type flexFloat64 struct{ flexScalar[float64] }

func (ff *flexFloat64) UnmarshalJSON(data []byte) error {
	val, ok, err := unmarshalFlex(data, "float",
		func(s string) (float64, bool, error) {
			return parseTrimmedScalar(s, func(t string) (float64, error) {
				v, err := strconv.ParseFloat(t, 64)
				if err != nil || math.IsNaN(v) || math.IsInf(v, 0) {
					return 0, fmt.Errorf("explore: invalid float string %q", t)
				}
				return v, nil
			})
		},
		func(trimmed []byte) (float64, bool, error) {
			var v float64
			if err := json.Unmarshal(trimmed, &v); err != nil {
				return 0, false, err
			}
			if math.IsNaN(v) || math.IsInf(v, 0) {
				return 0, false, errors.New("explore: invalid float value")
			}
			return v, true, nil
		},
	)
	if err != nil {
		return err
	}
	ff.set, ff.val = ok, val
	return nil
}

type flexInt struct{ flexScalar[int] }

func (fi *flexInt) UnmarshalJSON(data []byte) error {
	val, ok, err := unmarshalFlex(data, "int",
		func(s string) (int, bool, error) { return parseTrimmedScalar(s, strconv.Atoi) },
		func(trimmed []byte) (int, bool, error) {
			var v int
			if err := json.Unmarshal(trimmed, &v); err == nil {
				return v, true, nil
			}
			var f float64
			if err := json.Unmarshal(trimmed, &f); err == nil && !math.IsNaN(f) && !math.IsInf(f, 0) && math.Trunc(f) == f && f >= float64(math.MinInt) && f <= float64(math.MaxInt) {
				return int(f), true, nil
			}
			return 0, false, nil
		},
	)
	if err != nil {
		return err
	}
	fi.set, fi.val = ok, val
	return nil
}

type flexBool struct{ flexScalar[bool] }

func (fb *flexBool) UnmarshalJSON(data []byte) error {
	val, ok, err := unmarshalFlex(data, "bool",
		func(s string) (bool, bool, error) { return parseTrimmedScalar(s, strconv.ParseBool) },
		func(trimmed []byte) (bool, bool, error) {
			if bytes.Equal(trimmed, []byte("true")) {
				return true, true, nil
			}
			if bytes.Equal(trimmed, []byte("false")) {
				return false, true, nil
			}
			var n float64
			if err := json.Unmarshal(trimmed, &n); err == nil {
				if n == 0 {
					return false, true, nil
				}
				if n == 1 {
					return true, true, nil
				}
			}
			return false, false, nil
		},
	)
	if err != nil {
		return err
	}
	fb.set, fb.val = ok, val
	return nil
}

type rawStyleJSON struct {
	LayoutFlexGrow         *flexFloat64 `json:"layout_flexGrow"`
	LayoutFlexShrink       *flexFloat64 `json:"layout_flexShrink"`
	LayoutAlignSelf        *flexString  `json:"layout_alignSelf"`
	LayoutJustifySelf      *flexString  `json:"layout_justifySelf"`
	LayoutFlexBasisPercent *flexFloat64 `json:"layout_flexBasisPercent"`
	LayoutWrapBefore       *flexBool    `json:"layout_wrapBefore"`
	Span                   *flexInt     `json:"span"`
}

// UnmarshalJSON decodes a Legado ExploreKind JSON object leniently:
//   - null entries inside chars are filtered out
//   - scalar numbers/bools/strings are coerced where valid (matching GSON leniency)
//   - omitted type defaults to "url"
//   - omitted style.layout_flexShrink defaults to 1
//   - omitted style.layout_flexBasisPercent defaults to -1
//   - omitted style.layout_alignSelf defaults to "auto"
func (k *RawKind) UnmarshalJSON(data []byte) error {
	var aux struct {
		Title    *flexString   `json:"title"`
		URL      *flexString   `json:"url"`
		Type     *flexString   `json:"type"`
		Action   *flexString   `json:"action"`
		Chars    []*flexString `json:"chars"`
		Default  *flexString   `json:"default"`
		ViewName *flexString   `json:"viewName"`
		Style    *rawStyleJSON `json:"style"`
	}
	if err := json.Unmarshal(data, &aux); err != nil {
		return err
	}

	k.Title = derefFlexString(aux.Title)
	k.URL = derefFlexString(aux.URL)
	k.Type = strings.TrimSpace(derefFlexString(aux.Type))
	if k.Type == "" {
		k.Type = string(protocol.ExploreKindURL)
	}
	k.Action = derefFlexString(aux.Action)
	k.Default = derefFlexString(aux.Default)
	k.ViewName = derefFlexString(aux.ViewName)

	if aux.Chars != nil {
		filtered := make([]string, 0, len(aux.Chars))
		for _, ch := range aux.Chars {
			if ch != nil {
				filtered = append(filtered, string(*ch))
			}
		}
		k.Chars = filtered
	} else {
		k.Chars = nil
	}

	if aux.Style != nil {
		st := DefaultFlexChildStyle()
		if aux.Style.LayoutFlexGrow != nil && aux.Style.LayoutFlexGrow.set {
			st.LayoutFlexGrow = aux.Style.LayoutFlexGrow.val
		}
		if aux.Style.LayoutFlexShrink != nil && aux.Style.LayoutFlexShrink.set {
			st.LayoutFlexShrink = aux.Style.LayoutFlexShrink.val
		}
		if aux.Style.LayoutAlignSelf != nil && string(*aux.Style.LayoutAlignSelf) != "" {
			st.LayoutAlignSelf = string(*aux.Style.LayoutAlignSelf)
		}
		if aux.Style.LayoutJustifySelf != nil {
			st.LayoutJustifySelf = string(*aux.Style.LayoutJustifySelf)
		}
		if aux.Style.LayoutFlexBasisPercent != nil && aux.Style.LayoutFlexBasisPercent.set {
			st.LayoutFlexBasisPercent = aux.Style.LayoutFlexBasisPercent.val
		}
		if aux.Style.LayoutWrapBefore != nil && aux.Style.LayoutWrapBefore.set {
			st.LayoutWrapBefore = aux.Style.LayoutWrapBefore.val
		}
		if aux.Style.Span != nil && aux.Style.Span.set {
			st.Span = aux.Style.Span.val
		}
		k.Style = &st
	} else {
		k.Style = nil
	}
	return nil
}

func derefFlexString(p *flexString) string {
	if p == nil {
		return ""
	}
	return string(*p)
}

// ParseKinds parses Legado exploreUrl definitions in either JSON array format
// (with forgiving JS comment stripping, single quotes, unquoted keys, trailing commas,
// and GSON-style scalar coercion) or legacy `title::url` segments separated by `&&` or newlines.
func ParseKinds(raw string) ([]RawKind, error) {
	trimmed := strings.TrimSpace(strings.TrimPrefix(raw, "\uFEFF"))
	if trimmed == "" {
		return nil, nil
	}
	if looksLikeJSONArray(trimmed) {
		cleaned := normalizeLenientJSON(trimmed)
		var kinds []RawKind
		if err := json.Unmarshal([]byte(cleaned), &kinds); err != nil {
			return nil, fmt.Errorf("explore: decode kinds JSON: %w", err)
		}
		return kinds, nil
	}

	segments := legacySepRe.Split(trimmed, -1)
	kinds := make([]RawKind, 0, len(segments))
	for _, seg := range segments {
		seg = strings.TrimSpace(seg)
		if seg == "" {
			continue
		}
		title, rawURL, _ := strings.Cut(seg, "::")
		kinds = append(kinds, RawKind{
			Title: strings.TrimSpace(title),
			URL:   strings.TrimSpace(rawURL),
			Type:  string(protocol.ExploreKindURL),
		})
	}
	return kinds, nil
}

func looksLikeJSONArray(s string) bool {
	i := 0
	for i < len(s) {
		ch := s[i]
		if ch == ' ' || ch == '\t' || ch == '\n' || ch == '\r' {
			i++
			continue
		}
		if ch == '/' && i+1 < len(s) {
			if s[i+1] == '/' {
				i += 2
				for i < len(s) && s[i] != '\n' {
					i++
				}
				continue
			}
			if s[i+1] == '*' {
				i += 2
				for i+1 < len(s) && !(s[i] == '*' && s[i+1] == '/') {
					i++
				}
				if i+1 < len(s) {
					i += 2
				} else {
					i = len(s)
				}
				continue
			}
		}
		return ch == '['
	}
	return false
}

func normalizeLenientJSON(src string) string {
	step1 := stripCommentsAndNormalizeQuotes(src)
	step2 := quoteUnquotedJSONKeys(step1)
	return stripTrailingJSONCommas(step2)
}

func stripCommentsAndNormalizeQuotes(src string) string {
	var b strings.Builder
	b.Grow(len(src))
	var quote byte
	escaped := false

	for i := 0; i < len(src); i++ {
		ch := src[i]
		if quote != 0 {
			if escaped {
				if ch == '\'' {
					b.WriteByte('\'')
				} else {
					b.WriteByte('\\')
					b.WriteByte(ch)
				}
				escaped = false
				continue
			}
			if ch == '\\' {
				escaped = true
				continue
			}
			if ch == quote {
				b.WriteByte('"')
				quote = 0
				continue
			}
			if quote == '\'' && ch == '"' {
				b.WriteString(`\"`)
				continue
			}
			b.WriteByte(ch)
			continue
		}

		if ch == '/' && i+1 < len(src) {
			if src[i+1] == '/' {
				i += 2
				for i < len(src) && src[i] != '\n' {
					i++
				}
				if i < len(src) && src[i] == '\n' {
					b.WriteByte('\n')
				}
				continue
			}
			if src[i+1] == '*' {
				i += 2
				for i+1 < len(src) && !(src[i] == '*' && src[i+1] == '/') {
					i++
				}
				if i+1 < len(src) {
					i++
				}
				b.WriteByte(' ')
				continue
			}
		}
		if ch == '"' || ch == '\'' {
			quote = ch
			b.WriteByte('"')
			continue
		}
		b.WriteByte(ch)
	}
	if escaped {
		b.WriteByte('\\')
	}
	return b.String()
}

func quoteUnquotedJSONKeys(src string) string {
	var b strings.Builder
	b.Grow(len(src))
	inString := false
	escaped := false
	afterBraceOrComma := false

	for i := 0; i < len(src); i++ {
		ch := src[i]
		if inString {
			b.WriteByte(ch)
			if escaped {
				escaped = false
			} else if ch == '\\' {
				escaped = true
			} else if ch == '"' {
				inString = false
			}
			continue
		}

		if ch == '"' {
			inString = true
			afterBraceOrComma = false
			b.WriteByte(ch)
			continue
		}
		if ch == ' ' || ch == '\t' || ch == '\n' || ch == '\r' {
			b.WriteByte(ch)
			continue
		}
		if ch == '{' || ch == ',' {
			afterBraceOrComma = true
			b.WriteByte(ch)
			continue
		}
		if afterBraceOrComma && isJSONIdentStart(ch) {
			j := i + 1
			for j < len(src) && isJSONIdentPart(src[j]) {
				j++
			}
			k := j
			for k < len(src) && (src[k] == ' ' || src[k] == '\t' || src[k] == '\n' || src[k] == '\r') {
				k++
			}
			if k < len(src) && src[k] == ':' {
				b.WriteByte('"')
				b.WriteString(src[i:j])
				b.WriteByte('"')
				i = j - 1
				afterBraceOrComma = false
				continue
			}
		}
		afterBraceOrComma = false
		b.WriteByte(ch)
	}
	return b.String()
}

func isJSONIdentStart(ch byte) bool {
	return (ch >= 'a' && ch <= 'z') || (ch >= 'A' && ch <= 'Z') || ch == '_' || ch == '$'
}

func isJSONIdentPart(ch byte) bool {
	return isJSONIdentStart(ch) || (ch >= '0' && ch <= '9') || ch == '-'
}

// stripTrailingJSONCommas removes trailing commas before `]` and `}` outside JSON strings.
func stripTrailingJSONCommas(src string) string {
	var b strings.Builder
	b.Grow(len(src))
	inString := false
	escaped := false

	for i := 0; i < len(src); i++ {
		ch := src[i]
		if inString {
			b.WriteByte(ch)
			if escaped {
				escaped = false
			} else if ch == '\\' {
				escaped = true
			} else if ch == '"' {
				inString = false
			}
			continue
		}

		if ch == '"' {
			inString = true
			b.WriteByte(ch)
			continue
		}

		if ch == ',' {
			j := i + 1
			for j < len(src) && (src[j] == ' ' || src[j] == '\t' || src[j] == '\n' || src[j] == '\r') {
				j++
			}
			if j < len(src) && (src[j] == ']' || src[j] == '}') {
				continue
			}
		}

		b.WriteByte(ch)
	}
	return b.String()
}

// KindID generates a deterministic `ek_<16-hex>` identifier for a source's explore kind
// using length-prefixed SHA-256 hashing over (sourceID, title, rawURL).
// The index parameter is retained for backward source compatibility and ignored so rule
// insertions/reordering do not invalidate existing kindIds.
func KindID(sourceID string, _ int, title, rawURL string) string {
	return StableKindID(sourceID, title, rawURL)
}

// StableKindID generates a deterministic `ek_<16-hex>` identifier for a source's explore kind
// using length-prefixed SHA-256 hashing over (sourceID, title, rawURL).
func StableKindID(sourceID, title, rawURL string) string {
	h := sha256.New()
	writeLenPrefixed(h, sourceID)
	writeLenPrefixed(h, title)
	writeLenPrefixed(h, rawURL)
	return "ek_" + hex.EncodeToString(h.Sum(nil)[:8])
}

func writeLenPrefixed(h stdhash.Hash, s string) {
	var lenBuf [8]byte
	binary.BigEndian.PutUint64(lenBuf[:], uint64(len(s)))
	_, _ = h.Write(lenBuf[:])
	_, _ = h.Write([]byte(s))
}

// ResolveLiteralViewName extracts the unquoted label from literal Legado viewName expressions
// matching MD3 `parseLiteralViewName` (rune length in 3..19, wrapped in single quotes).
func ResolveLiteralViewName(viewName string) (string, bool) {
	if viewName == "" {
		return "", false
	}
	rc := utf8.RuneCountInString(viewName)
	if rc >= 3 && rc <= 19 && strings.HasPrefix(viewName, "'") && strings.HasSuffix(viewName, "'") {
		return viewName[1 : len(viewName)-1], true
	}
	return "", false
}

// KindSpan pairs an ExploreKind with its computed grid column span inside a row.
type KindSpan struct {
	Kind protocol.ExploreKind
	Span int
}

// CalculateFlexRows groups explore kinds into rows summing to maxSpan (default 6),
// matching legado-with-MD3's `calculateExploreKindRows` algorithm.
func CalculateFlexRows(kinds []protocol.ExploreKind, maxSpan int) [][]KindSpan {
	if maxSpan <= 0 {
		maxSpan = 6
	}
	if len(kinds) == 0 {
		return nil
	}

	var rows [][]KindSpan
	var currentRow []KindSpan
	currentSpan := 0

	fillCurrentRowTail := func(isTail bool) {
		if len(currentRow) == 0 {
			return
		}
		remain := maxSpan - currentSpan
		if remain <= 0 {
			return
		}
		if isTail && currentSpan*2 < maxSpan {
			return
		}
		allSame := len(currentRow) > 1
		if allSame {
			firstSpan := currentRow[0].Span
			for _, item := range currentRow[1:] {
				if item.Span != firstSpan {
					allSame = false
					break
				}
			}
		}
		if allSame && len(currentRow) > 1 {
			addEach := remain / len(currentRow)
			extra := remain % len(currentRow)
			for i := range currentRow {
				add := addEach
				if extra > 0 {
					add++
					extra--
				}
				currentRow[i].Span += add
			}
		} else {
			currentRow[len(currentRow)-1].Span += remain
		}
		currentSpan += remain
	}

	for _, kind := range kinds {
		style := DefaultFlexChildStyle()
		if kind.Style != nil {
			style = *kind.Style
		}

		var span int
		switch {
		case style.Span >= 1 && style.Span <= maxSpan:
			span = style.Span
		case style.LayoutWrapBefore || style.LayoutFlexBasisPercent >= 1.0:
			span = maxSpan
		case style.LayoutFlexBasisPercent > 0:
			span = int(math.Round(float64(maxSpan) * style.LayoutFlexBasisPercent))
		case style.LayoutFlexGrow > 0:
			span = int(math.Round(float64(maxSpan) * 0.5))
		default:
			span = int(math.Round(float64(maxSpan) / 3.0))
		}
		if span < 1 {
			span = 1
		} else if span > maxSpan {
			span = maxSpan
		}

		if len(currentRow) > 0 && (style.LayoutWrapBefore || currentSpan+span > maxSpan) {
			fillCurrentRowTail(false)
			rows = append(rows, currentRow)
			currentRow = nil
			currentSpan = 0
		}

		currentRow = append(currentRow, KindSpan{Kind: kind, Span: span})
		currentSpan += span
		if currentSpan >= maxSpan {
			rows = append(rows, currentRow)
			currentRow = nil
			currentSpan = 0
		}
	}

	if len(currentRow) > 0 {
		fillCurrentRowTail(true)
		rows = append(rows, currentRow)
	}
	return rows
}

// ToProtocolKinds converts raw Legado explore rules into wire-ready protocol.ExploreKind items
// with deterministic IDs, resolved values/display names, error extraction, section detection,
// and computed 6-column spans attached to Style.Span.
func ToProtocolKinds(sourceID string, raw []RawKind, values map[string]string, displayNames map[string]string) []protocol.ExploreKind {
	if len(raw) == 0 {
		return []protocol.ExploreKind{}
	}
	out := make([]protocol.ExploreKind, len(raw))
	for i, rk := range raw {
		id := KindID(sourceID, i, rk.Title, rk.URL)
		errMsg := detectExploreKindError(rk.Title, rk.URL)

		kindType := protocol.ExploreKindType(strings.ToLower(strings.TrimSpace(rk.Type)))
		if kindType == "" {
			kindType = protocol.ExploreKindURL
		}
		if kindType == protocol.ExploreKindURL && strings.TrimSpace(rk.URL) == "" && errMsg == "" {
			kindType = protocol.ExploreKindSection
		}

		displayName := resolveKindDisplayName(id, rk, displayNames)
		value := resolveKindValue(id, kindType, rk, values)
		hasAction := strings.TrimSpace(rk.Action) != ""
		interactive := kindType == protocol.ExploreKindText ||
			kindType == protocol.ExploreKindButton ||
			kindType == protocol.ExploreKindToggle ||
			kindType == protocol.ExploreKindSelect

		style := rk.EffectiveStyle()
		var chars []string
		if len(rk.Chars) > 0 {
			chars = append([]string(nil), rk.Chars...)
		}

		out[i] = protocol.ExploreKind{
			ID:          id,
			Title:       rk.Title,
			DisplayName: displayName,
			Type:        kindType,
			Interactive: interactive,
			HasAction:   hasAction,
			Chars:       chars,
			Default:     rk.Default,
			Value:       value,
			Error:       errMsg,
			Style:       &style,
		}
	}

	rows := CalculateFlexRows(out, 6)
	idx := 0
	for _, row := range rows {
		for _, item := range row {
			if idx < len(out) && out[idx].Style != nil {
				out[idx].Style.Span = item.Span
			}
			idx++
		}
	}
	return out
}

func detectExploreKindError(title, rawURL string) string {
	trimmedTitle := strings.TrimSpace(title)
	if len(trimmedTitle) >= 6 && strings.EqualFold(trimmedTitle[:6], "ERROR:") {
		if strings.TrimSpace(rawURL) != "" {
			return rawURL
		}
		return title
	}
	if strings.Contains(rawURL, "Exception") {
		return rawURL
	}
	if strings.Contains(title, "Exception") {
		return title
	}
	return ""
}

func resolveKindDisplayName(id string, rk RawKind, displayNames map[string]string) string {
	if displayNames != nil {
		if dn := displayNames[id]; dn != "" {
			return dn
		}
		if dn := displayNames[rk.Title]; dn != "" {
			return dn
		}
	}
	if lit, ok := ResolveLiteralViewName(rk.ViewName); ok {
		return lit
	}
	return rk.Title
}

func resolveKindValue(id string, kindType protocol.ExploreKindType, rk RawKind, values map[string]string) string {
	if values != nil {
		if v, ok := values[id]; ok {
			if v != "" || (kindType != protocol.ExploreKindToggle && kindType != protocol.ExploreKindSelect) {
				return v
			}
		}
		if v, ok := values[rk.Title]; ok {
			if v != "" || (kindType != protocol.ExploreKindToggle && kindType != protocol.ExploreKindSelect) {
				return v
			}
		}
	}
	if rk.Default != "" {
		return rk.Default
	}
	if (kindType == protocol.ExploreKindToggle || kindType == protocol.ExploreKindSelect) && len(rk.Chars) > 0 {
		return rk.Chars[0]
	}
	return ""
}

// ApplyPageTemplate resolves Legado pagination syntax on rawURL:
//   - `<opt1,opt2,opt3>` selects the 1-indexed page option and returns exhausted=true when page > len(opts)
//   - `{{page}}` substitutes the 1-indexed page number (paged=true)
//   - For static URLs without `<...>` or `{{page}}` when page > 1:
//     sets/appends query param pageParam=page when pageParam != "", otherwise returns exhausted=true
func ApplyPageTemplate(rawURL string, page int, pageParam string) (resolved string, paged bool, exhausted bool) {
	if page < 1 {
		page = 1
	}
	if strings.TrimSpace(rawURL) == "" {
		return "", false, page > 1
	}

	resolved = rawURL
	matches := pageListTagRe.FindAllStringSubmatchIndex(resolved, -1)
	if len(matches) > 0 {
		var b strings.Builder
		last := 0
		for _, m := range matches {
			inner := resolved[m[2]:m[3]]
			if !isPageListToken(inner) {
				continue
			}
			paged = true
			opts := strings.Split(inner, ",")
			idx := page - 1
			if idx >= len(opts) {
				lastOpt := strings.TrimSpace(opts[len(opts)-1])
				hasTemplatePage := strings.Contains(lastOpt, "{{page}}") ||
					strings.Contains(resolved[:m[0]], "{{page}}") ||
					strings.Contains(resolved[m[1]:], "{{page}}")
				if !hasTemplatePage {
					return "", true, true
				}
				idx = len(opts) - 1
			}
			b.WriteString(resolved[last:m[0]])
			b.WriteString(strings.TrimSpace(opts[idx]))
			last = m[1]
		}
		if paged {
			b.WriteString(resolved[last:])
			resolved = b.String()
		}
	}

	if strings.Contains(resolved, "{{page}}") {
		resolved = strings.ReplaceAll(resolved, "{{page}}", strconv.Itoa(page))
		paged = true
	}

	if !paged && page > 1 {
		param := strings.TrimSpace(pageParam)
		if param == "" {
			return "", false, true
		}
		return withQueryParam(resolved, param, strconv.Itoa(page)), true, false
	}

	return resolved, paged, false
}

func isPageListToken(inner string) bool {
	if !strings.Contains(inner, ",") {
		return false
	}
	trimmed := strings.TrimSpace(inner)
	if trimmed == "" {
		return false
	}
	if strings.HasPrefix(trimmed, "/") || strings.HasPrefix(trimmed, "!") || strings.HasPrefix(trimmed, "?") || strings.HasSuffix(trimmed, "/") {
		return false
	}
	if strings.EqualFold(trimmed, "js") || strings.EqualFold(trimmed, "/js") {
		return false
	}
	// Ignore XML/HTML tags whose attribute values happen to contain commas, e.g. <div class="a,b">.
	firstComma := strings.IndexByte(trimmed, ',')
	prefix := trimmed[:firstComma]
	if idx := strings.IndexAny(prefix, " \t\r\n"); idx > 0 && strings.Contains(prefix[idx:], "=") {
		return false
	}
	return true
}

func withQueryParam(rawURL, param, value string) string {
	base, fragment, hasFragment := strings.Cut(rawURL, "#")
	escParam := url.QueryEscape(param)
	escValue := url.QueryEscape(value)

	re := regexp.MustCompile(`([?&])` + regexp.QuoteMeta(escParam) + `=[^&]*`)
	var updated string
	if re.MatchString(base) {
		updated = re.ReplaceAllString(base, "${1}"+escParam+"="+escValue)
	} else if !strings.Contains(base, "?") {
		updated = base + "?" + escParam + "=" + escValue
	} else if strings.HasSuffix(base, "?") || strings.HasSuffix(base, "&") {
		updated = base + escParam + "=" + escValue
	} else {
		updated = base + "&" + escParam + "=" + escValue
	}
	if hasFragment {
		return updated + "#" + fragment
	}
	return updated
}

type pageCursorPayload struct {
	Page        int    `json:"p"`
	Fingerprint string `json:"f,omitempty"`
}

// EncodePageCursor encodes a 1-indexed page number and optional fingerprint into a URL-safe base64 token.
func EncodePageCursor(page int, fingerprint string) string {
	if page < 1 {
		page = 1
	}
	raw, _ := json.Marshal(pageCursorPayload{
		Page:        page,
		Fingerprint: fingerprint,
	})
	return base64.RawURLEncoding.EncodeToString(raw)
}

// DecodePageCursor decodes a cursor created by EncodePageCursor.
func DecodePageCursor(cursor string) (page int, fingerprint string, ok bool) {
	trimmed := strings.TrimSpace(cursor)
	if trimmed == "" {
		return 0, "", false
	}
	decoded, err := base64.RawURLEncoding.DecodeString(trimmed)
	if err != nil {
		decoded, err = base64.URLEncoding.DecodeString(trimmed)
		if err != nil {
			return 0, "", false
		}
	}
	var payload pageCursorPayload
	if err := json.Unmarshal(decoded, &payload); err != nil || payload.Page < 1 || payload.Page > maxExploreCursorPage {
		return 0, "", false
	}
	return payload.Page, payload.Fingerprint, true
}
