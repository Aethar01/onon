//go:build windows

package printing

import (
	"image"
	"runtime"

	"onon/internal/mupdf"
	"onon/internal/winprint"
)

const printBandRows = 256

// PrepareJob builds a print job rendering spec.File in bands to the Windows spooler.
func PrepareJob(spec DocumentSpec, s Settings, lpArgs []string) (JobFunc, error) {
	if lpArgs != nil {
		var err error
		if s, err = ParseLPArgs(lpArgs); err != nil {
			return nil, err
		}
	}
	return func() (string, error) {
		return "", printFile(spec.File, spec.OpenOptions, spec.Name, spec.AntiAliasing, s)
	}, nil
}

func printDuplex(sides string) winprint.Duplex {
	switch sides {
	case "two-sided-long-edge":
		return winprint.LongEdge
	case "two-sided-short-edge":
		return winprint.ShortEdge
	}
	return winprint.OneSided
}

func printFile(path string, opts mupdf.OpenOptions, title string, aaLevel int, s Settings) error {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	doc, err := mupdf.Open(path, opts)
	if err != nil {
		return err
	}
	defer doc.Close()
	pages, err := ParsePageRanges(s.Pages, doc.CachedPageCount())
	if err != nil {
		return err
	}
	r, err := doc.NewRenderer()
	if err != nil {
		return err
	}
	defer r.Close()
	for range max(1, s.Copies) {
		job, err := winprint.Start(s.Printer, title, printDuplex(s.Sides))
		if err != nil {
			return err
		}
		for _, page := range pages {
			if err := printPage(job, doc, r, page, aaLevel); err != nil {
				job.Abort()
				return err
			}
		}
		if err := job.End(); err != nil {
			return err
		}
	}
	return nil
}

func printPage(job *winprint.Job, doc *mupdf.Document, r *mupdf.Renderer, page, aaLevel int) error {
	info, err := doc.PageInfo(page)
	if err != nil {
		return err
	}
	b := info.Bounds
	p, err := job.StartPage(float64(b.X1-b.X0), float64(b.Y1-b.Y0))
	if err != nil {
		return err
	}
	dev := mupdf.DeviceRect(b, p.Scale)
	for y := dev.Min.Y; y < dev.Max.Y; y += printBandRows {
		band := image.Rect(dev.Min.X, y, dev.Max.X, min(y+printBandRows, dev.Max.Y))
		rendered, err := r.Render(page, p.Scale, band, aaLevel)
		if err != nil {
			return err
		}
		err = p.Draw(rendered.Image, rendered.Y-dev.Min.Y, dev.Dy())
		rendered.Close()
		if err != nil {
			return err
		}
	}
	return p.End()
}

// FindPrinters queries the Windows print spooler for printers and the default printer.
func FindPrinters() PrinterList {
	names, defaultName, _ := winprint.Printers()
	return PrinterList{Names: names, DefaultName: defaultName}
}
