package protocol_test

import (
	"testing"

	"github.com/fengyuanluo/bookroom-sdk/protocol"
)

func TestComputeWorkKeyCanonicalCrossSource(t *testing.T) {
	// Simplified vs Traditional + fullwidth + brackets + author role/nationality tags produce identical key.
	wk1 := protocol.ComputeWorkKey(protocol.WorkKeyInput{
		Title:   "《三体》",
		Authors: []string{"刘慈欣"},
	})
	wk2 := protocol.ComputeWorkKey(protocol.WorkKeyInput{
		Title:   "《三體》【精校版】",
		Authors: []string{"[中] 劉慈欣 著"},
	})
	if wk1 != "work:三体::刘慈欣" || wk1 != wk2 {
		t.Fatalf("expected identical work key work:三体::刘慈欣, got %q and %q", wk1, wk2)
	}

	// Distinct volumes never merge.
	vol1 := protocol.ComputeWorkKey(protocol.WorkKeyInput{
		Title:   "Dune (Vol. 1)",
		Authors: []string{"Frank Herbert"},
	})
	vol2 := protocol.ComputeWorkKey(protocol.WorkKeyInput{
		Title:   "Dune (Volume 2)",
		Authors: []string{"Frank Herbert"},
	})
	if vol1 == vol2 || vol1 != "work:dune vol 1::frank herbert::vol:1" || vol2 != "work:dune vol 2::frank herbert::vol:2" {
		t.Fatalf("unexpected volume work keys: vol1=%q vol2=%q", vol1, vol2)
	}

	// VolumeHint + SeriesIndex differentiation.
	idx1 := 1.0
	wkIdx := protocol.ComputeWorkKey(protocol.WorkKeyInput{
		Title:       "Foundation",
		Authors:     []string{"Isaac Asimov"},
		SeriesIndex: &idx1,
	})
	if wkIdx != "work:foundation::isaac asimov::idx:1" {
		t.Fatalf("SeriesIndex work key = %q", wkIdx)
	}
	wkHint := protocol.ComputeWorkKey(protocol.WorkKeyInput{
		Title:      "Foundation",
		Authors:    []string{"Isaac Asimov"},
		VolumeHint: "2",
	})
	if wkHint != "work:foundation::isaac asimov::vol:2" {
		t.Fatalf("VolumeHint work key = %q", wkHint)
	}

	// ISBN-10 and ISBN-13 normalize to canonical isbn:<isbn13>[|<vol>] when author/title missing.
	isbn10 := protocol.ComputeWorkKey(protocol.WorkKeyInput{
		Title: "三体",
		ISBN:  "7-5366-9293-5",
	})
	isbn13 := protocol.ComputeWorkKey(protocol.WorkKeyInput{
		ISBN: "978-7-5366-9293-0",
	})
	if isbn10 != "isbn:9787536692930" || isbn10 != isbn13 {
		t.Fatalf("ISBN work keys mismatch: %q vs %q", isbn10, isbn13)
	}
	isbnVol := protocol.ComputeWorkKey(protocol.WorkKeyInput{
		Title: "三体（上）",
		ISBN:  "9787536692930",
	})
	if isbnVol != "isbn:9787536692930|part:上" {
		t.Fatalf("ISBN+vol work key = %q", isbnVol)
	}

	// Fallback anon:<fallback> and deterministic hash when FallbackID is empty.
	anon1 := protocol.ComputeWorkKey(protocol.WorkKeyInput{
		Title:      "Unknown Author Book",
		FallbackID: "a_1234567890abcdef",
	})
	if anon1 != "anon:a_1234567890abcdef" {
		t.Fatalf("anon work key = %q", anon1)
	}
	anonNoID := protocol.ComputeWorkKey(protocol.WorkKeyInput{Title: "Only Title"})
	if len(anonNoID) != len("anon:bk_")+16 {
		t.Fatalf("expected deterministic anon:bk_<16hex>, got %q", anonNoID)
	}
}
