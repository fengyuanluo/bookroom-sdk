package protocol

import (
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"unicode/utf8"
)

const (
	// MaxQueryLength is the maximum rune count accepted for q parameters.
	MaxQueryLength = 200
	// MaxPageLimit is the upper bound for limit query parameters.
	MaxPageLimit = 500
)

// SearchBooksQuery represents parsed query parameters for GET /api/v1/books.
type SearchBooksQuery struct {
	Q         string
	Cursor    string
	Limit     int
	Format    BookFormat
	WorkType  WorkType
	Sources   []string
	Shelf     *string
	Recursive bool
	Tag       string
	Status    string
	Sort      string
	Order     string
	Stream    *bool
	Precision *bool
}

// IsPrecisionEnabled reports whether precision filtering is enabled for q.
// Precision defaults to true when omitted.
func (q SearchBooksQuery) IsPrecisionEnabled() bool {
	if q.Precision == nil {
		return true
	}
	return *q.Precision
}

// WithPrecision returns a copy of q with Precision explicitly set.
func (q SearchBooksQuery) WithPrecision(enabled bool) SearchBooksQuery {
	q.Precision = &enabled
	return q
}

// ParseSearchBooksQuery parses and validates GET /api/v1/books query parameters.
func ParseSearchBooksQuery(values url.Values) (SearchBooksQuery, error) {
	var q SearchBooksQuery
	if values == nil {
		return q, nil
	}

	if rawQ := values.Get("q"); rawQ != "" {
		if utf8.RuneCountInString(rawQ) > MaxQueryLength {
			return SearchBooksQuery{}, validationProblem("query exceeds 200 characters", FieldError{
				Field:   "q",
				Message: "maxLength is 200",
			})
		}
		q.Q = rawQ
	}
	if cur := values.Get("cursor"); cur != "" {
		q.Cursor = cur
	}
	if rawLimit := strings.TrimSpace(values.Get("limit")); rawLimit != "" {
		lim, err := strconv.Atoi(rawLimit)
		if err != nil || lim < 1 || lim > MaxPageLimit {
			return SearchBooksQuery{}, validationProblem("limit out of range", FieldError{
				Field:   "limit",
				Message: "must be between 1 and 500",
			})
		}
		q.Limit = lim
	}
	if rawFmt := strings.TrimSpace(values.Get("format")); rawFmt != "" {
		if !IsValidBookFormat(rawFmt) {
			return SearchBooksQuery{}, validationProblem("unsupported format filter", FieldError{
				Field:   "format",
				Message: "invalid BookFormat enum",
			})
		}
		q.Format = BookFormat(rawFmt)
	}
	if rawWT := strings.TrimSpace(values.Get("workType")); rawWT != "" {
		if !IsValidWorkType(rawWT) {
			return SearchBooksQuery{}, validationProblem("invalid workType filter", FieldError{
				Field:   "workType",
				Message: "invalid WorkType enum",
			})
		}
		q.WorkType = WorkType(rawWT)
	}
	if rawSources := values.Get("sources"); rawSources != "" {
		for _, part := range strings.Split(rawSources, ",") {
			if t := strings.TrimSpace(part); t != "" {
				q.Sources = append(q.Sources, t)
			}
		}
	}
	if values.Has("shelf") {
		s := values.Get("shelf")
		q.Shelf = &s
	}
	if rawRec, err := parseOptionalBoolParam(values, "recursive"); err != nil {
		return SearchBooksQuery{}, err
	} else if rawRec != nil {
		q.Recursive = *rawRec
	}
	if tag := values.Get("tag"); tag != "" {
		q.Tag = tag
	}
	if status := values.Get("status"); status != "" {
		q.Status = status
	}
	if sortBy := values.Get("sort"); sortBy != "" {
		q.Sort = sortBy
	}
	if order := values.Get("order"); order != "" {
		q.Order = order
	}
	if rawStream := strings.TrimSpace(values.Get("stream")); rawStream != "" {
		switch strings.ToLower(rawStream) {
		case "1", "true":
			v := true
			q.Stream = &v
		case "0", "false":
			v := false
			q.Stream = &v
		default:
			return SearchBooksQuery{}, validationProblem("invalid stream parameter", FieldError{
				Field:   "stream",
				Message: "must be one of 0, 1, false, true",
			})
		}
	}
	if prec, err := parseOptionalBoolParam(values, "precision"); err != nil {
		return SearchBooksQuery{}, err
	} else {
		q.Precision = prec
	}

	return q, nil
}

