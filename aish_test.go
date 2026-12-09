package goish

import (
	"bytes"
	"os"
	"testing"
	"time"
)

// The files in testdata were encoded by aish 1.13, an ish-compatible encoder.

var aishFixtures = map[Mode]string{
	SJIS: "testdata/aish_s.ish",
	JIS7: "testdata/aish_7.ish",
	JIS8: "testdata/aish_8.ish",
}

func TestDecodeAish(t *testing.T) {
	want, err := os.ReadFile("testdata/sample.bin")
	if err != nil {
		t.Fatal(err)
	}
	for m, path := range aishFixtures {
		in, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		f := decodeOne(t, in)
		if !bytes.Equal(f.Data, want) || f.Name != "sample.bin" || f.Mode != m {
			t.Fatalf("%s: mismatch: %+v", path, f.Header)
		}
		y, mo, d := f.ModTime.Date()
		if y != 2020 || mo != 5 || d != 6 || f.ModTime.Hour() != 7 || f.ModTime.Minute() != 8 || f.ModTime.Second() != 10 {
			t.Fatalf("%s: bad time %v", path, f.ModTime)
		}
	}
}

// TestEncodeLikeAish checks that the output matches aish line by line,
// except comment lines and the diagonal checksum lines (aish 1.13 computes
// them incorrectly, so they cannot be used for error correction).
func TestEncodeLikeAish(t *testing.T) {
	data, err := os.ReadFile("testdata/sample.bin")
	if err != nil {
		t.Fatal(err)
	}
	mt := time.Date(2020, 5, 6, 7, 8, 10, 0, time.Local)
	for m, path := range aishFixtures {
		want, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		got := encode(t, &File{Header: Header{Name: "sample.bin", ModTime: mt}, Data: data}, &EncodeOptions{Mode: m, CRLF: true})
		filter := func(p []byte) [][]byte {
			var lines [][]byte
			for _, l := range bytes.Split(p, []byte("\n")) {
				l = bytes.TrimSuffix(l, []byte("\r"))
				if bytes.HasPrefix(l, []byte("<<< ")) || bytes.HasPrefix(l, []byte("--- ")) || len(l) == 0 {
					continue
				}
				lines = append(lines, l)
			}
			return lines
		}
		g, w := filter(got), filter(want)
		if len(g) != len(w) {
			t.Fatalf("%v: %d lines, want %d", m, len(g), len(w))
		}
		mi := modeInfos[m]
		for i := range g {
			if p, ok := decodeLine(m, w[i]); ok && len(p) == mi.bytes && int(p[0]) == mi.bytes {
				continue // diagonal checksum line
			}
			if !bytes.Equal(g[i], w[i]) {
				t.Fatalf("%v: line %d differs:\n got %q\nwant %q", m, i+1, g[i], w[i])
			}
		}
	}
}
