// Package protocol defines the canonical HTTP and NDJSON wire types shared by
// BookRoom, bookroom-search, and third-party search/explore providers.
package protocol

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"
)

// ProtocolVersion is the current wire contract version.
const ProtocolVersion = 1

// BookFormat identifies a canonical ebook or comic container format.
type BookFormat string

const (
	BookFormatEPUB BookFormat = "EPUB"
	BookFormatPDF  BookFormat = "PDF"
	BookFormatMOBI BookFormat = "MOBI"
	BookFormatAZW  BookFormat = "AZW"
	BookFormatAZW3 BookFormat = "AZW3"
	BookFormatCBZ  BookFormat = "CBZ"
	BookFormatCBR  BookFormat = "CBR"
	BookFormatFB2  BookFormat = "FB2"
	BookFormatFBZ  BookFormat = "FBZ"
	BookFormatTXT  BookFormat = "TXT"
	BookFormatMD   BookFormat = "MD"
)

// IsValidBookFormat reports whether raw matches one of the canonical BookFormat enum values.
func IsValidBookFormat(raw string) bool {
	switch BookFormat(raw) {
	case BookFormatEPUB, BookFormatPDF, BookFormatMOBI,
		BookFormatAZW, BookFormatAZW3, BookFormatCBZ,
		BookFormatCBR, BookFormatFB2, BookFormatFBZ,
		BookFormatTXT, BookFormatMD:
		return true
	default:
		return false
	}
}

// ParseBookFormat normalizes a format name (e.g. "epub" or "EPUB") to a canonical BookFormat.
func ParseBookFormat(raw string) (BookFormat, bool) {
	norm := strings.ToUpper(strings.TrimSpace(strings.TrimPrefix(raw, ".")))
	if !IsValidBookFormat(norm) {
		return "", false
	}
	return BookFormat(norm), true
}

// WorkType classifies the publication nature of a book or work.
type WorkType string

const (
	WorkTypeUnknown   WorkType = "unknown"
	WorkTypePublished WorkType = "published"
	WorkTypeWebnovel  WorkType = "webnovel"
	WorkTypeComic     WorkType = "comic"
	WorkTypeDocument  WorkType = "document"
)

// IsValidWorkType reports whether raw matches a supported WorkType enum value.
func IsValidWorkType(raw string) bool {
	switch WorkType(raw) {
	case WorkTypeUnknown, WorkTypePublished, WorkTypeWebnovel, WorkTypeComic, WorkTypeDocument:
		return true
	default:
		return false
	}
}

// IsValidReadingStatus reports whether raw matches a supported BookRoom reading status.
func IsValidReadingStatus(raw string) bool {
	switch raw {
	case "unread", "reading", "finished", "abandoned":
		return true
	default:
		return false
	}
}

// CandidateTier classifies availability of a search candidate.
type CandidateTier string

const (
	TierCached CandidateTier = "cached"
	TierFile   CandidateTier = "file"
	TierOnline CandidateTier = "online"
)

// SourceKind classifies the underlying upstream content type.
type SourceKind string

const (
	SourceKindText    SourceKind = "text"
	SourceKindManga   SourceKind = "manga"
	SourceKindFile    SourceKind = "file"
	SourceKindCatalog SourceKind = "catalog"
)

// Canonical RFC 9457 machine-readable error codes.
const (
	ProblemCodeBadRequest                   = "bad_request"
	ProblemCodeValidationFailed             = "validation_failed"
	ProblemCodeUnauthorized                 = "unauthorized"
	ProblemCodeForbidden                    = "forbidden"
	ProblemCodeNotFound                     = "not_found"
	ProblemCodeConflict                     = "conflict"
	ProblemCodeIdempotencyConflict          = "idempotency_conflict"
	ProblemCodeTooLarge                     = "too_large"
	ProblemCodeUnsupportedMedia             = "unsupported_media_type"
	ProblemCodeTimeout                      = "timeout"
	ProblemCodeRateLimited                  = "rate_limited"
	ProblemCodeFloodWait                    = "flood_wait"
	ProblemCodeQuotaExhausted               = "quota_exhausted"
	ProblemCodeAuthRequired                 = "auth_required"
	ProblemCodeSessionExpired               = "session_expired"
	ProblemCodeChallengeRequired            = "challenge_required"
	ProblemCodeUnsupportedBrowserCapability = "unsupported_browser_capability"
	ProblemCodeUpstreamError                = "upstream_error"
	ProblemCodeSSRFBlocked                  = "ssrf_blocked"
	ProblemCodeArchiveEncrypted             = "archive_encrypted"
	ProblemCodeArchiveNoBook                = "archive_no_book"
	ProblemCodeArchiveBomb                  = "archive_bomb"
	ProblemCodeSourceDisabled               = "source_disabled"
	ProblemCodeSourceNotReady               = "source_not_ready"
	ProblemCodeCheckTaskRunning             = "check_task_running"
	ProblemCodeScriptFailed                 = "script_failed"
	ProblemCodePartialAborted               = "partial_aborted"
	ProblemCodeCanceled                     = "canceled"
	ProblemCodeNotScheduled                 = "not_scheduled"
	ProblemCodeNotImplemented               = "not_implemented"
	ProblemCodeInternalError                = "internal_error"
)

