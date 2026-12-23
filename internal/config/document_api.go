package config

// DocumentMetadata contains format-independent document information.
type DocumentMetadata struct {
	Format           string
	Encryption       string
	Title            string
	Author           string
	Subject          string
	Keywords         string
	Creator          string
	Producer         string
	CreationDate     string
	ModificationDate string
}

type DocumentRect struct {
	X0 float64
	Y0 float64
	X1 float64
	Y1 float64
}

type DocumentOutlineItem struct {
	Title    string
	URI      string
	External bool
	Page     int
	X        *float64
	Y        *float64
	Children []DocumentOutlineItem
}

type DocumentPageInfo struct {
	Page   int
	Label  string
	Width  float64
	Height float64
	Bounds DocumentRect
}

// DocumentSelection describes the viewer's current text selection.
type DocumentSelection struct {
	Active bool
	Text   string
	Pages  []DocumentSelectionPage // in page order
}

type DocumentSelectionPage struct {
	Page  int
	Quads []DocumentRect
}

type DocumentPageLink struct {
	Bounds   DocumentRect
	URI      string
	External bool
	Page     int
	X        *float64
	Y        *float64
}

// DocumentAnnotation is an annotation in the document. Type is "highlight",
// "underline" or "strikeout", or from another app also "note", an icon that
// marks no text, or another PDF type in lower case.
type DocumentAnnotation struct {
	ID       int
	Page     int
	Type     string
	Text     string // what it marks
	Note     string
	Author   string
	Color    string // as #rrggbb, or empty when it has none
	Bounds   DocumentRect
	Quads    []DocumentRect
	Modified int64 // in Unix seconds, or 0 when it does not say
}

// DocumentAnnotationChanges are what to change of an annotation.
type DocumentAnnotationChanges struct {
	Type  string // as of DocumentAnnotation, or empty to leave it
	Note  *string
	Color *[3]uint8
}

// These interfaces are optional extensions to Host so non-viewer hosts do not
// need to implement PDF inspection.
type DocumentMetadataHost interface {
	Metadata() (DocumentMetadata, error)
}

type DocumentOutlineHost interface {
	Outline() ([]DocumentOutlineItem, error)
}

type DocumentPageInfoHost interface {
	PageInfo(page int) (DocumentPageInfo, error)
}

type DocumentSelectionHost interface {
	Selection() (DocumentSelection, error)
}

// DocumentAnnotationsHost gives a page's annotations, or with page 0 those of
// every page.
type DocumentAnnotationsHost interface {
	Annotations(page int) ([]DocumentAnnotation, error)
}

// DocumentAnnotationEditor changes the annotations of the document shown.
// AddAnnotation uses the page, type, quads and note given, and the colour
// last used for the type unless one is given, and returns the new annotation's ID.
type DocumentAnnotationEditor interface {
	AddAnnotation(annotation DocumentAnnotation, color *[3]uint8) (int, error)
	EditAnnotation(page, id int, changes DocumentAnnotationChanges) error
	DeleteAnnotation(page, id int) error
}

// DocumentBinder is an optional extension to Host for a viewer showing
// one of several documents: what CurrentDocumentHost returns answers the
// document calls of a plugin's job, which runs on after another document
// is shown, for the document shown when it started.
type DocumentBinder interface {
	CurrentDocumentHost() any
}

// documentHost is what answers document calls asked for now.
func (r *Runtime) documentHost() any {
	if binder, ok := r.host.(DocumentBinder); ok {
		return binder.CurrentDocumentHost()
	}
	return r.host
}

type DocumentPageTextHost interface {
	PageText(page int) (string, error)
}

type DocumentPageLinksHost interface {
	PageLinks(page int) ([]DocumentPageLink, error)
}
