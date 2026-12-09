package goish

import (
	"bufio"
	"bytes"
	"errors"
	"fmt"
	"io"
	"strconv"
)

// DefaultTitleInterval is the default interval of "--- name (n/m) ---" lines.
const DefaultTitleInterval = 200

// EncodeOptions controls encoding.
type EncodeOptions struct {
	// Mode is the encoding mode (SJIS by default).
	Mode Mode
	// NoChecksum omits the checksum lines and the extra header lines.
	// The output is smaller but errors can no longer be corrected.
	NoChecksum bool
	// TitleInterval is the interval of title lines inserted in the output.
	// 0 means DefaultTitleInterval; a negative value disables them.
	TitleInterval int
	// CRLF terminates lines with CR LF instead of LF.
	CRLF bool
}

// File is a file decoded from (or to be encoded to) an ish stream.
type File struct {
	Header
	Data []byte
}

// Encode writes f to w as an ish stream.
// f.Size is ignored; the length of f.Data is used.
func Encode(w io.Writer, f *File, opts *EncodeOptions) error {
	h := f.Header
	h.Size = int64(len(f.Data))
	return EncodeReader(w, bytes.NewReader(f.Data), &h, opts)
}

// EncodeReader reads h.Size bytes from r and writes them to w as an ish stream.
func EncodeReader(w io.Writer, r io.Reader, h *Header, opts *EncodeOptions) error {
	if opts == nil {
		opts = &EncodeOptions{}
	}
	mi, err := opts.Mode.info()
	if err != nil {
		return err
	}
	if h.Size < 0 || h.Size > MaxSize {
		return fmt.Errorf("goish: file size %d out of range", h.Size)
	}

	name := baseName(h.Name)
	if name == "" {
		return errors.New("goish: empty file name")
	}

	step := opts.TitleInterval
	if step == 0 {
		step = DefaultTitleInterval
	}
	if step <= 2 {
		step = -1
	}

	bw := bufio.NewWriter(w)
	eol := "\n"
	if opts.CRLF {
		eol = "\r\n"
	}

	l := mi.bytes - 2
	body := mi.bytes - 3
	size := int(h.Size)

	// Estimated number of lines (shown in the comment line only).
	total := size/body + 1 + 5
	if opts.NoChecksum {
		total -= 2
	} else {
		total += (size/(body*body) + 1) * 2
	}
	if step > 0 && total != step {
		total += total / step
	}

	if _, err := fmt.Fprintf(bw, "<<< %s %d byte (%s) [%d lines] goish >>>%s", name, size, mi.name, total, eol); err != nil {
		return err
	}

	lw := &lineWriter{w: bw, eol: eol, name: name, total: total, step: step, line: 1, next: step - 1}

	hdr := encodeLine(JIS7, marshalHeader(h, mi))
	lw.print(hdr)
	if !opts.NoChecksum {
		lw.print(hdr)
		lw.print(hdr)
	}

	// The data stream is the file followed by the complemented CRC16 of the file.
	stream := &crcReader{r: r, remain: int64(size), crc: 0xffff}
	nlines := (size + 2 + body - 1) / body
	var rows [][]byte
	line := make([]byte, mi.bytes)

	for i := range nlines {
		row := i%body + 1
		if row == 1 {
			rows = newBlock(l)
		}
		data := rows[row][1:]
		if _, err := io.ReadFull(stream, data[:min(body, size+2-i*body)]); err != nil {
			if errors.Is(err, io.EOF) {
				err = io.ErrUnexpectedEOF
			}
			return err
		}

		copy(line, rows[row])
		putCRC(line, l)
		lw.print(encodeLine(opts.Mode, line))

		if (row == body || i == nlines-1) && !opts.NoChecksum {
			sumv, sumh := checksums(rows, l)
			for _, s := range [][]byte{sumv, sumh} {
				copy(line, s)
				putCRC(line, l)
				lw.print(encodeLine(opts.Mode, line))
			}
		}
	}

	lw.line++
	lw.title()

	if lw.err != nil {
		return lw.err
	}
	return bw.Flush()
}

type crcReader struct {
	r       io.Reader
	remain  int64
	crc     uint16
	trailer []byte
}

func (c *crcReader) Read(p []byte) (int, error) {
	if c.remain > 0 {
		if int64(len(p)) > c.remain {
			p = p[:c.remain]
		}
		n, err := c.r.Read(p)
		c.crc = crc16(c.crc, p[:n])
		c.remain -= int64(n)
		if err == io.EOF && c.remain > 0 {
			err = io.ErrUnexpectedEOF
		} else if err == io.EOF {
			err = nil
		}
		return n, err
	}
	if c.trailer == nil {
		crc := ^c.crc
		c.trailer = []byte{byte(crc >> 8), byte(crc)}
	}
	if len(c.trailer) == 0 {
		return 0, io.EOF
	}
	n := copy(p, c.trailer)
	c.trailer = c.trailer[n:]
	return n, nil
}

type lineWriter struct {
	w         *bufio.Writer
	eol       string
	name      string
	total     int
	step      int
	line      int
	next      int
	lastTitle int
	err       error
}

func (lw *lineWriter) print(s []byte) {
	lw.write(s)
	lw.write([]byte(lw.eol))
	lw.line++
	if lw.line == lw.next {
		lw.line++
		lw.title()
		lw.next += lw.step
	}
}

func (lw *lineWriter) title() {
	if lw.line == lw.lastTitle {
		return
	}
	lw.write([]byte("--- " + lw.name + " (" + strconv.Itoa(lw.line) + "/" + strconv.Itoa(lw.total) + ") ---" + lw.eol))
	lw.lastTitle = lw.line
}

func (lw *lineWriter) write(p []byte) {
	if lw.err == nil {
		_, lw.err = lw.w.Write(p)
	}
}
