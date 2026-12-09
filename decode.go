package goish

import (
	"bufio"
	"bytes"
	"errors"
	"fmt"
	"io"
)

var (
	// ErrCRC means the CRC of the decoded file does not match.
	ErrCRC = errors.New("goish: CRC error")
	// ErrTooManyErrors means a block lost too many lines to be corrected.
	ErrTooManyErrors = errors.New("goish: too many errors")
	// ErrTruncated means the ish data ended before the whole file was decoded.
	ErrTruncated = errors.New("goish: unexpected end of ish data")
	// ErrUnsupported means the ish data uses an unsupported format
	// (non-kana sjis or multi-volume).
	ErrUnsupported = errors.New("goish: unsupported ish format")
)

// DecodeError is returned when a file in an ish stream cannot be decoded.
type DecodeError struct {
	Header *Header
	Err    error
}

func (e *DecodeError) Error() string {
	return fmt.Sprintf("%s: %v", e.Header.Name, e.Err)
}

func (e *DecodeError) Unwrap() error {
	return e.Err
}

// Decoder reads files from an ish stream.
// Lines that are not part of ish data (mail headers, comments, etc.) are skipped.
type Decoder struct {
	br       *bufio.Reader
	pending  []byte
	longName string
}

// NewDecoder returns a new Decoder reading from r.
func NewDecoder(r io.Reader) *Decoder {
	return &Decoder{br: bufio.NewReader(r)}
}

// Decode decodes all files in r. Files that cannot be decoded are skipped
// and their errors are joined into the returned error.
func Decode(r io.Reader) ([]*File, error) {
	d := NewDecoder(r)
	var files []*File
	var errs []error
	for {
		f, err := d.Next()
		if err == io.EOF {
			break
		}
		var de *DecodeError
		if errors.As(err, &de) {
			errs = append(errs, err)
			continue
		} else if err != nil {
			return files, err
		}
		files = append(files, f)
	}
	return files, errors.Join(errs...)
}

// Next decodes the next file of the stream. It returns io.EOF when there are
// no more files. If a file cannot be decoded, it returns a *DecodeError and
// the next call continues with the rest of the stream.
//
// The returned Name comes from the input and may contain path elements;
// sanitize it before using it as a file path.
func (d *Decoder) Next() (*File, error) {
	for {
		line, err := d.readLine()
		if err != nil {
			return nil, err
		}

		if name, ok := commentName(line); ok {
			d.longName = name
			continue
		}

		h, lineBytes, volume, ok := parseHeaderLine(line)
		if !ok {
			continue
		}
		h.Name = restoreLongName(h.Name, d.longName)
		d.longName = ""

		mi, err := h.Mode.info()
		if err != nil || mi.bytes != lineBytes || volume != 0 {
			return nil, &DecodeError{Header: h, Err: ErrUnsupported}
		}

		data, err := d.body(h, mi, line)
		if err != nil {
			return nil, &DecodeError{Header: h, Err: err}
		}
		return &File{Header: *h, Data: data}, nil
	}
}

func (d *Decoder) readLine() ([]byte, error) {
	if d.pending != nil {
		line := d.pending
		d.pending = nil
		return line, nil
	}
	line, err := d.br.ReadBytes('\n')
	if err != nil && (err != io.EOF || len(line) == 0) {
		return nil, err
	}
	return bytes.TrimRight(line, "\r\n \t"), nil
}

func commentName(line []byte) (string, bool) {
	rest, ok := bytes.CutPrefix(line, []byte("<<< "))
	if !ok {
		return "", false
	}
	name, _, _ := bytes.Cut(rest, []byte(" "))
	return string(name), true
}

func isStartOfFile(line []byte) bool {
	if _, ok := commentName(line); ok {
		return true
	}
	_, _, _, ok := parseHeaderLine(line)
	return ok
}

// body decodes the data lines of a file.
func (d *Decoder) body(h *Header, mi modeInfo, headerLine []byte) ([]byte, error) {
	l := mi.bytes - 2
	body := l - 1
	size := int(h.Size)
	total := size + 2

	var out bytes.Buffer
	out.Grow(min(total, 1<<20))

	rows := newBlock(l)
	have := make([]bool, l+3)
	var sumh []byte
	last := 0
	started := false

	flush := func(final bool) error {
		if !started {
			return nil
		}
		remaining := total - out.Len()
		need := min(body, (remaining+body-1)/body)
		var lost []int
		for r := 1; r <= need; r++ {
			if !have[r] {
				lost = append(lost, r)
			}
		}
		if len(lost) > 0 {
			if !have[l] {
				lost = append(lost, l)
			}
			if !recoverRows(rows, l, lost, sumh) {
				if final {
					return ErrTruncated
				}
				return ErrTooManyErrors
			}
		}
		for r := 1; r <= need; r++ {
			out.Write(rows[r][1 : 1+min(body, total-out.Len())])
		}
		rows = newBlock(l)
		clear(have)
		sumh = nil
		last = 0
		started = false
		return nil
	}

	for out.Len() < total {
		line, err := d.readLine()
		if err == io.EOF {
			if err := flush(true); err != nil {
				return nil, err
			}
			if out.Len() < total {
				return nil, ErrTruncated
			}
			break
		} else if err != nil {
			return nil, err
		}

		var p []byte
		ok := len(line) == mi.chars
		if ok {
			p, ok = decodeLine(h.Mode, line)
			ok = ok && len(p) == mi.bytes && validCRC(p)
		}
		if !ok {
			if bytes.Equal(line, headerLine) {
				continue // repeated header line
			}
			if isStartOfFile(line) {
				d.pending = line
				if err := flush(true); err != nil {
					return nil, err
				}
				if out.Len() < total {
					return nil, ErrTruncated
				}
				break
			}
			continue
		}

		row := int(p[0])
		if row == 0 || row == l+1 || row > l+2 {
			continue
		}
		if row < last {
			if err := flush(false); err != nil {
				return nil, err
			}
		}
		if row == l+2 {
			sumh = p[:l]
		} else {
			copy(rows[row], p[:l])
		}
		have[row] = true
		last = row
		started = true
		if row == l+2 {
			if err := flush(false); err != nil {
				return nil, err
			}
		}
	}

	data := out.Bytes()
	crc := ^crc16(0xffff, data[:size])
	if data[size] != byte(crc>>8) || data[size+1] != byte(crc) {
		return nil, ErrCRC
	}
	return data[:size:size], nil
}
