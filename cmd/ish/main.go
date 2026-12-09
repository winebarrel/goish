// Command ish encodes binary files to ish text and decodes ish text to binary files.
package main

import (
	"bytes"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/winebarrel/goish"
)

var version = "dev"

type options struct {
	sjis, jis7, jis8 bool
	noSum            bool
	interval         int
	crlf             bool
	name             string
	output           string
	force            bool
	list             bool
	extract          string
	version          bool
}

func usage() {
	fmt.Fprintf(os.Stderr, `Usage:
  ish [-l] [-f] [-o FILE] [-x NAME] [FILE ...]   decode ish text (stdin if no FILE)
  ish -s|-7|-8 [-i] [-t N] [-crlf] [-n NAME] [-o FILE] FILE ...   encode files

Options:
`)
	flag.PrintDefaults()
}

func main() {
	var o options
	flag.BoolVar(&o.sjis, "s", false, "encode in shift-jis format")
	flag.BoolVar(&o.jis7, "7", false, "encode in jis 7bit format")
	flag.BoolVar(&o.jis8, "8", false, "encode in jis 8bit format")
	flag.BoolVar(&o.noSum, "i", false, "encode without checksum lines (no error correction)")
	flag.IntVar(&o.interval, "t", goish.DefaultTitleInterval, "interval of title lines (0: none)")
	flag.BoolVar(&o.crlf, "crlf", false, "use CR LF line endings")
	flag.StringVar(&o.name, "n", "", "file name stored in the ish header (encode)")
	flag.StringVar(&o.output, "o", "", `output file ("-" for stdout)`)
	flag.BoolVar(&o.force, "f", false, "overwrite existing files")
	flag.BoolVar(&o.list, "l", false, "list files in ish text without extracting")
	flag.StringVar(&o.extract, "x", "", "extract only the file with this name")
	flag.BoolVar(&o.version, "version", false, "print version")
	flag.Usage = usage
	flag.Parse()

	if o.version {
		fmt.Println(version)
		return
	}

	var err error
	if o.sjis || o.jis7 || o.jis8 {
		err = encodeFiles(&o, flag.Args())
	} else {
		err = decodeFiles(&o, flag.Args())
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "ish:", err)
		os.Exit(1)
	}
}

// closeOutput closes an output file opened by createFile.
func closeOutput(f *os.File) error {
	if f == nil || f == os.Stdout {
		return nil
	}
	return f.Close()
}

func createFile(name string, force bool) (*os.File, error) {
	if name == "-" {
		return os.Stdout, nil
	}
	flags := os.O_WRONLY | os.O_CREATE | os.O_TRUNC
	if !force {
		flags |= os.O_EXCL
	}
	f, err := os.OpenFile(name, flags, 0o644)
	if errors.Is(err, os.ErrExist) {
		err = fmt.Errorf("%s already exists (use -f to overwrite)", name)
	}
	return f, err
}

func encodeFiles(o *options, args []string) error {
	opts := &goish.EncodeOptions{NoChecksum: o.noSum, CRLF: o.crlf, TitleInterval: o.interval}
	switch {
	case o.jis7:
		opts.Mode = goish.JIS7
	case o.jis8:
		opts.Mode = goish.JIS8
	default:
		opts.Mode = goish.SJIS
	}
	if o.interval <= 0 {
		opts.TitleInterval = -1
	}
	if len(args) == 0 {
		return errors.New("no input file")
	}

	var shared *os.File
	if o.output != "" {
		f, err := createFile(o.output, o.force)
		if err != nil {
			return err
		}
		shared = f
	}

	var errs []error
	for _, path := range args {
		if err := encodeFile(o, opts, path, shared); err != nil {
			errs = append(errs, fmt.Errorf("%s: %w", path, err))
		}
	}
	errs = append(errs, closeOutput(shared))
	return errors.Join(errs...)
}

