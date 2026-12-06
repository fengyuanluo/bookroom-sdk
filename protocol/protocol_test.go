package protocol_test

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/fengyuanluo/bookroom-sdk/protocol"
)

func TestEnumValidators(t *testing.T) {
	validFormats := []string{"EPUB", "PDF", "MOBI", "AZW", "AZW3", "CBZ", "CBR", "FB2", "FBZ", "TXT", "MD"}
	for _, f := range validFormats {
		if !protocol.IsValidBookFormat(f) {
			t.Fatalf("expected format %q to be valid", f)
		}
		parsed, ok := protocol.ParseBookFormat(strings.ToLower(f))
		if !ok || string(parsed) != f {
			t.Fatalf("ParseBookFormat(%q) = (%q, %v), want (%q, true)", strings.ToLower(f), parsed, ok, f)
		}
	}
	for _, bad := range []string{"", "epub", "DOCX", "EXE", "ZIP"} {
		if protocol.IsValidBookFormat(bad) {
			t.Fatalf("expected format %q to be invalid", bad)
		}
	}
	if _, ok := protocol.ParseBookFormat("DOCX"); ok {
		t.Fatal("expected DOCX ParseBookFormat to fail")
	}

	for _, wt := range []string{"unknown", "published", "webnovel", "comic", "document"} {
		if !protocol.IsValidWorkType(wt) {
			t.Fatalf("expected workType %q to be valid", wt)
		}
	}
	for _, bad := range []string{"", "novel", "PUBLISHED"} {
		if protocol.IsValidWorkType(bad) {
			t.Fatalf("expected workType %q to be invalid", bad)
		}
	}

	for _, sk := range []string{"library", "catalog", "legado", "opds", "custom"} {
		if !protocol.IsValidSubSourceKind(sk) {
			t.Fatalf("expected SubSourceKind %q to be valid", sk)
		}
	}
	if protocol.IsValidSubSourceKind("other") {
		t.Fatal("expected other SubSourceKind to be invalid")
	}

	for _, mode := range []string{"library", "passthrough", "hybrid"} {
		if !protocol.IsValidExploreMode(mode) {
			t.Fatalf("expected ExploreMode %q to be valid", mode)
		}
	}
	if protocol.IsValidExploreMode("invalid") {
		t.Fatal("expected invalid ExploreMode to be false")
	}

	for _, kt := range []string{"url", "text", "button", "toggle", "select", "section"} {
		if !protocol.IsValidExploreKindType(kt) {
			t.Fatalf("expected ExploreKindType %q to be valid", kt)
		}
	}
	if protocol.IsValidExploreKindType("heading") {
		t.Fatal("expected heading ExploreKindType to be invalid")
	}
}

