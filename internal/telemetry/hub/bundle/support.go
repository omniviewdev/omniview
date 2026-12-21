package bundle

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
)

// Image is one final screenshot of a report.
type Image struct {
	MediaType     string
	Data          []byte
	Width, Height int
}

// Extra is what the report form adds to report.json: support.json and the screenshots.
type Extra struct {
	Expected    string
	Frequency   string
	Impact      string
	Email       string
	PriorReport string
	AllowAI     bool
	Images      []Image
}

// Attachment is one screenshot in support.json.
type Attachment struct {
	Path      string `json:"path"`
	MediaType string `json:"mediaType"`
	Width     int    `json:"width"`
	Height    int    `json:"height"`
	Bytes     int64  `json:"bytes"`
	SHA256    string `json:"sha256"`
}

// SupportDoc is support.json.
type SupportDoc struct {
	Expected    string       `json:"expected"`
	Frequency   string       `json:"frequency"`
	Impact      string       `json:"impact"`
	Email       string       `json:"email"`
	AllowAI     bool         `json:"allowAI"`
	PriorReport string       `json:"priorReport"`
	Attachments []Attachment `json:"attachments"`
}

// SupportFile is the name of the support document.
const SupportFile = "support.json"

// ImagePath is the archive path of screenshot i (0 based).
func ImagePath(i int, mediaType string) string {
	ext := "png"
	if mediaType == MediaTypeJPEG {
		ext = "jpg"
	}
	return fmt.Sprintf("images/%02d.%s", i+1, ext)
}

// SetExtra replaces the support document and the screenshots. The narrative is redacted like the
// form; the contact address and the prior reference are written as given. Images are verified
// again here.
func (b *Bundle) SetExtra(e Extra) error {
	if len(e.Images) > MaxImages {
		return fmt.Errorf("at most %d images can be included", MaxImages)
	}
	doc := SupportDoc{
		Expected: b.redact.String(e.Expected), Frequency: b.redact.String(e.Frequency), Impact: e.Impact,
		Email: e.Email, AllowAI: e.AllowAI, PriorReport: e.PriorReport, Attachments: []Attachment{},
	}
	var files []File
	for i, im := range e.Images {
		w, h, err := CheckImage(im.MediaType, im.Data)
		if err != nil {
			return fmt.Errorf("image %d: %w", i+1, err)
		}
		sum := sha256.Sum256(im.Data)
		path := ImagePath(i, im.MediaType)
		doc.Attachments = append(doc.Attachments, Attachment{
			Path: path, MediaType: im.MediaType, Width: w, Height: h, Bytes: int64(len(im.Data)), SHA256: hex.EncodeToString(sum[:]),
		})
		files = append(files, File{Name: path, Data: im.Data, Records: 0})
	}
	data, err := marshal(doc, true)
	if err != nil {
		return err
	}
	b.extra = append([]File{{Name: SupportFile, Data: data, Records: 0}}, files...)
	return nil
}

// ExtraFiles are support.json and the screenshots, in archive order; nil before SetExtra.
func (b *Bundle) ExtraFiles() []File { return b.extra }

// WithoutContact returns a copy of the bundle whose support.json holds no contact address. Local
// exports use it.
func (b *Bundle) WithoutContact() (*Bundle, error) {
	cp := *b
	cp.extra = nil
	if len(b.extra) == 0 {
		return &cp, nil
	}
	var doc SupportDoc
	if err := unmarshalSupport(b.extra[0].Data, &doc); err != nil {
		return nil, err
	}
	doc.Email = ""
	data, err := marshal(doc, true)
	if err != nil {
		return nil, err
	}
	cp.extra = append([]File{{Name: SupportFile, Data: data, Records: 0}}, b.extra[1:]...)
	return &cp, nil
}