func encodeFile(o *options, opts *goish.EncodeOptions, path string, out *os.File) error {
	var (
		in  io.Reader
		hdr goish.Header
	)
	if path == "-" {
		data, err := io.ReadAll(os.Stdin)
		if err != nil {
			return err
		}
		if o.name == "" {
			return errors.New("-n is required to encode stdin")
		}
		in = bytes.NewReader(data)
		hdr = goish.Header{Name: o.name, Size: int64(len(data)), ModTime: time.Now()}
		if out == nil {
			out = os.Stdout
		}
	} else {
		f, err := os.Open(path)
		if err != nil {
			return err
		}
		defer func() { _ = f.Close() }()
		fi, err := f.Stat()
		if err != nil {
			return err
		}
		if !fi.Mode().IsRegular() {
			return errors.New("not a regular file")
		}
		in = f
		hdr = goish.Header{Name: filepath.Base(path), Size: fi.Size(), ModTime: fi.ModTime()}
		if o.name != "" {
			hdr.Name = o.name
		}
	}

	if out == nil {
		outPath := path + ".ish"
		f, err := createFile(outPath, o.force)
		if err != nil {
			return err
		}
		if err := goish.EncodeReader(f, in, &hdr, opts); err != nil {
			_ = f.Close()
			return err
		}
		fmt.Fprintf(os.Stderr, "%s: %s (%d bytes, %s)\n", path, outPath, hdr.Size, opts.Mode)
		return f.Close()
	}
	return goish.EncodeReader(out, in, &hdr, opts)
}

func decodeFiles(o *options, args []string) error {
	if len(args) == 0 {
		args = []string{"-"}
	}

	var shared *os.File
	if o.output != "" && !o.list {
		f, err := createFile(o.output, o.force)
		if err != nil {
			return err
		}
		shared = f
	}

	var errs []error
	for _, path := range args {
		if err := decodeFile(o, path, shared); err != nil {
			errs = append(errs, err)
		}
	}
	errs = append(errs, closeOutput(shared))
	return errors.Join(errs...)
}

func decodeFile(o *options, path string, out *os.File) error {
	var in io.Reader = os.Stdin
	if path != "-" {
		f, err := os.Open(path)
		if err != nil {
			return err
		}
		defer func() { _ = f.Close() }()
		in = f
	}

	var errs []error
	found := 0
	d := goish.NewDecoder(in)
	for {
		f, err := d.Next()
		if err == io.EOF {
			break
		}
		var de *goish.DecodeError
		if errors.As(err, &de) {
			errs = append(errs, err)
			continue
		} else if err != nil {
			return fmt.Errorf("%s: %w", path, err)
		}
		if o.extract != "" && f.Name != o.extract {
			continue
		}
		found++

		if o.list {
			date := "-"
			if !f.ModTime.IsZero() {
				date = f.ModTime.Format("2006-01-02 15:04:05")
			}
			fmt.Printf("%s\t%d\t%s\t%s\tos:%d\n", f.Name, f.Size, date, f.Mode, f.OS)
			continue
		}
		if err := writeFile(o, f, out); err != nil {
			errs = append(errs, fmt.Errorf("%s: %w", f.Name, err))
		}
	}
	if found == 0 && len(errs) == 0 {
		errs = append(errs, fmt.Errorf("%s: no ish data found", path))
	}
	return errors.Join(errs...)
}

// safeName returns a file name without directory components.
func safeName(name string) (string, error) {
	base := filepath.Base(strings.ReplaceAll(name, `\`, "/"))
	if base == "" || base == "." || base == ".." || base == "/" {
		return "", fmt.Errorf("invalid file name %q", name)
	}
	return base, nil
}

func writeFile(o *options, f *goish.File, out *os.File) error {
	if out != nil {
		_, err := out.Write(f.Data)
		fmt.Fprintf(os.Stderr, "%s (%d bytes)\n", f.Name, f.Size)
		return err
	}

	name, err := safeName(f.Name)
	if err != nil {
		return err
	}
	w, err := createFile(name, o.force)
	if err != nil {
		return err
	}
	if _, err := w.Write(f.Data); err != nil {
		_ = w.Close()
		return err
	}
	if err := w.Close(); err != nil {
		return err
	}
	if !f.ModTime.IsZero() {
		_ = os.Chtimes(name, f.ModTime, f.ModTime)
	}
	fmt.Fprintf(os.Stderr, "%s (%d bytes)\n", name, f.Size)
	return nil
}
