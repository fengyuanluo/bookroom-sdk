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
		"series", "seriesIndex", "tags", "workType", "addedAt", "updatedAt",
		"sourceId", "sourceName", "tier", "cached", "alternates", "score",
		"chapterCount", "latestChapter", "wordCount",
	} {
		if _, ok := m[key]; !ok {
			t.Fatalf("missing expected Book JSON key %q in %s", key, string(raw))
		}
	}

	var roundTrip protocol.Book
	if err := json.Unmarshal(raw, &roundTrip); err != nil {
		t.Fatalf("Unmarshal Book failed: %v", err)
	}
	if roundTrip.Hash != b.Hash || roundTrip.Title != b.Title || len(roundTrip.Alternates) != 1 {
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
	} {
		if _, err := protocol.ParseSearchBooksQuery(bad); err == nil {
			t.Fatalf("expected error for %v", bad)
		}
	}

	eq := protocol.ExploreBooksQuery{
		SourceID: "src_1",
		KindID:   "ek_1234",
		URL:      "https://example.com/list",
		Q:        "玄幻",
		Page:     2,
		Cursor:   "cur_2",
		Limit:    30,
		Format:   protocol.BookFormatTXT,
		WorkType: protocol.WorkTypeWebnovel,
		Tag:      "连载",
		Filters:  map[string]string{"genre": "xianxia", "status": "done"},
		Values:   map[string]string{"sort": "hot"},
	}
	eParsed, err := protocol.ParseExploreBooksQuery(eq.Encode())
	if err != nil {
		t.Fatalf("ParseExploreBooksQuery error: %v", err)
	}
	if eParsed.SourceID != "src_1" || eParsed.KindID != "ek_1234" || eParsed.Page != 2 ||
		eParsed.Filters["genre"] != "xianxia" || eParsed.Values["sort"] != "hot" {
		t.Fatalf("parsed ExploreBooksQuery mismatch: %+v", eParsed)
	}

	for _, bad := range []url.Values{
		{"page": {"0"}},
		{"limit": {"999"}},
		{"format": {"INVALID"}},
		{"workType": {"INVALID"}},
	} {
		if _, err := protocol.ParseExploreBooksQuery(bad); err == nil {
			t.Fatalf("expected explore query error for %v", bad)
		}
	}
}