// Encode serializes non-zero query fields into url.Values.
func (q SearchBooksQuery) Encode() url.Values {
	v := url.Values{}
	if q.Q != "" {
		v.Set("q", q.Q)
	}
	if q.Cursor != "" {
		v.Set("cursor", q.Cursor)
	}
	if q.Limit > 0 {
		v.Set("limit", strconv.Itoa(q.Limit))
	}
	if q.Format != "" {
		v.Set("format", string(q.Format))
	}
	if q.WorkType != "" {
		v.Set("workType", string(q.WorkType))
	}
	if len(q.Sources) > 0 {
		v.Set("sources", strings.Join(q.Sources, ","))
	}
	if q.Shelf != nil {
		v.Set("shelf", *q.Shelf)
	}
	if q.Recursive {
		v.Set("recursive", "true")
	}
	if q.Tag != "" {
		v.Set("tag", q.Tag)
	}
	if q.Status != "" {
		v.Set("status", q.Status)
	}
	if q.Sort != "" {
		v.Set("sort", q.Sort)
	}
	if q.Order != "" {
		v.Set("order", q.Order)
	}
	if q.Stream != nil {
		if *q.Stream {
			v.Set("stream", "1")
		} else {
			v.Set("stream", "0")
		}
	}
	if q.Precision != nil {
		v.Set("precision", strconv.FormatBool(*q.Precision))
	}
	return v
}

// ExploreBooksQuery represents parsed query parameters for GET /api/v1/explore/books.
type ExploreBooksQuery struct {
	SourceID  string
	KindID    string
	URL       string
	Q         string
	Page      int
	Cursor    string
	Limit     int
	Format    BookFormat
	WorkType  WorkType
	Shelf     *string
	Recursive *bool
	Tag       string
	Status    string
	Sort      string
	Order     string
	Precision *bool
	Filters   map[string]string
	Values    map[string]string
}

// IsPrecisionEnabled reports whether precision filtering is enabled for q.
// Precision defaults to true when omitted.
func (q ExploreBooksQuery) IsPrecisionEnabled() bool {
	if q.Precision == nil {
		return true
	}
	return *q.Precision
}

// WithPrecision returns a copy of q with Precision explicitly set.
func (q ExploreBooksQuery) WithPrecision(enabled bool) ExploreBooksQuery {
	q.Precision = &enabled
	return q
}

// ParseExploreBooksQuery parses and validates GET /api/v1/explore/books query parameters.
func ParseExploreBooksQuery(values url.Values) (ExploreBooksQuery, error) {
	var q ExploreBooksQuery
	if values == nil {
		return q, nil
	}

	q.SourceID = strings.TrimSpace(values.Get("sourceId"))
	q.KindID = strings.TrimSpace(values.Get("kindId"))
	q.URL = strings.TrimSpace(values.Get("url"))
	if rawQ := values.Get("q"); rawQ != "" {
		if utf8.RuneCountInString(rawQ) > MaxQueryLength {
			return ExploreBooksQuery{}, validationProblem("query exceeds 200 characters", FieldError{
				Field:   "q",
				Message: "maxLength is 200",
			})
		}
		q.Q = rawQ
	}
	if rawPage := strings.TrimSpace(values.Get("page")); rawPage != "" {
		p, err := strconv.Atoi(rawPage)
		if err != nil || p < 1 {
			return ExploreBooksQuery{}, validationProblem("invalid page parameter", FieldError{
				Field:   "page",
				Message: "must be >= 1",
			})
		}
		q.Page = p
	}
	q.Cursor = values.Get("cursor")
	if rawLimit := strings.TrimSpace(values.Get("limit")); rawLimit != "" {
		lim, err := strconv.Atoi(rawLimit)
		if err != nil || lim < 1 || lim > MaxPageLimit {
			return ExploreBooksQuery{}, validationProblem("limit out of range", FieldError{
				Field:   "limit",
				Message: "must be between 1 and 500",
			})
		}
		q.Limit = lim
	}
	if rawFmt := strings.TrimSpace(values.Get("format")); rawFmt != "" {
		if !IsValidBookFormat(rawFmt) {
			return ExploreBooksQuery{}, validationProblem("unsupported format filter", FieldError{
				Field:   "format",
				Message: "invalid BookFormat enum",
			})
		}
		q.Format = BookFormat(rawFmt)
	}
	if rawWT := strings.TrimSpace(values.Get("workType")); rawWT != "" {
		if !IsValidWorkType(rawWT) {
			return ExploreBooksQuery{}, validationProblem("invalid workType filter", FieldError{
				Field:   "workType",
				Message: "invalid WorkType enum",
			})
		}
		q.WorkType = WorkType(rawWT)
	}
	if values.Has("shelf") {
		s := values.Get("shelf")
		q.Shelf = &s
	}
	if rec, err := parseOptionalBoolParam(values, "recursive"); err != nil {
		return ExploreBooksQuery{}, err
	} else {
		q.Recursive = rec
	}
	q.Tag = values.Get("tag")
	if rawStatus := strings.TrimSpace(values.Get("status")); rawStatus != "" {
		if !IsValidReadingStatus(rawStatus) {
			return ExploreBooksQuery{}, validationProblem("invalid status filter", FieldError{
				Field:   "status",
				Message: "must be one of unread, reading, finished, abandoned",
			})
		}
		q.Status = rawStatus
	}
	if rawSort := strings.TrimSpace(values.Get("sort")); rawSort != "" {
		q.Sort = rawSort
	}
	if rawOrder := strings.TrimSpace(values.Get("order")); rawOrder != "" {
		if rawOrder != "asc" && rawOrder != "desc" {
			return ExploreBooksQuery{}, validationProblem("invalid order parameter", FieldError{
				Field:   "order",
				Message: "must be asc or desc",
			})
		}
		q.Order = rawOrder
	}
	if prec, err := parseOptionalBoolParam(values, "precision"); err != nil {
		return ExploreBooksQuery{}, err
	} else {
		q.Precision = prec
	}

	for key, vals := range values {
		if len(vals) == 0 {
			continue
		}
		if fk, ok := strings.CutPrefix(key, "filter."); ok && fk != "" {
			if q.Filters == nil {
				q.Filters = make(map[string]string)
			}
			q.Filters[fk] = vals[0]
		} else if vk, ok := strings.CutPrefix(key, "val."); ok && vk != "" {
			if q.Values == nil {
				q.Values = make(map[string]string)
			}
			q.Values[vk] = vals[0]
		}
	}

	return q, nil
}