// IsValidProblemCode reports whether raw matches one of the canonical ProblemCode values.
func IsValidProblemCode(raw string) bool {
	switch raw {
	case ProblemCodeBadRequest, ProblemCodeValidationFailed, ProblemCodeUnauthorized,
		ProblemCodeForbidden, ProblemCodeNotFound, ProblemCodeConflict,
		ProblemCodeIdempotencyConflict, ProblemCodeTooLarge, ProblemCodeUnsupportedMedia,
		ProblemCodeTimeout, ProblemCodeRateLimited, ProblemCodeFloodWait,
		ProblemCodeQuotaExhausted, ProblemCodeAuthRequired, ProblemCodeSessionExpired,
		ProblemCodeChallengeRequired, ProblemCodeUnsupportedBrowserCapability,
		ProblemCodeUpstreamError, ProblemCodeSSRFBlocked, ProblemCodeArchiveEncrypted,
		ProblemCodeArchiveNoBook, ProblemCodeArchiveBomb, ProblemCodeSourceDisabled,
		ProblemCodeSourceNotReady, ProblemCodeCheckTaskRunning, ProblemCodeScriptFailed,
		ProblemCodePartialAborted, ProblemCodeCanceled, ProblemCodeNotScheduled,
		ProblemCodeNotImplemented, ProblemCodeInternalError:
		return true
	default:
		return false
	}
}

// Canonical ChallengeKind values for human-in-the-loop gates.
const (
	ChallengeCloudflareTurnstile = "cloudflare_turnstile"
	ChallengeCloudflareIUAM      = "cloudflare_iuam"
	ChallengeCaptchaImage        = "captcha_image"
	ChallengeSMSCode             = "sms_code"
	ChallengeTwoFactorPassword   = "two_factor_password"
	ChallengeLoginRequired       = "login_required"
	ChallengeOther               = "other"
)

// BookSourceLabel identifies the originating sub-source inside an aggregator.
type BookSourceLabel struct {
	ID   string `json:"id,omitempty"`
	Name string `json:"name,omitempty"`
}

// BookState represents per-user work-level shelf, reading status, and recent reading position.
// Note: search aggregators may only populate Shelf.
type BookState struct {
	Shelf         *string   `json:"shelf,omitempty"`
	ReadingStatus *string   `json:"readingStatus,omitempty"`
	Progress      []float64 `json:"progress,omitempty"`
	LastReadAt    string    `json:"lastReadAt,omitempty"`
	LastReadHash  string    `json:"lastReadHash,omitempty"`
}

// BookFile represents a physical file belonging to a BookRoom library work.
type BookFile struct {
	Hash             string     `json:"hash"`
	Format           BookFormat `json:"format"`
	Size             int64      `json:"size"`
	PageCount        *int       `json:"pageCount,omitempty"`
	OriginalFilename string     `json:"originalFilename,omitempty"`
	IsPrimary        bool       `json:"isPrimary"`
	IsPinned         bool       `json:"isPinned"`
	AddedAt          time.Time  `json:"addedAt"`
	Progress         []float64  `json:"progress,omitempty"`
	LastReadAt       *time.Time `json:"lastReadAt,omitempty"`
}

// QuotaInfo communicates credit cost and remaining quota for account-backed sources.
type QuotaInfo struct {
	Cost      *int       `json:"cost,omitempty"`
	Remaining *int       `json:"remaining,omitempty"`
	Limit     *int       `json:"limit,omitempty"`
	ResetAt   *time.Time `json:"resetAt,omitempty"`
	Label     string     `json:"label,omitempty"`
}

// WebnovelInfo holds serialized novel metadata aligned with BookRoom.
type WebnovelInfo struct {
	WordCount     *int64 `json:"wordCount,omitempty"`
	ChapterCount  *int   `json:"chapterCount,omitempty"`
	Status        string `json:"status,omitempty"`
	LatestChapter string `json:"latestChapter,omitempty"`
	LatestUpdate  string `json:"latestUpdate,omitempty"`
	SourceURL     string `json:"sourceUrl,omitempty"`
}

