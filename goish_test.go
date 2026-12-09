package goish

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"math/rand/v2"
	"strings"
	"testing"
	"time"
)

var allModes = []Mode{SJIS, JIS7, JIS8}

func randBytes(n int, seed uint64) []byte {
	r := rand.New(rand.NewPCG(seed, seed))
	p := make([]byte, n)
	for i := range p {
		p[i] = byte(r.Uint32())
	}
	return p
}

func encode(t *testing.T, f *File, opts *EncodeOptions) []byte {
	t.Helper()
	var buf bytes.Buffer
	if err := Encode(&buf, f, opts); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func decodeOne(t *testing.T, p []byte) *File {
	t.Helper()
	files, err := Decode(bytes.NewReader(p))
	if err != nil {
		t.Fatal(err)
	}
	if len(files) != 1 {
		t.Fatalf("got %d files", len(files))
	}
	return files[0]
}

func TestCRCTable(t *testing.T) {
	// Values of the CRC table used by ish.
	want := map[int]uint16{1: 0x1021, 16: 0x1231, 255: 0x1ef0}
	for i, v := range want {
		if crcTable[i] != v {
			t.Errorf("crcTable[%d] = %#x, want %#x", i, crcTable[i], v)
		}
	}
}

func TestSumhMagic(t *testing.T) {
	// Constants used by ish decoders for the jis7, jis8 and sjis formats.
	want := map[Mode]byte{JIS7: 0x9d, JIS8: 0x1a, SJIS: 0x04}
	for m, v := range want {
		if got := sumhMagic(modeInfos[m].bytes - 2); got != v {
			t.Errorf("%v: got %#x, want %#x", m, got, v)
		}
	}
}

func TestTables(t *testing.T) {
	if len(enc7) != 91 || len(enc8) != 128 || len(encS0) != 182 || len(encS1) != 182 {
		t.Fatal("bad table length")
	}
	for name, tbl := range map[string][]byte{"enc7": enc7, "enc8": enc8, "encS0": encS0, "encS1": encS1} {
		seen := map[byte]bool{}
		for _, c := range tbl {
			if seen[c] {
				t.Errorf("%s: duplicate %#x", name, c)
			}
			seen[c] = true
		}
	}
	// Spot checks against the decode tables of ish.
	if decS0[0x27] != 0x3e || decS0[0x30] != 0x56 || decS0[0x98] != invalid || decS1[0x80] != 0x3e {
		t.Error("sjis decode table mismatch")
	}
	if dec8[0x3f] != 0x07 || dec8[0x2f] != 0x08 || dec7[0x24] != 0x02 || dec7[0x23] != invalid {
		t.Error("decode table mismatch")
	}
}

func TestLineRoundTrip(t *testing.T) {
	for _, m := range allModes {
		mi := modeInfos[m]
		for seed := range uint64(200) {
			p := randBytes(mi.bytes, seed)
			s := encodeLine(m, p)
			if len(s) != mi.chars {
				t.Fatalf("%v: %d chars, want %d", m, len(s), mi.chars)
			}
			got, ok := decodeLine(m, s)
			if !ok || !bytes.Equal(got, p) {
				t.Fatalf("%v: round trip failed: %x != %x", m, got, p)
			}
		}
	}
}

func TestEncodedCharacters(t *testing.T) {
	data := randBytes(20000, 1)
	for _, m := range allModes {
		out := encode(t, &File{Header: Header{Name: "a.bin"}, Data: data}, &EncodeOptions{Mode: m})
		for _, line := range bytes.Split(out, []byte("\n")) {
			if len(line) == 0 || line[0] == '<' || line[0] == '-' && line[1] == '-' {
				continue
			}
			for i := 0; i < len(line); i++ {
				c := line[i]
				switch {
				case c <= 0x20 || c == 0x7f:
					t.Fatalf("%v: control or space character %#x", m, c)
				case m == JIS7 && c >= 0x80:
					t.Fatalf("jis7: 8-bit character %#x", c)
				case m == SJIS && isLead(c):
					i++
					if i == len(line) || line[i] < 0x40 || line[i] == 0x7f || line[i] > 0xfc {
						t.Fatalf("sjis: bad double-byte character")
					}
				}
			}
		}
	}
}

func TestRoundTrip(t *testing.T) {
	mt := time.Date(2026, 12, 9, 21, 56, 10, 0, time.Local)
	for _, m := range allModes {
		body := modeInfos[m].bytes - 3
		sizes := []int{0, 1, 2, 3, body - 2, body - 1, body, body + 1,
			body*body - 2, body*body - 1, body * body, body*body + 1, 100000}
		for _, size := range sizes {
			for _, noSum := range []bool{false, true} {
				t.Run(fmt.Sprintf("%v/%d/%v", m, size, noSum), func(t *testing.T) {
					in := &File{Header: Header{Name: "dir/test-file.tar.gz", ModTime: mt, OS: 3}, Data: randBytes(size, uint64(size))}
					out := encode(t, in, &EncodeOptions{Mode: m, NoChecksum: noSum, CRLF: size%2 == 0})
					f := decodeOne(t, out)
					if !bytes.Equal(f.Data, in.Data) {
						t.Fatal("data mismatch")
					}
					if f.Name != "test-file.tar.gz" || f.Size != int64(size) || f.Mode != m || f.OS != 3 || !f.ModTime.Equal(mt) {
						t.Fatalf("header mismatch: %+v", f.Header)
					}
				})
			}
		}
	}
}

func TestShortName(t *testing.T) {
	in := &File{Header: Header{Name: "verylongname.tar.gz"}, Data: []byte("hello")}
	out := encode(t, in, nil)
	// Without the comment line, the 8.3 name of the header is used.
	_, rest, _ := bytes.Cut(out, []byte("\n"))
	if f := decodeOne(t, rest); f.Name != "verylong.gz" || !f.ModTime.IsZero() {
		t.Fatalf("got %q %v", f.Name, f.ModTime)
	}
}

func dataLines(out []byte) (head []string, lines []string) {
	all := strings.Split(strings.TrimSuffix(string(out), "\n"), "\n")
	return all[:4], all[4:]
}

func TestErrorCorrection(t *testing.T) {
	for _, m := range allModes {
		body := modeInfos[m].bytes - 3
		data := randBytes(body*body*2+100, 7)
		out := encode(t, &File{Header: Header{Name: "x.bin"}, Data: data}, &EncodeOptions{Mode: m, TitleInterval: -1})
		head, lines := dataLines(out)
		// lines: block 1 = [0, body) data, body = sumv, body+1 = sumh
		cases := map[string][]int{
			"one data line":        {5},
			"two data lines":       {0, body - 1},
			"adjacent data lines":  {10, 11},
			"data and sumv":        {3, body},
			"data and sumh":        {3, body + 1},
			"sumv and sumh":        {body, body + 1},
			"one in each block":    {1, body + 2 + 1},
			"last block two lines": {2*(body+2) + 0, 2*(body+2) + 1},
		}
		for name, drop := range cases {
			t.Run(fmt.Sprintf("%v/%s", m, name), func(t *testing.T) {
				var buf bytes.Buffer
				buf.WriteString(strings.Join(head, "\n") + "\n")
				for i, l := range lines {
					skip := false
					for _, d := range drop {
						if d == i {
							skip = true
						}
					}
					if skip {
						if i%2 == 0 {
							continue // dropped line
						}
						l = l[:10] + "!" + l[11:] // corrupted line
					}
					buf.WriteString(l + "\n")
				}
				f := decodeOne(t, buf.Bytes())
				if !bytes.Equal(f.Data, data) {
					t.Fatal("data mismatch")
				}
			})
		}

		t.Run(fmt.Sprintf("%v/three lines", m), func(t *testing.T) {
			var buf bytes.Buffer
			buf.WriteString(strings.Join(head, "\n") + "\n")
			for i, l := range lines {
				if i == 1 || i == 2 || i == 3 {
					continue
				}
				buf.WriteString(l + "\n")
			}
			_, err := Decode(&buf)
			if !errors.Is(err, ErrTooManyErrors) {
				t.Fatalf("got %v", err)
			}
		})
	}
}

func TestNoisyStream(t *testing.T) {
	a := &File{Header: Header{Name: "a.txt"}, Data: []byte("first file")}
	b := &File{Header: Header{Name: "b.dat"}, Data: randBytes(5000, 3)}
	var buf bytes.Buffer
	buf.WriteString("From: someone\nSubject: files\n\n")
	buf.Write(encode(t, a, &EncodeOptions{Mode: JIS7}))
	buf.WriteString("\nsome text between files\n> quoted\n")
	encB := encode(t, b, &EncodeOptions{Mode: SJIS, TitleInterval: 10, CRLF: true})
	// Insert garbage lines in the middle of the data.
	lines := bytes.SplitAfter(encB, []byte("\n"))
	for i, l := range lines {
		buf.Write(l)
		if i%17 == 5 {
			buf.WriteString("garbage line\r\n")
		}
	}
	buf.WriteString("-- \nsignature\n")

	files, err := Decode(&buf)
	if err != nil {
		t.Fatal(err)
	}
	if len(files) != 2 || files[0].Name != "a.txt" || !bytes.Equal(files[0].Data, a.Data) ||
		files[1].Name != "b.dat" || !bytes.Equal(files[1].Data, b.Data) {
		t.Fatalf("unexpected result: %d files", len(files))
	}
}

func TestTruncated(t *testing.T) {
	data := randBytes(30000, 9)
	a := encode(t, &File{Header: Header{Name: "a.bin"}, Data: data}, nil)
	b := encode(t, &File{Header: Header{Name: "b.bin"}, Data: []byte("ok")}, nil)
	in := append(append([]byte{}, a[:len(a)/2]...), b...)

	d := NewDecoder(bytes.NewReader(in))
	_, err := d.Next()
	var de *DecodeError
	if !errors.As(err, &de) || !errors.Is(err, ErrTruncated) || de.Header.Name != "a.bin" {
		t.Fatalf("got %v", err)
	}
	f, err := d.Next()
	if err != nil || f.Name != "b.bin" || string(f.Data) != "ok" {
		t.Fatalf("got %v %v", f, err)
	}
	if _, err := d.Next(); err != io.EOF {
		t.Fatalf("got %v", err)
	}
}

func TestEncodeReaderShort(t *testing.T) {
	err := EncodeReader(io.Discard, strings.NewReader("abc"), &Header{Name: "a", Size: 10}, nil)
	if !errors.Is(err, io.ErrUnexpectedEOF) {
		t.Fatalf("got %v", err)
	}
}
