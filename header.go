package goish

import (
	"bytes"
	"encoding/binary"
	"strings"
	"time"
)

// Header describes a file stored in an ish stream.
type Header struct {
	// Name is the file name. On encoding, only the base name is stored.
	// The binary header holds an MS-DOS style 8.3 name; the full name is
	// kept in the "<<< name ... >>>" comment line and restored on decoding.
	Name string
	// Size is the file size in bytes.
	Size int64
	// ModTime is the modification time (stored with 2 second precision
	// in local time). The zero value means no time stamp.
	ModTime time.Time
	// OS is the OS type code of the header (0 by default).
	OS byte
	// Mode is the encoding mode. It is set by the decoder.
	Mode Mode
}

// MaxSize is the largest file size an ish header can hold.
const MaxSize = 1<<32 - 1

// Header field offsets (all multi-byte integers are little endian).
const (
	hdrSequence = 0  // always 0
	hdrVolume   = 1  // 0: single volume
	hdrSize     = 2  // [4] file size
	hdrLine     = 6  // [2] bytes per line
	hdrBlock    = 8  // [2] lines per block
	hdrOrgbit   = 10 // 8: jis8, 16: others
	hdrIshbit   = 11 // 8: jis8, 13: jis7, 15: sjis, 14: non-kana sjis
	hdrNode     = 12 // [8] base name, space padded
	hdrExt      = 20 // [3] extension, space padded
	hdrOS       = 24
	hdrExttype  = 25 // 1: new style
	hdrFlag     = 26 // bit 0: time stamp is valid
	hdrDate     = 27 // [4] MS-DOS time and date
	hdrLen      = 61 // header length without CRC
)

// headerLineBytes is the binary length of the header line (jis7 line).
const headerLineBytes = 63

func baseName(name string) string {
	if i := strings.LastIndexAny(name, `/\:`); i >= 0 {
		name = name[i+1:]
	}
	return name
}

// splitName splits a file name into MS-DOS style node (8) and extension (3).
func splitName(name string) (node, ext []byte) {
	node = bytes.Repeat([]byte{' '}, 8)
	ext = bytes.Repeat([]byte{' '}, 3)
	n, e := name, ""
	if i := strings.LastIndexByte(name, '.'); i >= 0 {
		n, e = name[:i], name[i+1:]
	}
	copy(node, n)
	copy(ext, e)
	return node, ext
}

func joinName(node, ext []byte) string {
	n := string(node)
	if i := strings.IndexByte(n, ' '); i >= 0 {
		n = n[:i]
	}
	e := string(ext)
	if i := strings.IndexByte(e, ' '); i >= 0 {
		e = e[:i]
	}
	if e != "" {
		return n + "." + e
	}
	return n
}

func dosTime(t time.Time) uint32 {
	t = t.Local()
	y := t.Year()
	if y < 1980 {
		return 1<<21 | 1<<16 // 1980-01-01 00:00:00
	}
	if y > 2107 {
		y = 2107
	}
	return uint32(y-1980)<<25 | uint32(t.Month())<<21 | uint32(t.Day())<<16 |
		uint32(t.Hour())<<11 | uint32(t.Minute())<<5 | uint32(t.Second()/2)
}

func fromDOSTime(v uint32) time.Time {
	return time.Date(
		int(v>>25)+1980, time.Month(v>>21&0x0f), int(v>>16&0x1f),
		int(v>>11&0x1f), int(v>>5&0x3f), int(v&0x1f)*2, 0, time.Local)
}

// marshalHeader builds the binary header line (with CRC).
func marshalHeader(h *Header, mi modeInfo) []byte {
	p := make([]byte, headerLineBytes)
	binary.LittleEndian.PutUint32(p[hdrSize:], uint32(h.Size))
	binary.LittleEndian.PutUint16(p[hdrLine:], uint16(mi.bytes))
	binary.LittleEndian.PutUint16(p[hdrBlock:], uint16(mi.bytes-1))
	p[hdrOrgbit] = mi.orgbit
	p[hdrIshbit] = mi.ishbit
	node, ext := splitName(baseName(h.Name))
	copy(p[hdrNode:], node)
	copy(p[hdrExt:], ext)
	p[hdrOS] = h.OS
	p[hdrExttype] = 1
	if !h.ModTime.IsZero() {
		p[hdrFlag] = 1
		binary.LittleEndian.PutUint32(p[hdrDate:], dosTime(h.ModTime))
	}
	putCRC(p, hdrLen)
	return p
}

// parseHeaderLine tries to parse an ish header line.
// ok is false if the line is not a header line.
// volume is the volume number (0 for a single volume file).
func parseHeaderLine(line []byte) (h *Header, lineBytes int, volume byte, ok bool) {
	if len(line) < 76 || len(line) > 81 {
		return nil, 0, 0, false
	}
	var p []byte
	switch line[0] {
	case '!':
		p, ok = decodeLine(JIS7, line)
	case '#':
		p, ok = decodeLine(JIS8, line)
	}
	if !ok || len(p) <= 60 || !validCRC(p) || p[hdrSequence] != 0 {
		return nil, 0, 0, false
	}
	h = &Header{
		Name: joinName(p[hdrNode:hdrNode+8], p[hdrExt:hdrExt+3]),
		Size: int64(binary.LittleEndian.Uint32(p[hdrSize:])),
		OS:   p[hdrOS],
	}
	if p[hdrFlag]&1 != 0 {
		h.ModTime = fromDOSTime(binary.LittleEndian.Uint32(p[hdrDate:]))
	}
	lineBytes = int(binary.LittleEndian.Uint16(p[hdrLine:]))
	m, known := modeFromIshbit(p[hdrIshbit])
	if !known {
		m = Mode(-int(p[hdrIshbit])) // unsupported; reported by the decoder
	}
	h.Mode = m
	return h, lineBytes, p[hdrVolume], true
}

// restoreLongName returns the long name from a "<<< name" comment line
// if it is consistent with the 8.3 name of the header.
func restoreLongName(short, long string) string {
	if long == "" || long == short {
		return short
	}
	i := 0
	for i < len(short) && i < len(long) && i < 8 && short[i] == long[i] {
		i++
	}
	if i < len(long) && (i == len(short) || short[i] == '.' || i == 8) {
		return long
	}
	return short
}