// Book is the canonical wire representation of a book or grouped search work.
//
// Hash is a service-scoped item handle (`^[A-Za-z0-9_-]{8,64}$`): 32-char lowercase hex
// partialMD5 in BookRoom, or an opaque candidate ID such as `a_<16hex>` in search aggregators.
// Cross-service physical file matching MUST use VerifiedPartialMD5, never Hash.
type Book struct {
	Hash               string           `json:"hash"`
	WorkID             string           `json:"workId,omitempty"`
	WorkKey            string           `json:"workKey,omitempty"`
	Title              string           `json:"title"`
	Authors            []string         `json:"authors"`
	Format             BookFormat       `json:"format"`
	Size               int64            `json:"size"`
	OriginalFilename   string           `json:"originalFilename,omitempty"`
	Files              []BookFile       `json:"files,omitempty"`
	HasCover           bool             `json:"hasCover"`
	CoverHash          string           `json:"coverHash,omitempty"`
	ISBN               string           `json:"isbn,omitempty"`
	Description        string           `json:"description,omitempty"`
	Publisher          string           `json:"publisher,omitempty"`
	Published          string           `json:"published,omitempty"`
	Language           string           `json:"language,omitempty"`
	Series             string           `json:"series,omitempty"`
	SeriesIndex        *float64         `json:"seriesIndex,omitempty"`
	Tags               []string         `json:"tags"`
	PageCount          *int             `json:"pageCount,omitempty"`
	WorkType           WorkType         `json:"workType"`
	LockedFields       []string         `json:"lockedFields"`
	MetadataSource     string           `json:"metadataSource,omitempty"`
	Webnovel           *WebnovelInfo    `json:"webnovel,omitempty"`
	AddedAt            time.Time        `json:"addedAt"`
	UpdatedAt          time.Time        `json:"updatedAt"`
	State              *BookState       `json:"state"`
	Source             *BookSourceLabel `json:"source,omitempty"`
	SourceID           string           `json:"sourceId,omitempty"`
	SourceName         string           `json:"sourceName,omitempty"`
	FilePath           string           `json:"filePath,omitempty"`
	CoverPath          string           `json:"coverPath,omitempty"`
	DetailPath         string           `json:"detailPath,omitempty"`
	Tier               CandidateTier    `json:"tier,omitempty"`
	Cached             *bool            `json:"cached,omitempty"`
	SourceKind         SourceKind       `json:"sourceKind,omitempty"`
	Quota              *QuotaInfo       `json:"quota,omitempty"`
	AvailableFormats   []string         `json:"availableFormats,omitempty"`
	ChapterCount       *int             `json:"chapterCount,omitempty"`
	LatestChapter      string           `json:"latestChapter,omitempty"`
	WordCount          *int64           `json:"wordCount,omitempty"`
	VerifiedPartialMD5 string           `json:"verifiedPartialMd5,omitempty"`
	Alternates         []BookAlternate  `json:"alternates,omitempty"`
	Score              *float64         `json:"score,omitempty"`
	UniqueSources      int              `json:"uniqueSources,omitempty"`
	MatchTier          int              `json:"matchTier,omitempty"`
}

// NormalizeBook ensures required OpenAPI slice/object fields on b are non-nil
// so wire serialization emits empty JSON arrays/objects instead of null.
func NormalizeBook(b Book) Book {
	if b.Authors == nil {
		b.Authors = []string{}
	}
	if b.Tags == nil {
		b.Tags = []string{}
	}
	if b.LockedFields == nil {
		b.LockedFields = []string{}
	}
	if b.State == nil {
		b.State = &BookState{}
	}
	return b
}

// MarshalJSON ensures required OpenAPI fields (authors, tags, lockedFields, state)
// are serialized as non-null arrays/objects even when left nil by callers.
func (b Book) MarshalJSON() ([]byte, error) {
	type bookAlias Book
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(bookAlias(NormalizeBook(b))); err != nil {
		return nil, err
	}
	return bytes.TrimSuffix(buf.Bytes(), []byte("\n")), nil
}