func TestBookAndStreamFrameJSONContract(t *testing.T) {
	now := time.Date(2026, 12, 6, 12, 0, 0, 0, time.UTC)
	cached := true
	ch := 1432
	wc := int64(3200000)
	score := 985.5
	seriesIdx := 1.0
	altSize := int64(4500000)

	b := protocol.Book{
		Hash:          "a_0123456789abcdef",
		Title:         "诡秘之主",
		Authors:       []string{"爱潜水的乌贼"},
		Format:        protocol.BookFormatEPUB,
		Size:          4500000,
		HasCover:      true,
		ISBN:          "9787539999999",
		Description:   "蒸汽与机械",
		Publisher:     "起点中文网",
		Published:     "2020-01",
		Language:      "zh",
		Series:        "诡秘",
		SeriesIndex:   &seriesIdx,
		Tags:          []string{"奇幻", "克苏鲁"},
		WorkType:      protocol.WorkTypeWebnovel,
		AddedAt:       now,
		UpdatedAt:     now,
		SourceID:      "leg_1",
		SourceName:    "笔趣阁",
		Tier:          protocol.TierCached,
		Cached:        &cached,
		ChapterCount:  &ch,
		LatestChapter: "第1432章 尾声",
		WordCount:     &wc,
		Score:         &score,
		Alternates: []protocol.BookAlternate{
			{
				ID:            "a_fedcba9876543210",
				Hash:          "a_fedcba9876543210",
				SourceID:      "zlib",
				SourceName:    "Z-Library",
				Format:        protocol.BookFormatEPUB,
				Size:          &altSize,
				Tier:          protocol.TierFile,
				Cached:        &cached,
				HasCover:      &cached,
				CoverPath:     "/api/v1/books/a_fedcba9876543210/cover",
				FilePath:      "/api/v1/books/a_fedcba9876543210/file?format=epub",
				DetailPath:    "/api/v1/books/a_fedcba9876543210",
				Score:         &score,
				LatestChapter: "完结",
				ChapterCount:  &ch,
				WordCount:     &wc,
				Quality:       "精校版",
			},
		},
		UniqueSources: 3,
		MatchTier:     4,
	}

	raw, err := json.Marshal(b)
	if err != nil {
		t.Fatalf("Marshal Book failed: %v", err)
	}
	var m map[string]any
	if err := json.Unmarshal(raw, &m); err != nil {
		t.Fatalf("Unmarshal Book map failed: %v", err)
	}
	for _, key := range []string{
		"hash", "title", "authors", "format", "size", "hasCover",
		"isbn", "description", "publisher", "published", "language",
		"series", "seriesIndex", "tags", "workType", "lockedFields", "addedAt", "updatedAt", "state",
		"sourceId", "sourceName", "tier", "cached", "alternates", "score",
		"chapterCount", "latestChapter", "wordCount", "uniqueSources", "matchTier",
	} {
		if _, ok := m[key]; !ok {
			t.Fatalf("missing expected Book JSON key %q in %s", key, string(raw))
		}
	}

	// Minimal zero-valued Book still serializes required OpenAPI fields without nulls.
	minRaw, err := json.Marshal(protocol.Book{
		Hash:     "a_0000000000000001",
		Title:    "MinBook",
		Format:   protocol.BookFormatTXT,
		WorkType: protocol.WorkTypeUnknown,
		FilePath: "/api/v1/books/a_0000000000000001/file?format=txt&dl=1",
	})
	if err != nil {
		t.Fatalf("Marshal minimal Book failed: %v", err)
	}
	var minMap map[string]any
	if err := json.Unmarshal(minRaw, &minMap); err != nil {
		t.Fatalf("Unmarshal minimal Book failed: %v", err)
	}
	for _, arrKey := range []string{"authors", "tags", "lockedFields"} {
		arr, ok := minMap[arrKey].([]any)
		if !ok || len(arr) != 0 {
			t.Fatalf("expected %s to serialize as [], got %#v in %s", arrKey, minMap[arrKey], string(minRaw))
		}
	}
	if st, ok := minMap["state"].(map[string]any); !ok || len(st) != 0 {
		t.Fatalf("expected state to serialize as {}, got %#v in %s", minMap["state"], string(minRaw))
	}
	for _, tsKey := range []string{"addedAt", "updatedAt"} {
		if s, ok := minMap[tsKey].(string); !ok || s == "" {
			t.Fatalf("expected %s timestamp string, got %#v", tsKey, minMap[tsKey])
		}
	}
	for _, omittedKey := range []string{"uniqueSources", "matchTier"} {
		if _, ok := minMap[omittedKey]; ok {
			t.Fatalf("expected unset %s to be omitted from minimal Book JSON, got %s", omittedKey, string(minRaw))
		}
	}

	var roundTrip protocol.Book
	if err := json.Unmarshal(raw, &roundTrip); err != nil {
		t.Fatalf("Unmarshal Book failed: %v", err)
	}
	if roundTrip.Hash != b.Hash || roundTrip.Title != b.Title || len(roundTrip.Alternates) != 1 ||
		roundTrip.UniqueSources != 3 || roundTrip.MatchTier != 4 {
		t.Fatalf("roundTrip mismatch: %+v", roundTrip)
	}

	zero := 0
	zero64 := int64(0)
	pv := protocol.ProtocolVersion
	frame := protocol.StreamFrame{
		Type:            protocol.FrameDone,
		ProtocolVersion: &pv,
		SourcesDone:     &zero,
		SourcesTotal:    &zero,
		TotalItems:      &zero,
		ElapsedMs:       &zero64,
	}
	fraw, err := json.Marshal(frame)
	if err != nil {
		t.Fatalf("Marshal StreamFrame failed: %v", err)
	}
	var fm map[string]any
	if err := json.Unmarshal(fraw, &fm); err != nil {
		t.Fatalf("Unmarshal StreamFrame map failed: %v", err)
	}
	for _, key := range []string{"type", "protocolVersion", "sourcesDone", "sourcesTotal", "totalItems", "elapsedMs"} {
		if _, ok := fm[key]; !ok {
			t.Fatalf("expected zero-valued StreamFrame field %q to be preserved in %s", key, string(fraw))
		}
	}
}

