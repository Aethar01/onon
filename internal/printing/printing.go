// Package printing implements cross-platform document printing (via CUPS lp on
// Unix/macOS and banded GDI rendering via internal/winprint on Windows),
// printer discovery, and page-range / lp-option parsing.
package printing

import (
	"fmt"
	"strconv"
	"strings"

	"onon/internal/mupdf"
)

// Settings describes user-selected print job parameters.
type Settings struct {
	Printer string
	Pages   string // lp page ranges such as "1-3,5"; empty prints all
	Copies  int
	Sides   string // lp sides value; empty prints one-sided
}

// PrinterList holds discovered system printers and the system default.
type PrinterList struct {
	Names       []string
	DefaultName string
}

// DocumentSpec holds the document inputs needed to execute a print job.
type DocumentSpec struct {
	File         string
	Name         string
	OpenOptions  mupdf.OpenOptions
	AntiAliasing int
}

// JobFunc executes a prepared print job and returns any output message.
type JobFunc func() (string, error)

// LPArgs formats s as CUPS lp CLI flags.
func (s Settings) LPArgs() []string {
	var args []string
	if s.Printer != "" {
		args = append(args, "-d", s.Printer)
	}
	if s.Pages != "" {
		args = append(args, "-P", s.Pages)
	}
	if s.Copies > 1 {
		args = append(args, "-n", strconv.Itoa(s.Copies))
	}
	if s.Sides != "" {
		args = append(args, "-o", "sides="+s.Sides)
	}
	return args
}

// ParseLPArgs parses the subset of lp options supported across platforms.
func ParseLPArgs(args []string) (Settings, error) {
	s := Settings{Copies: 1}
	for i := 0; i < len(args); i++ {
		opt := args[i]
		if i+1 >= len(args) {
			return s, fmt.Errorf("%s needs a value", opt)
		}
		i++
		value := args[i]
		switch opt {
		case "-d":
			s.Printer = value
		case "-P":
			s.Pages = value
		case "-n":
			n, err := strconv.Atoi(value)
			if err != nil || n < 1 {
				return s, fmt.Errorf("bad copies %q", value)
			}
			s.Copies = n
		case "-o":
			sides, ok := strings.CutPrefix(value, "sides=")
			if !ok || sides != "one-sided" && sides != "two-sided-long-edge" && sides != "two-sided-short-edge" {
				return s, fmt.Errorf("unsupported option -o %s (Windows takes -d, -P, -n and -o sides=)", value)
			}
			if sides != "one-sided" {
				s.Sides = sides
			}
		default:
			return s, fmt.Errorf("unsupported option %s (Windows takes -d, -P, -n and -o sides=)", opt)
		}
	}
	return s, nil
}

// ParsePageRanges parses an lp page range specification (e.g. "1-3,5", "4-", "-2")
// into 0-based page indices for a document with count pages.
func ParsePageRanges(spec string, count int) ([]int, error) {
	spec = strings.TrimSpace(spec)
	if spec == "" {
		pages := make([]int, count)
		for i := range pages {
			pages[i] = i
		}
		return pages, nil
	}
	var pages []int
	for _, part := range strings.Split(spec, ",") {
		part = strings.TrimSpace(part)
		lo, hi, isRange := strings.Cut(part, "-")
		first, last := 1, count
		var err error
		if lo != "" || !isRange {
			if first, err = strconv.Atoi(lo); err != nil {
				return nil, fmt.Errorf("bad page range %q", part)
			}
		}
		switch {
		case !isRange:
			last = first
		case hi != "":
			if last, err = strconv.Atoi(hi); err != nil {
				return nil, fmt.Errorf("bad page range %q", part)
			}
		}
		if first < 1 || last < first || last > count {
			return nil, fmt.Errorf("page range %q is outside 1-%d", part, count)
		}
		for p := first; p <= last; p++ {
			pages = append(pages, p-1)
		}
	}
	return pages, nil
}
