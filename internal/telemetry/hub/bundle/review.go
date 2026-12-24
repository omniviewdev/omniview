package bundle

import (
	"archive/zip"
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"path"
	"regexp"
	"strings"
)

// Limits of a bundle read back.
const (
	MaxEntries       = 128
	MaxExpandedBytes = 32 << 20
)

// Reviewed is a bundle archive that passed [Review].
type Reviewed struct {
	Manifest Manifest
	Support  *SupportDoc
	// Files holds every entry by name.
	Files map[string][]byte
}

func unmarshalSupport(data []byte, doc *SupportDoc) error {
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	if err := dec.Decode(doc); err != nil {
		return fmt.Errorf("support.json is malformed: %w", err)
	}
	return nil
}

var imagePathRE = regexp.MustCompile(`^images/0[1-3]\.(png|jpg)$`)

// Review reads a bundle archive without extracting it. It rejects more than [MaxEntries] entries or
// [MaxExpandedBytes] expanded bytes, unsafe, duplicate, encrypted, directory and link entries, entries the
// manifest does not list, bytes that disagree with the manifest, and images that are not what
// support.json says.
func Review(data []byte) (*Reviewed, error) {
	zr, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		return nil, fmt.Errorf("the archive cannot be read: %w", err)
	}
	if len(zr.File) > MaxEntries {
		return nil, fmt.Errorf("the archive has more than %d entries", MaxEntries)
	}
	var total uint64
	files := make(map[string][]byte, len(zr.File))
	for _, f := range zr.File {
		if err = checkEntry(f, files); err != nil {
			return nil, err
		}
		size := f.UncompressedSize64
		if size > MaxExpandedBytes || size > MaxExpandedBytes-total {
			return nil, fmt.Errorf("the archive expands to more than %d bytes", MaxExpandedBytes)
		}
		total += size
		rc, openErr := f.Open()
		if openErr != nil {
			return nil, fmt.Errorf("entry %q cannot be read: %w", f.Name, openErr)
		}
		body, readErr := io.ReadAll(io.LimitReader(rc, int64(size)+1))
		_ = rc.Close()
		if readErr != nil || uint64(len(body)) != f.UncompressedSize64 {
			return nil, fmt.Errorf("entry %q does not match its declared size", f.Name)
		}
		files[f.Name] = body
	}
	r := new(Reviewed)
	r.Files = files
	if err = json.Unmarshal(files["manifest.json"], &r.Manifest); err != nil || r.Manifest.Format != Format {
		return nil, errors.New("manifest.json is missing or is not omniview-bundle/v1")
	}
	if err = r.checkListed(); err != nil {
		return nil, err
	}
	return r, r.checkSupport()
}

func checkEntry(f *zip.File, seen map[string][]byte) error {
	name := f.Name
	if name == "" || strings.ContainsAny(name, "\\\x00") || strings.HasPrefix(name, "/") || path.Clean(name) != name || strings.HasSuffix(name, "/") {
		return fmt.Errorf("entry %q has an unsafe name", name)
	}
	if _, dup := seen[name]; dup {
		return fmt.Errorf("entry %q appears twice", name)
	}
	if f.Flags&0x1 != 0 {
		return fmt.Errorf("entry %q is encrypted", name)
	}
	if f.Mode()&^0o777 != 0 {
		return fmt.Errorf("entry %q is not a plain file", name)
	}
	if f.Method != zip.Store && f.Method != zip.Deflate {
		return fmt.Errorf("entry %q uses an unsupported method", name)
	}
	return nil
}

// checkListed requires every entry to be one the manifest lists, with the bytes it states.
func (r *Reviewed) checkListed() error {
	want := map[string]int64{}
	add := func(fs []ManifestFile) {
		for _, f := range fs {
			want[f.Name] = f.Bytes
		}
	}
	add(r.Manifest.Files)
	for _, it := range r.Manifest.Items {
		add(it.Files)
	}
	for name, body := range r.Files {
		if name == "manifest.json" || name == "README.txt" {
			continue
		}
		n, ok := want[name]
		if !ok {
			return fmt.Errorf("entry %q is not in the manifest", name)
		}
		if n != int64(len(body)) {
			return fmt.Errorf("entry %q does not match the manifest size", name)
		}
	}
	for name := range want {
		if _, ok := r.Files[name]; !ok {
			return fmt.Errorf("the manifest lists %q, which the archive does not hold", name)
		}
	}
	if _, ok := r.Files["report.json"]; !ok {
		return errors.New("the archive has no report.json")
	}
	return nil
}

func (r *Reviewed) checkSupport() error {
	raw, ok := r.Files[SupportFile]
	if !ok {
		for name := range r.Files {
			if strings.HasPrefix(name, "images/") {
				return errors.New("images without support.json")
			}
		}
		return nil
	}
	var doc SupportDoc
	if err := unmarshalSupport(raw, &doc); err != nil {
		return err
	}
	if len(doc.Attachments) > MaxImages {
		return fmt.Errorf("more than %d attachments", MaxImages)
	}
	listed, err := r.checkAttachments(doc.Attachments)
	if err != nil {
		return err
	}
	for name := range r.Files {
		if strings.HasPrefix(name, "images/") && !listed[name] {
			return fmt.Errorf("image %q is not an attachment", name)
		}
	}
	r.Support = &doc
	return nil
}

// checkAttachments verifies each attachment is a distinct, well-formed image entry matching its digest and
// dimensions. It returns the set of attachment paths.
func (r *Reviewed) checkAttachments(attachments []Attachment) (map[string]bool, error) {
	listed := map[string]bool{}
	for i, a := range attachments {
		body, found := r.Files[a.Path]
		if !found || listed[a.Path] || !imagePathRE.MatchString(a.Path) || a.Path != ImagePath(i, a.MediaType) {
			return nil, fmt.Errorf("attachment %q is not a valid image entry", a.Path)
		}
		listed[a.Path] = true
		sum := sha256.Sum256(body)
		if a.Bytes != int64(len(body)) || a.SHA256 != hex.EncodeToString(sum[:]) {
			return nil, fmt.Errorf("attachment %q does not match its digest", a.Path)
		}
		w, h, err := CheckImage(a.MediaType, body)
		if err != nil || w != a.Width || h != a.Height {
			return nil, fmt.Errorf("attachment %q is not the image it declares", a.Path)
		}
	}
	return listed, nil
}