func TestWriteProblem(t *testing.T) {
	retry := 42
	rec := httptest.NewRecorder()
	p := protocol.Problem{
		Status:            http.StatusTooManyRequests,
		Code:              protocol.ProblemCodeRateLimited,
		Detail:            "slow down",
		Retryable:         true,
		RetryAfterSeconds: &retry,
		ChallengeKind:     protocol.ChallengeCloudflareTurnstile,
		Remediation:       "Wait 42 seconds",
	}
	protocol.WriteProblem(rec, p)

	if rec.Code != http.StatusTooManyRequests {
		t.Fatalf("status = %d, want 429", rec.Code)
	}
	if ct := rec.Header().Get("Content-Type"); !strings.HasPrefix(ct, "application/problem+json") {
		t.Fatalf("Content-Type = %q", ct)
	}
	if ra := rec.Header().Get("Retry-After"); ra != "42" {
		t.Fatalf("Retry-After = %q, want 42", ra)
	}
	var decoded protocol.Problem
	if err := json.NewDecoder(rec.Body).Decode(&decoded); err != nil {
		t.Fatalf("decode Problem: %v", err)
	}
	if decoded.Type != "urn:bookroom:problem:rate_limited" || decoded.Title != "Too Many Requests" {
		t.Fatalf("unexpected Problem defaults: %+v", decoded)
	}
	if !strings.Contains(decoded.Error(), "rate_limited") {
		t.Fatalf("Problem.Error() = %q", decoded.Error())
	}
}