// BookAlternate represents an alternate candidate version or upstream source for a work.
type BookAlternate struct {
	ID                 string        `json:"id"`
	Hash               string        `json:"hash"`
	SourceID           string        `json:"sourceId"`
	SourceName         string        `json:"sourceName"`
	Format             BookFormat    `json:"format"`
	Size               *int64        `json:"size,omitempty"`
	Title              string        `json:"title,omitempty"`
	Authors            []string      `json:"authors,omitempty"`
	Tier               CandidateTier `json:"tier,omitempty"`
	Cached             *bool         `json:"cached,omitempty"`
	HasCover           *bool         `json:"hasCover,omitempty"`
	CoverPath          string        `json:"coverPath,omitempty"`
	FilePath           string        `json:"filePath"`
	DetailPath         string        `json:"detailPath,omitempty"`
	DirectDownload     bool          `json:"directDownload"`
	SourceKind         SourceKind    `json:"sourceKind,omitempty"`
	Quota              *QuotaInfo    `json:"quota,omitempty"`
	AvailableFormats   []string      `json:"availableFormats,omitempty"`
	Score              *float64      `json:"score,omitempty"`
	LatestChapter      string        `json:"latestChapter,omitempty"`
	ChapterCount       *int          `json:"chapterCount,omitempty"`
	WordCount          *int64        `json:"wordCount,omitempty"`
	Quality            string        `json:"quality,omitempty"`
	VerifiedPartialMD5 string        `json:"verifiedPartialMd5,omitempty"`
}

// SearchWarning reports a non-fatal per-provider failure or challenge during search.
type SearchWarning struct {
	Provider          string `json:"provider"`
	ProviderName      string `json:"providerName"`
	Code              string `json:"code"`
	Message           string `json:"message"`
	ChallengeKind     string `json:"challengeKind,omitempty"`
	RetryAfterSeconds *int   `json:"retryAfterSeconds,omitempty"`
}

// BookPage is the paginated JSON response for book search and explore endpoints.
type BookPage struct {
	Items      []Book          `json:"items"`
	Total      int             `json:"total"`
	NextCursor *string         `json:"nextCursor,omitempty"`
	Warnings   []SearchWarning `json:"warnings,omitempty"`
}

// BookSourcesResponse is the response for GET /api/v1/books/{id}/sources.
type BookSourcesResponse struct {
	Items []BookAlternate `json:"items"`
}

// FieldError identifies an invalid input parameter or payload field.
type FieldError struct {
	Field   string `json:"field"`
	Message string `json:"message"`
	Code    string `json:"code,omitempty"`
}

// Problem is the RFC 9457 problem details payload written as application/problem+json.
type Problem struct {
	Type              string       `json:"type"`
	Title             string       `json:"title"`
	Status            int          `json:"status"`
	Detail            string       `json:"detail,omitempty"`
	Instance          string       `json:"instance,omitempty"`
	Code              string       `json:"code,omitempty"`
	Retryable         bool         `json:"retryable"`
	RetryAfterSeconds *int         `json:"retryAfterSeconds,omitempty"`
	ChallengeKind     string       `json:"challengeKind,omitempty"`
	Remediation       string       `json:"remediation,omitempty"`
	TraceID           string       `json:"traceId,omitempty"`
	FieldErrors       []FieldError `json:"fieldErrors,omitempty"`
}

// Error implements the error interface.
func (p Problem) Error() string {
	if p.Code != "" && p.Detail != "" {
		return fmt.Sprintf("%s (%d): %s", p.Code, p.Status, p.Detail)
	}
	if p.Detail != "" {
		return fmt.Sprintf("HTTP %d: %s", p.Status, p.Detail)
	}
	if p.Title != "" {
		return fmt.Sprintf("HTTP %d: %s", p.Status, p.Title)
	}
	return fmt.Sprintf("HTTP %d", p.Status)
}

