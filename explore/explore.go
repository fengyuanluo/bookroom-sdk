// Package explore implements Legado-E and legado-with-MD3 explore kind parsing,
// flexbox row/span layout calculation, pagination template substitution, and page cursors.
package explore

import (
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"math"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/fengyuanluo/bookroom-sdk/protocol"
)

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

type rawStyleJSON struct {
	LayoutFlexGrow         *float64 `json:"layout_flexGrow"`
	LayoutFlexShrink       *float64 `json:"layout_flexShrink"`
	LayoutAlignSelf        *string  `json:"layout_alignSelf"`
	LayoutJustifySelf      *string  `json:"layout_justifySelf"`
	LayoutFlexBasisPercent *float64 `json:"layout_flexBasisPercent"`
	LayoutWrapBefore       *bool    `json:"layout_wrapBefore"`
	Span                   *int     `json:"span"`
}

// UnmarshalJSON decodes a Legado ExploreKind JSON object leniently:
//   - null entries inside chars are filtered out
//   - omitted type defaults to "url"
//   - omitted style.layout_flexShrink defaults to 1
//   - omitted style.layout_flexBasisPercent defaults to -1
//   - omitted style.layout_alignSelf defaults to "auto"
func (k *RawKind) UnmarshalJSON(data []byte) error {
	var aux struct {
		Title    *string       `json:"title"`
		URL      *string       `json:"url"`
		Type     *string       `json:"type"`
		Action   *string       `json:"action"`
		Chars    []*string     `json:"chars"`
		Default  *string       `json:"default"`
		ViewName *string       `json:"viewName"`
		Style    *rawStyleJSON `json:"style"`
	}
	if err := json.Unmarshal(data, &aux); err != nil {
		return err
	}

	k.Title = derefString(aux.Title)
	k.URL = derefString(aux.URL)
	k.Type = strings.TrimSpace(derefString(aux.Type))
	if k.Type == "" {
		k.Type = string(protocol.ExploreKindURL)
	}
	k.Action = derefString(aux.Action)
	k.Default = derefString(aux.Default)
	k.ViewName = derefString(aux.ViewName)

	if aux.Chars != nil {
		filtered := make([]string, 0, len(aux.Chars))
		for _, ch := range aux.Chars {
			if ch != nil {
				filtered = append(filtered, *ch)
			}
		}
		k.Chars = filtered
	} else {
		k.Chars = nil
	}

	if aux.Style != nil {
		st := DefaultFlexChildStyle()
		if aux.Style.LayoutFlexGrow != nil {
			st.LayoutFlexGrow = *aux.Style.LayoutFlexGrow
		}
		if aux.Style.LayoutFlexShrink != nil {
			st.LayoutFlexShrink = *aux.Style.LayoutFlexShrink
		}
		if aux.Style.LayoutAlignSelf != nil && *aux.Style.LayoutAlignSelf != "" {
			st.LayoutAlignSelf = *aux.Style.LayoutAlignSelf
		}
		if aux.Style.LayoutJustifySelf != nil {
			st.LayoutJustifySelf = *aux.Style.LayoutJustifySelf
		}
		if aux.Style.LayoutFlexBasisPercent != nil {
			st.LayoutFlexBasisPercent = *aux.Style.LayoutFlexBasisPercent
		}
		if aux.Style.LayoutWrapBefore != nil {
			st.LayoutWrapBefore = *aux.Style.LayoutWrapBefore
		}
		if aux.Style.Span != nil {
			st.Span = *aux.Style.Span
		}
		k.Style = &st
	} else {
		k.Style = nil
	}
	return nil
}

func derefString(p *string) string {
	if p == nil {
		return ""
	}
	return *p
}

// ParseKinds parses Legado exploreUrl definitions in either JSON array format
// (with forgiving trailing-comma cleanup) or legacy `title::url` segments separated
// by `&&` or newlines.
func ParseKinds(raw string) ([]RawKind, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return nil, nil
	}
	if strings.HasPrefix(trimmed, "[") {
		cleaned := stripTrailingJSONCommas(trimmed)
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

// KindID generates a deterministic `ek_<16-hex>` identifier for a source's explore kind.
func KindID(sourceID string, index int, title, rawURL string) string {
	h := sha256.New()
	_, _ = fmt.Fprintf(h, "%s\x00%d\x00%s\x00%s", sourceID, index, title, rawURL)
	return "ek_" + hex.EncodeToString(h.Sum(nil)[:8])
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

	fillCurrentRowTail := func() {
		if len(currentRow) == 0 {
			return
		}
		remain := maxSpan - currentSpan
		if remain <= 0 {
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
		case style.LayoutWrapBefore || style.LayoutFlexBasisPercent >= 1.0:
			span = maxSpan
		case style.LayoutFlexBasisPercent > 0:
			span = int(math.Round(float64(maxSpan) * style.LayoutFlexBasisPercent))
			if span < 1 {
				span = 1
			} else if span > maxSpan {
				span = maxSpan
			}
		case style.LayoutFlexGrow > 0:
			span = 3
		default:
			span = 2
		}

		if (style.LayoutWrapBefore && len(currentRow) > 0) || (currentSpan+span > maxSpan) {
			fillCurrentRowTail()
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
		fillCurrentRowTail()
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
			if strings.EqualFold(inner, "js") || strings.EqualFold(inner, "/js") {
				continue
			}
			paged = true
			opts := strings.Split(inner, ",")
			if page > len(opts) {
				return "", true, true
			}
			b.WriteString(resolved[last:m[0]])
			b.WriteString(strings.TrimSpace(opts[page-1]))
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
	if err := json.Unmarshal(decoded, &payload); err != nil || payload.Page < 1 {
		return 0, "", false
	}
	return payload.Page, payload.Fingerprint, true
}