func TestSearchAndExploreQueryRoundTrip(t *testing.T) {
	shelf := ""
	stream := true
	sq := protocol.SearchBooksQuery{
		Q:         "三体",
		Cursor:    "cur_1",
		Limit:     50,
		Format:    protocol.BookFormatEPUB,
		WorkType:  protocol.WorkTypePublished,
		Sources:   []string{"zlib", "leg_1"},
		Shelf:     &shelf,
		Recursive: true,
		Tag:       "科幻",
		Status:    "reading",
		Sort:      "updated",
		Order:     "desc",
		Stream:    &stream,
	}
	encoded := sq.Encode()
	parsed, err := protocol.ParseSearchBooksQuery(encoded)
	if err != nil {
		t.Fatalf("ParseSearchBooksQuery error: %v", err)
	}
	if parsed.Q != sq.Q || parsed.Limit != 50 || parsed.Format != protocol.BookFormatEPUB ||
		parsed.WorkType != protocol.WorkTypePublished || len(parsed.Sources) != 2 ||
		parsed.Shelf == nil || *parsed.Shelf != "" || !parsed.Recursive ||
		parsed.Stream == nil || !*parsed.Stream {
		t.Fatalf("parsed SearchBooksQuery mismatch: %+v", parsed)
	}

	// Validation failures
	for _, bad := range []url.Values{
		{"q": {strings.Repeat("书", 201)}},
		{"limit": {"0"}},
		{"limit": {"501"}},
		{"format": {"DOCX"}},
		{"workType": {"bogus"}},
		{"stream": {"maybe"}},
		{"recursive": {"notbool"}},
		{"precision": {"maybe"}},
	} {
		if _, err := protocol.ParseSearchBooksQuery(bad); err == nil {
			t.Fatalf("expected error for %v", bad)
		}
	}

	// Precision defaults to true when omitted, and round-trips explicit true/false cleanly.
	if !(protocol.SearchBooksQuery{Q: "三体"}).IsPrecisionEnabled() {
		t.Fatal("expected omitted Precision to default to IsPrecisionEnabled() == true")
	}
	omittedEnc := (protocol.SearchBooksQuery{Q: "三体"}).Encode()
	if omittedEnc.Has("precision") {
		t.Fatalf("expected omitted Precision not to encode precision param, got %v", omittedEnc)
	}
	precFalseQ := (protocol.SearchBooksQuery{Q: "三体"}).WithPrecision(false)
	if precFalseQ.IsPrecisionEnabled() || precFalseQ.Encode().Get("precision") != "false" {
		t.Fatalf("expected WithPrecision(false) -> precision=false, got %v", precFalseQ.Encode())
	}
	precFalseParsed, err := protocol.ParseSearchBooksQuery(precFalseQ.Encode())
	if err != nil || precFalseParsed.Precision == nil || *precFalseParsed.Precision || precFalseParsed.IsPrecisionEnabled() {
		t.Fatalf("expected precision=false round-trip, got %+v err=%v", precFalseParsed, err)
	}
	precTrueQ := (protocol.SearchBooksQuery{Q: "三体"}).WithPrecision(true)
	if !precTrueQ.IsPrecisionEnabled() || precTrueQ.Encode().Get("precision") != "true" {
		t.Fatalf("expected WithPrecision(true) -> precision=true, got %v", precTrueQ.Encode())
	}
	precTrueParsed, err := protocol.ParseSearchBooksQuery(precTrueQ.Encode())
	if err != nil || precTrueParsed.Precision == nil || !*precTrueParsed.Precision || !precTrueParsed.IsPrecisionEnabled() {
		t.Fatalf("expected precision=true round-trip, got %+v err=%v", precTrueParsed, err)
	}
	if p0, err := protocol.ParseSearchBooksQuery(url.Values{"precision": {"0"}}); err != nil || p0.IsPrecisionEnabled() {
		t.Fatalf("expected precision=0 to parse as false, got %+v err=%v", p0, err)
	}
	if p1, err := protocol.ParseSearchBooksQuery(url.Values{"precision": {"1"}}); err != nil || !p1.IsPrecisionEnabled() {
		t.Fatalf("expected precision=1 to parse as true, got %+v err=%v", p1, err)
	}

	recFalse := false
	eq := protocol.ExploreBooksQuery{
		SourceID:  "src_1",
		KindID:    "ek_1234",
		URL:       "https://example.com/list",
		Q:         "玄幻",
		Page:      2,
		Cursor:    "cur_2",
		Limit:     30,
		Format:    protocol.BookFormatTXT,
		WorkType:  protocol.WorkTypeWebnovel,
		Shelf:     &shelf,
		Recursive: &recFalse,
		Tag:       "连载",
		Status:    "reading",
		Sort:      "relevance",
		Order:     "asc",
		Filters:   map[string]string{"genre": "xianxia", "status": "done"},
		Values:    map[string]string{"sort": "hot"},
	}
	eEncoded := eq.Encode()
	if !eEncoded.Has("shelf") || eEncoded.Get("shelf") != "" || eEncoded.Get("recursive") != "false" {
		t.Fatalf("unexpected encoded shelf/recursive: %v", eEncoded)
	}
	eParsed, err := protocol.ParseExploreBooksQuery(eEncoded)
	if err != nil {
		t.Fatalf("ParseExploreBooksQuery error: %v", err)
	}
	if eParsed.SourceID != "src_1" || eParsed.KindID != "ek_1234" || eParsed.Page != 2 ||
		eParsed.Shelf == nil || *eParsed.Shelf != "" ||
		eParsed.Recursive == nil || *eParsed.Recursive != false ||
		eParsed.Status != "reading" || eParsed.Sort != "relevance" || eParsed.Order != "asc" ||
		eParsed.Filters["genre"] != "xianxia" || eParsed.Values["sort"] != "hot" {
		t.Fatalf("parsed ExploreBooksQuery mismatch: %+v", eParsed)
	}

	// Recursive omitted stays nil; recursive=true round-trips as true.
	recTrue := true
	eqTrue := protocol.ExploreBooksQuery{SourceID: "library", Recursive: &recTrue}
	eTrueParsed, err := protocol.ParseExploreBooksQuery(eqTrue.Encode())
	if err != nil || eTrueParsed.Recursive == nil || !*eTrueParsed.Recursive {
		t.Fatalf("expected recursive=true round-trip, got %+v, err=%v", eTrueParsed, err)
	}
	eOmitted, err := protocol.ParseExploreBooksQuery(url.Values{"sourceId": {"library"}})
	if err != nil || eOmitted.Shelf != nil || eOmitted.Recursive != nil || eOmitted.Precision != nil || !eOmitted.IsPrecisionEnabled() {
		t.Fatalf("expected omitted shelf/recursive/precision to remain nil, got %+v, err=%v", eOmitted, err)
	}
	eqPrecFalse := (protocol.ExploreBooksQuery{SourceID: "library"}).WithPrecision(false)
	ePrecParsed, err := protocol.ParseExploreBooksQuery(eqPrecFalse.Encode())
	if err != nil || ePrecParsed.Precision == nil || *ePrecParsed.Precision || ePrecParsed.IsPrecisionEnabled() {
		t.Fatalf("expected ExploreBooksQuery precision=false round-trip, got %+v err=%v", ePrecParsed, err)
	}

	for _, bad := range []url.Values{
		{"page": {"0"}},
		{"limit": {"999"}},
		{"format": {"INVALID"}},
		{"workType": {"INVALID"}},
		{"recursive": {"notbool"}},
		{"precision": {"notbool"}},
		{"status": {"paused"}},
		{"order": {"random"}},
	} {
		if _, err := protocol.ParseExploreBooksQuery(bad); err == nil {
			t.Fatalf("expected explore query error for %v", bad)
		}
	}
}

