package protocol

// ExploreMode describes how a server exposes discovery/browse catalogs.
type ExploreMode string

const (
	ExploreModeLibrary     ExploreMode = "library"
	ExploreModePassthrough ExploreMode = "passthrough"
	ExploreModeHybrid      ExploreMode = "hybrid"
)

// IsValidExploreMode reports whether raw matches a known ExploreMode.
func IsValidExploreMode(raw string) bool {
	switch ExploreMode(raw) {
	case ExploreModeLibrary, ExploreModePassthrough, ExploreModeHybrid:
		return true
	default:
		return false
	}
}

// ExploreKindType identifies the UI/interaction role of an explore kind item.
type ExploreKindType string

const (
	ExploreKindURL     ExploreKindType = "url"
	ExploreKindText    ExploreKindType = "text"
	ExploreKindButton  ExploreKindType = "button"
	ExploreKindToggle  ExploreKindType = "toggle"
	ExploreKindSelect  ExploreKindType = "select"
	ExploreKindSection ExploreKindType = "section"
)

// IsValidExploreKindType reports whether raw matches a known ExploreKindType.
func IsValidExploreKindType(raw string) bool {
	switch ExploreKindType(raw) {
	case ExploreKindURL, ExploreKindText, ExploreKindButton, ExploreKindToggle, ExploreKindSelect, ExploreKindSection:
		return true
	default:
		return false
	}
}

// FlexChildStyle mirrors Legado-E & legado-with-MD3 flexbox child layout rules
// alongside the computed 6-column grid span (1..6).
type FlexChildStyle struct {
	LayoutFlexGrow         float64 `json:"layout_flexGrow"`
	LayoutFlexShrink       float64 `json:"layout_flexShrink"`
	LayoutAlignSelf        string  `json:"layout_alignSelf,omitempty"`
	LayoutJustifySelf      string  `json:"layout_justifySelf,omitempty"`
	LayoutFlexBasisPercent float64 `json:"layout_flexBasisPercent"`
	LayoutWrapBefore       bool    `json:"layout_wrapBefore,omitempty"`
	Span                   int     `json:"span,omitempty"`
}

// ExploreKind is a single category, filter control, section header, or action button
// returned for a source's explore UI.
type ExploreKind struct {
	ID          string          `json:"id"`
	Title       string          `json:"title"`
	DisplayName string          `json:"displayName,omitempty"`
	Type        ExploreKindType `json:"type"`
	Interactive bool            `json:"interactive,omitempty"`
	HasAction   bool            `json:"hasAction,omitempty"`
	Chars       []string        `json:"chars,omitempty"`
	Default     string          `json:"default,omitempty"`
	Value       string          `json:"value,omitempty"`
	Error       string          `json:"error,omitempty"`
	Style       *FlexChildStyle `json:"style,omitempty"`
	FilterKey   string          `json:"filterKey,omitempty"`
	FilterValue string          `json:"filterValue,omitempty"`
}

// ExploreFilterOption is one selectable option inside an ExploreFilterGroup.
type ExploreFilterOption struct {
	Value string `json:"value"`
	Label string `json:"label"`
	Count int    `json:"count,omitempty"`
}

// ExploreFilterGroup represents a faceted filter group for library/hybrid explore modes.
type ExploreFilterGroup struct {
	Key     string                `json:"key"`
	Label   string                `json:"label"`
	Type    string                `json:"type,omitempty"`
	Options []ExploreFilterOption `json:"options"`
}

// ExploreSource summarizes a source participating in discovery/explore.
type ExploreSource struct {
	ID          string        `json:"id"`
	Name        string        `json:"name"`
	Group       string        `json:"group,omitempty"`
	Kind        SubSourceKind `json:"kind"`
	Description string        `json:"description,omitempty"`
	HasKinds    bool          `json:"hasKinds"`
	Kinds       []ExploreKind `json:"kinds,omitempty"`
}

// ExploreCatalogResponse is the response for GET /api/v1/explore/catalog.
type ExploreCatalogResponse struct {
	ProtocolVersion int                  `json:"protocolVersion"`
	Mode            ExploreMode          `json:"mode"`
	Sources         []ExploreSource      `json:"sources"`
	Filters         []ExploreFilterGroup `json:"filters,omitempty"`
}

// ExploreKindsResponse is the response for GET /api/v1/explore/sources/{sourceId}/kinds.
type ExploreKindsResponse struct {
	SourceID   string            `json:"sourceId"`
	SourceName string            `json:"sourceName"`
	Kinds      []ExploreKind     `json:"kinds"`
	Values     map[string]string `json:"values,omitempty"`
}

// ExploreActionRequest is the request body for POST /api/v1/explore/sources/{sourceId}/action.
type ExploreActionRequest struct {
	KindID string            `json:"kindId,omitempty"`
	Title  string            `json:"title,omitempty"`
	Value  string            `json:"value,omitempty"`
	Values map[string]string `json:"values,omitempty"`
}

// ExploreActionResponse is the response for POST /api/v1/explore/sources/{sourceId}/action.
type ExploreActionResponse struct {
	SourceID  string            `json:"sourceId"`
	Kinds     []ExploreKind     `json:"kinds,omitempty"`
	Values    map[string]string `json:"values,omitempty"`
	Refreshed bool              `json:"refreshed"`
	Message   string            `json:"message,omitempty"`
}
