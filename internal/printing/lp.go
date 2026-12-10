//go:build !windows

package printing

import (
	"os/exec"
	"strings"
)

// PrepareJob builds a print job invoking CUPS lp on spec.File.
func PrepareJob(spec DocumentSpec, s Settings, lpArgs []string) (JobFunc, error) {
	if lpArgs == nil {
		lpArgs = s.LPArgs()
	}
	cmd := Command(spec.File, lpArgs)
	return func() (string, error) {
		out, err := cmd.CombinedOutput()
		return strings.TrimSpace(string(out)), err
	}, nil
}

// Command constructs the lp command with options placed before "-- path".
func Command(path string, args []string) *exec.Cmd {
	return exec.Command("lp", append(args, "--", path)...)
}

// FindPrinters queries CUPS for available printers and the default destination.
func FindPrinters() PrinterList {
	names := listPrinters()
	return PrinterList{Names: names, DefaultName: defaultPrinter(names)}
}

func listPrinters() []string {
	out, err := exec.Command("lpstat", "-e").Output()
	if err != nil {
		return nil
	}
	return strings.Fields(string(out))
}

func defaultPrinter(printers []string) string {
	out, _ := exec.Command("lpstat", "-d").Output()
	if name, ok := ParseDefaultPrinter(string(out)); ok {
		return name
	}
	if len(printers) > 0 {
		return printers[0]
	}
	return ""
}

// ParseDefaultPrinter extracts the default destination name from `lpstat -d` output.
func ParseDefaultPrinter(lpstat string) (string, bool) {
	_, name, ok := strings.Cut(strings.TrimSpace(lpstat), "system default destination: ")
	return strings.TrimSpace(name), ok && name != ""
}
