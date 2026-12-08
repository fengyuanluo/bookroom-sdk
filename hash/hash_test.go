package hash_test

import (
	"bytes"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/fengyuanluo/bookroom-sdk/hash"
	"github.com/fengyuanluo/bookroom-sdk/protocol"
)

func padOffset(o int64) string {
	s := []byte("0000000000000000")
	for i := len(s) - 1; o > 0; i-- {
		s[i] = byte('0' + o%10)
		o /= 10
	}
	return string(s)
}

func pattern(size int) []byte {
	b := make([]byte, size)
	for i := range b {
		b[i] = byte(i*31 + i>>8)
	}
	return b
}

type sparseReader struct{}

const sparseSize int64 = 1<<30 + 1024

func (sparseReader) ReadAt(p []byte, off int64) (int, error) {
	clear(p)
	for i := -1; i <= 10; i++ {
		var o int64
		if i >= 0 {
			o = 1024 << (2 * i)
		}
		label := []byte(padOffset(o))
		for j := range label {
			if pos := o + int64(j) - off; pos >= 0 && pos < int64(len(p)) {
				p[pos] = label[j]
			}
		}
	}
	return len(p), nil
}

func TestPartialMD5GoldenVectors(t *testing.T) {
	cases := []struct {
		size int
		want string
	}{
		{500, "21f0df72cce9bc7da8dae2512ee5feed"},
		{1024, "f4cd1641040a17288bb6104d9e66bdb5"},
		{1025, "170a888db01c00d8fc3e5d8d84de5838"},
		{2048, "d0e59a0c7b893c3b8d6a9bddbd64e631"},
		{3000, "d0e59a0c7b893c3b8d6a9bddbd64e631"},
		{200000, "1784b150454ef4cf6780ceb94af0386f"},
		{1050000, "0fca5c751677ecbc2dcfe80ea75ace32"},
	}
	for _, tc := range cases {
		got, err := hash.PartialMD5(bytes.NewReader(pattern(tc.size)), int64(tc.size))
		if err != nil {
			t.Fatalf("PartialMD5(%d) error: %v", tc.size, err)
		}
		if got != tc.want {
			t.Fatalf("PartialMD5(%d) = %q, want %q", tc.size, got, tc.want)
		}
	}

	gotSparse, err := hash.PartialMD5(sparseReader{}, sparseSize)
	if err != nil {
		t.Fatalf("PartialMD5(sparse) error: %v", err)
	}
	if gotSparse != "266ff27c24919f4cec96f90f9b3231ca" {
		t.Fatalf("PartialMD5(sparse) = %q, want 266ff27c24919f4cec96f90f9b3231ca", gotSparse)
	}

	tmp := filepath.Join(t.TempDir(), "sample.bin")
	if err := os.WriteFile(tmp, pattern(2048), 0o600); err != nil {
		t.Fatal(err)
	}
	gotFile, sz, err := hash.PartialMD5File(tmp)
	if err != nil || sz != 2048 || gotFile != "d0e59a0c7b893c3b8d6a9bddbd64e631" {
		t.Fatalf("PartialMD5File = (%q, %d, %v)", gotFile, sz, err)
	}
}

func TestIsValidBookHashAndWorkID(t *testing.T) {
	if !hash.IsValidBookHash("0123456789abcdef0123456789abcdef") {
		t.Fatal("expected valid 32-hex book hash")
	}
	for _, bad := range []string{"", "0123456789abcdef", "0123456789ABCDEF0123456789ABCDEF", "g123456789abcdef0123456789abcdef", "a_0123456789abcdef"} {
		if hash.IsValidBookHash(bad) {
			t.Fatalf("expected IsValidBookHash(%q) == false", bad)
		}
	}
	if !hash.IsValidWorkID("wk_0123456789abcdef0123456789abcdef") {
		t.Fatal("expected valid work ID")
	}
	if hash.IsValidWorkID("0123456789abcdef0123456789abcdef") {
		t.Fatal("expected missing wk_ prefix to fail")
	}
}

func TestFormatPriorityTable(t *testing.T) {
	want := []protocol.BookFormat{
		protocol.BookFormatEPUB,
		protocol.BookFormatAZW3,
		protocol.BookFormatMOBI,
		protocol.BookFormatAZW,
		protocol.BookFormatFB2,
		protocol.BookFormatFBZ,
		protocol.BookFormatCBZ,
		protocol.BookFormatPDF,
		protocol.BookFormatTXT,
		protocol.BookFormatMD,
		protocol.BookFormatCBR,
	}
	got := hash.FormatPriorityTable()
	if !slices.Equal(got, want) {
		t.Fatalf("FormatPriorityTable = %v, want %v", got, want)
	}
	for i := 0; i < len(want)-1; i++ {
		if hash.CompareFormats(want[i], want[i+1]) >= 0 {
			t.Fatalf("expected %s < %s priority", want[i], want[i+1])
		}
	}
	if hash.FormatPriority("epub") != 0 || hash.FormatPriority("UNKNOWN") != 100 {
		t.Fatalf("unexpected FormatPriority ranks")
	}
}
