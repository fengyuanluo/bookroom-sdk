package protocol

// SubSourceKind classifies a source exposed by a BookRoom-compatible server.
type SubSourceKind string

const (
	SubSourceKindLibrary SubSourceKind = "library"
	SubSourceKindCatalog SubSourceKind = "catalog"
	SubSourceKindLegado  SubSourceKind = "legado"
	SubSourceKindOPDS    SubSourceKind = "opds"
	SubSourceKindCustom  SubSourceKind = "custom"
)

// IsValidSubSourceKind reports whether raw matches a known SubSourceKind.
func IsValidSubSourceKind(raw string) bool {
	switch SubSourceKind(raw) {
	case SubSourceKindLibrary, SubSourceKindCatalog, SubSourceKindLegado, SubSourceKindOPDS, SubSourceKindCustom:
		return true
	default:
		return false
	}
}

// SubSourceStatus classifies the operational availability state of a sub-source.
type SubSourceStatus string

const (
	SubSourceStatusActive      SubSourceStatus = "active"
	SubSourceStatusPaused      SubSourceStatus = "paused"
	SubSourceStatusDisabled    SubSourceStatus = "disabled"
	SubSourceStatusUnavailable SubSourceStatus = "unavailable"
)

// IsValidSubSourceStatus reports whether raw matches a known SubSourceStatus.
func IsValidSubSourceStatus(raw string) bool {
	switch SubSourceStatus(raw) {
	case SubSourceStatusActive, SubSourceStatusPaused, SubSourceStatusDisabled, SubSourceStatusUnavailable:
		return true
	default:
		return false
	}
}

// SubSource describes an upstream source or channel available for search or explore.
type SubSource struct {
	ID              string          `json:"id"`
	Name            string          `json:"name"`
	Group           string          `json:"group,omitempty"`
	Groups          []string        `json:"groups,omitempty"`
	Kind            SubSourceKind   `json:"kind"`
	Enabled         bool            `json:"enabled"`
	Status          SubSourceStatus `json:"status,omitempty"`
	DisabledReason  string          `json:"disabledReason,omitempty"`
	ChallengeKind   string          `json:"challengeKind,omitempty"`
	SupportsSearch  bool            `json:"supportsSearch"`
	SupportsExplore bool            `json:"supportsExplore"`
	Description     string          `json:"description,omitempty"`
	Formats         []string        `json:"formats,omitempty"`
	Weight          int             `json:"weight,omitempty"`
	HasLogin        bool            `json:"hasLogin,omitempty"`
}

// SubSourceListResponse is the response for GET /api/v1/sources.
type SubSourceListResponse struct {
	Items  []SubSource `json:"items"`
	Groups []string    `json:"groups,omitempty"`
	Total  int         `json:"total"`
}