func TestProblemStatusForCode(t *testing.T) {
	cases := []struct {
		code      string
		wantCode  int
		wantRetry bool
	}{
		{protocol.ProblemCodeBadRequest, http.StatusBadRequest, false},
		{protocol.ProblemCodeValidationFailed, http.StatusBadRequest, false},
		{protocol.ProblemCodeUnauthorized, http.StatusUnauthorized, false},
		{protocol.ProblemCodeForbidden, http.StatusForbidden, false},
		{protocol.ProblemCodeNotFound, http.StatusNotFound, false},
		{protocol.ProblemCodeConflict, http.StatusConflict, false},
		{protocol.ProblemCodeTooLarge, http.StatusRequestEntityTooLarge, false},
		{protocol.ProblemCodeUnsupportedMedia, http.StatusUnsupportedMediaType, false},
		{protocol.ProblemCodeChallengeRequired, http.StatusUnprocessableEntity, false},
		{protocol.ProblemCodeSSRFBlocked, http.StatusUnprocessableEntity, false},
		{protocol.ProblemCodeRateLimited, http.StatusTooManyRequests, true},
		{protocol.ProblemCodeTimeout, http.StatusGatewayTimeout, true},
		{protocol.ProblemCodeSourceNotReady, http.StatusServiceUnavailable, false},
		{protocol.ProblemCodeUpstreamError, http.StatusBadGateway, true},
	}
	for _, tc := range cases {
		gotStatus, gotRetry := protocol.ProblemStatusForCode(tc.code)
		if gotStatus != tc.wantCode || gotRetry != tc.wantRetry {
			t.Fatalf("ProblemStatusForCode(%q) = (%d, %v), want (%d, %v)", tc.code, gotStatus, gotRetry, tc.wantCode, tc.wantRetry)
		}
	}
}