// Encode serializes non-zero query fields into url.Values.
func (q ExploreBooksQuery) Encode() url.Values {
	v := url.Values{}
	if q.SourceID != "" {
		v.Set("sourceId", q.SourceID)
	}
	if q.KindID != "" {
		v.Set("kindId", q.KindID)
	}
	if q.URL != "" {
		v.Set("url", q.URL)
	}
	if q.Q != "" {
		v.Set("q", q.Q)
	}
	if q.Page > 0 {
		v.Set("page", strconv.Itoa(q.Page))
	}
	if q.Cursor != "" {
		v.Set("cursor", q.Cursor)
	}
	if q.Limit > 0 {
		v.Set("limit", strconv.Itoa(q.Limit))
	}
	if q.Format != "" {
		v.Set("format", string(q.Format))
	}
	if q.WorkType != "" {
		v.Set("workType", string(q.WorkType))
	}
	if q.Shelf != nil {
		v.Set("shelf", *q.Shelf)
	}
	if q.Recursive != nil {
		v.Set("recursive", strconv.FormatBool(*q.Recursive))
	}
	if q.Tag != "" {
		v.Set("tag", q.Tag)
	}
	if q.Status != "" {
		v.Set("status", q.Status)
	}
	if q.Sort != "" {
		v.Set("sort", q.Sort)
	}
	if q.Order != "" {
		v.Set("order", q.Order)
	}
	if q.Precision != nil {
		v.Set("precision", strconv.FormatBool(*q.Precision))
	}
	if len(q.Filters) > 0 {
		keys := make([]string, 0, len(q.Filters))
		for k := range q.Filters {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		for _, k := range keys {
			if k != "" {
				v.Set("filter."+k, q.Filters[k])
			}
		}
	}
	if len(q.Values) > 0 {
		keys := make([]string, 0, len(q.Values))
		for k := range q.Values {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		for _, k := range keys {
			if k != "" {
				v.Set("val."+k, q.Values[k])
			}
		}
	}
	return v
}

func parseOptionalBoolParam(values url.Values, field string) (*bool, error) {
	raw := strings.TrimSpace(values.Get(field))
	if raw == "" {
		return nil, nil
	}
	b, err := strconv.ParseBool(raw)
	if err != nil {
		return nil, validationProblem("invalid "+field+" parameter", FieldError{
			Field:   field,
			Message: "must be a boolean",
		})
	}
	return &b, nil
}

func validationProblem(detail string, fields ...FieldError) Problem {
	return Problem{
		Type:        "urn:bookroom:problem:" + ProblemCodeValidationFailed,
		Title:       http.StatusText(http.StatusBadRequest),
		Status:      http.StatusBadRequest,
		Detail:      detail,
		Code:        ProblemCodeValidationFailed,
		FieldErrors: fields,
	}
}