// ProblemStatusForCode maps a BookRoom ProblemCode to its standard HTTP status
// and default retryable flag. Unknown codes default to 502 Bad Gateway (retryable=false)
// without altering the caller's code value.
func ProblemStatusForCode(code string) (status int, retryable bool) {
	switch code {
	case ProblemCodeBadRequest, ProblemCodeValidationFailed:
		return http.StatusBadRequest, false
	case ProblemCodeUnauthorized, ProblemCodeAuthRequired:
		return http.StatusUnauthorized, false
	case ProblemCodeForbidden:
		return http.StatusForbidden, false
	case ProblemCodeNotFound:
		return http.StatusNotFound, false
	case ProblemCodeConflict, ProblemCodeIdempotencyConflict, ProblemCodeCheckTaskRunning:
		return http.StatusConflict, false
	case ProblemCodeTooLarge:
		return http.StatusRequestEntityTooLarge, false
	case ProblemCodeUnsupportedMedia:
		return http.StatusUnsupportedMediaType, false
	case ProblemCodeSessionExpired, ProblemCodeChallengeRequired, ProblemCodeSSRFBlocked,
		ProblemCodeArchiveEncrypted, ProblemCodeArchiveNoBook, ProblemCodeArchiveBomb,
		ProblemCodeScriptFailed, ProblemCodeUnsupportedBrowserCapability:
		return http.StatusUnprocessableEntity, false
	case ProblemCodeRateLimited, ProblemCodeFloodWait, ProblemCodeQuotaExhausted:
		return http.StatusTooManyRequests, true
	case ProblemCodeCanceled:
		return 499, false
	case ProblemCodeInternalError:
		return http.StatusInternalServerError, false
	case ProblemCodeNotImplemented:
		return http.StatusNotImplemented, false
	case ProblemCodeSourceDisabled, ProblemCodeSourceNotReady, ProblemCodeNotScheduled:
		return http.StatusServiceUnavailable, false
	case ProblemCodeTimeout:
		return http.StatusGatewayTimeout, true
	case ProblemCodeUpstreamError, ProblemCodePartialAborted:
		return http.StatusBadGateway, true
	default:
		return http.StatusBadGateway, false
	}
}

// ProblemForCode constructs a canonical RFC 9457 Problem for code while preserving unknown
// non-empty codes verbatim instead of overwriting them.
func ProblemForCode(code, detail, instance string) Problem {
	trimmed := strings.TrimSpace(code)
	if trimmed == "" {
		trimmed = ProblemCodeUpstreamError
	}
	status, retryable := ProblemStatusForCode(trimmed)
	title := http.StatusText(status)
	if title == "" {
		title = trimmed
	}
	return Problem{
		Type:      "urn:bookroom:problem:" + trimmed,
		Title:     title,
		Status:    status,
		Code:      trimmed,
		Detail:    detail,
		Instance:  instance,
		Retryable: retryable,
	}
}

// WriteProblem writes p to w as an RFC 9457 application/problem+json response.
func WriteProblem(w http.ResponseWriter, p Problem) {
	if p.Status <= 0 {
		p.Status = http.StatusInternalServerError
	}
	if p.Title == "" {
		if text := http.StatusText(p.Status); text != "" {
			p.Title = text
		} else {
			p.Title = p.Code
		}
	}
	if p.Type == "" {
		if p.Code != "" {
			p.Type = "urn:bookroom:problem:" + p.Code
		} else {
			p.Type = "about:blank"
		}
	}
	if p.RetryAfterSeconds != nil && *p.RetryAfterSeconds > 0 && w.Header().Get("Retry-After") == "" {
		w.Header().Set("Retry-After", strconv.Itoa(*p.RetryAfterSeconds))
	}
	w.Header().Set("Content-Type", "application/problem+json; charset=utf-8")
	w.WriteHeader(p.Status)
	enc := json.NewEncoder(w)
	enc.SetEscapeHTML(false)
	_ = enc.Encode(p)
}

// FrameType identifies an NDJSON streaming search frame.
type FrameType string

const (
	FrameStart    FrameType = "start"
	FrameBatch    FrameType = "batch"
	FrameProgress FrameType = "progress"
	FrameWarning  FrameType = "warning"
	FramePing     FrameType = "ping"
	FrameDone     FrameType = "done"
	FrameError    FrameType = "error"
)

// StreamFrame is one NDJSON line emitted by streaming GET /api/v1/books?stream=1.
type StreamFrame struct {
	Type              FrameType `json:"type"`
	ProtocolVersion   *int      `json:"protocolVersion,omitempty"`
	Query             string    `json:"query,omitempty"`
	Phase             string    `json:"phase,omitempty"`
	Provider          string    `json:"provider,omitempty"`
	ProviderName      string    `json:"providerName,omitempty"`
	SourcesDone       *int      `json:"sourcesDone,omitempty"`
	SourcesTotal      *int      `json:"sourcesTotal,omitempty"`
	FastPhaseMs       *int      `json:"fastPhaseMs,omitempty"`
	Items             []Book    `json:"items,omitempty"`
	Code              string    `json:"code,omitempty"`
	Message           string    `json:"message,omitempty"`
	ChallengeKind     string    `json:"challengeKind,omitempty"`
	RetryAfterSeconds *int      `json:"retryAfterSeconds,omitempty"`
	Ts                *int64    `json:"ts,omitempty"`
	TotalItems        *int      `json:"totalItems,omitempty"`
	ElapsedMs         *int64    `json:"elapsedMs,omitempty"`
	NextCursor        *string   `json:"nextCursor,omitempty"`
}
