# goish

[![CI](https://github.com/winebarrel/goish/actions/workflows/ci.yml/badge.svg)](https://github.com/winebarrel/goish/actions/workflows/ci.yml)
<!-- [![codecov](https://codecov.io/gh/winebarrel/goish/graph/badge.svg)](https://codecov.io/gh/winebarrel/goish) -->

An implementation of [ish](https://ja.wikipedia.org/wiki/Ish), the binary-to-text encoding used on Japanese BBSes and NetNews, in Go.
It can be used as a command and as a library.

* Supports the `sjis` (shift-jis), `jis7` (7bit) and `jis8` (8bit) formats.
* Error correction with checksum lines (up to two lost or broken lines per block).
* Decoding skips non-ish lines, so mail and BBS logs can be decoded as they are. A stream can contain multiple files.
* Long file names are restored from the `<<< name ... >>>` comment line.
* Not supported: non-kana shift-jis format, multi-volume format.

## Installation

```sh
go install github.com/winebarrel/goish/cmd/ish@latest
```

## Usage

```
Usage:
  ish [-l] [-f] [-o FILE] [-x NAME] [FILE ...]   decode ish text (stdin if no FILE)
  ish -s|-7|-8 [-i] [-t N] [-crlf] [-n NAME] [-o FILE] FILE ...   encode files

Options:
  -7    encode in jis 7bit format
  -8    encode in jis 8bit format
  -crlf
        use CR LF line endings
  -f    overwrite existing files
  -i    encode without checksum lines (no error correction)
  -l    list files in ish text without extracting
  -n string
        file name stored in the ish header (encode)
  -o string
        output file ("-" for stdout)
  -s    encode in shift-jis format
  -t int
        interval of title lines (0: none) (default 200)
  -version
        print version
  -x string
        extract only the file with this name
```

```sh
# encode (writes foo.lzh.ish)
ish -s foo.lzh
ish -7 -o - foo.lzh > foo.ish

# decode
ish foo.ish
ish -l bbs.log
cat part1.txt part2.txt | ish
ish -o - foo.ish | tar xzf -
```

Decoded files are written to the current directory with the name in the ish data (directory components are removed). Existing files are not overwritten unless `-f` is given.

## Library

```go
import "github.com/winebarrel/goish"

// encode
err := goish.Encode(w, &goish.File{
	Header: goish.Header{Name: "foo.lzh", ModTime: time.Now()},
	Data:   data,
}, &goish.EncodeOptions{Mode: goish.SJIS})

// or stream from an io.Reader
err = goish.EncodeReader(w, r, &goish.Header{Name: "foo.lzh", Size: size}, nil)

// decode all files
files, err := goish.Decode(r)

// decode one by one
d := goish.NewDecoder(r)
for {
	f, err := d.Next()
	if err == io.EOF {
		break
	}
	var de *goish.DecodeError
	if errors.As(err, &de) {
		// broken file (goish.ErrCRC, goish.ErrTooManyErrors, ...); continue with the next one
		continue
	} else if err != nil {
		return err
	}
	fmt.Println(f.Name, f.Size, f.ModTime, f.Mode, len(f.Data))
}
```

`File.Name` comes from the input; sanitize it before using it as a path.

## Compatibility

The output was checked against [aish](https://sources.debian.org/src/aish/) 1.13, an ish-compatible encoder:
header, data and vertical checksum lines are byte-identical, and each tool decodes the other's output.
aish 1.13 (C version) writes wrong diagonal checksum lines, so files encoded by aish cannot be error-corrected
(by aish or goish), while files encoded by goish can be error-corrected by both.
