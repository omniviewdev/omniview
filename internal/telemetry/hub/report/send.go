package report

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"net/mail"
	"regexp"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/google/uuid"

	"github.com/omniviewdev/omniview/internal/telemetry/hub/bundle"
)

// Wire limits of a private report, in bytes.
const (
	// MaxArchive is the largest ZIP the service sends.
	MaxArchive = 8 << 20
	// MaxWire is the largest request body the gateway takes, including the metadata part.
	MaxWire = 9_000_000
	// metaAllowance is what the multipart framing and the metadata part may add to the archive.
	metaAllowance = 8 << 10

	maxExpectedBytes  = 4096
	maxFrequencyBytes = 64
	maxEmailBytes     = 254
)

// Upload kinds the gateway indexes.
const (
	KindIssue         = "issue"
	KindSlowness      = "slowness"
	KindCrashFollowup = "crash_followup"
)

// Support is what the form adds to the text: the optional answers, the consents and the final images.
type Support struct {
	Expected    string `json:"expected"`
	Frequency   string `json:"frequency"`
	Impact      string `json:"impact"`
	Email       string `json:"email"`
	PriorReport string `json:"priorReport"`
	AllowAI     bool   `json:"allowAI"`
	// Images are final PNG or JPEG data URLs, already cropped and re-encoded by the window.
	Images []string `json:"images"`
}

// Prepared is a frozen revision: what Submit sends if given its revision.
type Prepared struct {
	Revision string  `json:"revision"`
	Bytes    int64   `json:"bytes"`
	Form     Form    `json:"form"`
	Extra    Support `json:"extra"`
}

// Receipt is the answer of a delivered report. DeletionCode is shown once and never sent.
type Receipt struct {
	ReportID     string `json:"reportId"`
	DeletionCode string `json:"deletionCode"`
}

// Upload is one archive for the transport. The parent adds the window and install authentication.
type Upload struct {
	Data           []byte
	SubmissionID   string
	DeletionSHA256 string
	Kind           string
	Fingerprint    string
	PluginID       string
}

// ErrCanceled is the error of a Submit that Cancel stopped. Accepted data is not retracted.
var ErrCanceled = errors.New("sending was cancelled; the report may already have been received")

type prepared struct {
	revision string
	up       Upload
	code     string
	bundle   *bundle.Bundle
	form     Form
	extra    Support
	cancel   context.CancelFunc
	sending  bool
	receipt  *Receipt
}

var (
	priorRE      = regexp.MustCompile(`^ovr_[0123456789abcdefghjkmnpqrstvwxyz]{16}$`)
	pluginMetaRE = regexp.MustCompile(`^[a-z0-9][a-z0-9._-]{0,63}$`)
)

// dropPrepared forgets the frozen revision. The caller holds s.mu. A send in flight is cancelled.
func (s *Service) dropPrepared() {
	if p := s.prepared; p != nil && p.cancel != nil {
		p.cancel()
	}
	s.prepared = nil
	s.gen++
}

// unavailable says why a private send cannot happen now; "" when it can.
func (s *Service) unavailable() string {
	if s.cfg.Unavailable != nil {
		if why := strings.TrimSpace(s.cfg.Unavailable()); why != "" {
			return why
		}
	}
	if s.cfg.Send == nil {
		return "This build cannot send reports."
	}
	return ""
}

func validateForm(f Form) error {
	switch {
	case strings.TrimSpace(f.Description) == "":
		return errNoDescription
	case len(f.Description) > maxDescriptionBytes:
		return fmt.Errorf("the description can have at most %d bytes", maxDescriptionBytes)
	case len(f.Steps) > maxStepsBytes:
		return fmt.Errorf("the steps can have at most %d bytes", maxStepsBytes)
	case len(f.Title) > maxTitleBytes:
		return fmt.Errorf("the title can have at most %d bytes", maxTitleBytes)
	case !utf8.ValidString(f.Description + f.Steps + f.Title):
		return errors.New("the text is not valid UTF-8")
	}
	return nil
}

func plainLine(s string, limit int, what string) error {
	if len(s) > limit || !utf8.ValidString(s) || strings.IndexFunc(s, unicode.IsControl) >= 0 {
		return fmt.Errorf("%s is not valid", what)
	}
	return nil
}

// bundleExtra checks the answers and decodes the images.
func (e Support) bundleExtra() (bundle.Extra, error) {
	out := bundle.Extra{
		Expected: e.Expected, Frequency: strings.TrimSpace(e.Frequency), Impact: e.Impact, Images: nil,
		Email: strings.TrimSpace(e.Email), PriorReport: strings.TrimSpace(e.PriorReport), AllowAI: e.AllowAI,
	}
	if len(e.Expected) > maxExpectedBytes || !utf8.ValidString(e.Expected) {
		return out, fmt.Errorf("the expected result can have at most %d bytes", maxExpectedBytes)
	}
	switch e.Impact {
	case "", "blocked", "degraded", "cosmetic":
	default:
		return out, errors.New("the impact must be blocked, degraded or cosmetic")
	}
	if err := plainLine(out.Frequency, maxFrequencyBytes, "the frequency"); err != nil {
		return out, err
	}
	if out.Email != "" {
		addr, err := mail.ParseAddress(out.Email)
		if err != nil || addr.Address != out.Email || plainLine(out.Email, maxEmailBytes, "the email address") != nil {
			return out, errors.New("the email address is not valid")
		}
	}
	if out.PriorReport != "" && !priorRE.MatchString(out.PriorReport) {
		return out, errors.New("the earlier report reference must look like ovr_…")
	}
	if len(e.Images) > bundle.MaxImages {
		return out, fmt.Errorf("at most %d images can be included", bundle.MaxImages)
	}
	for i, u := range e.Images {
		im, err := decodeDataURL(u)
		if err != nil {
			return out, fmt.Errorf("image %d: %w", i+1, err)
		}
		out.Images = append(out.Images, im)
	}
	return out, nil
}

func decodeDataURL(u string) (bundle.Image, error) {
	rest, ok := strings.CutPrefix(u, "data:")
	meta, body, found := strings.Cut(rest, ",")
	if !ok || !found {
		return bundle.Image{}, errors.New("not a data URL")
	}
	mediaType, ok := strings.CutSuffix(meta, ";base64")
	if !ok || (mediaType != bundle.MediaTypePNG && mediaType != bundle.MediaTypeJPEG) {
		return bundle.Image{}, errors.New("only base64 PNG and JPEG images are accepted")
	}
	if len(body) > base64.StdEncoding.EncodedLen(bundle.MaxImageBytes) {
		return bundle.Image{}, errors.New("the image is too large")
	}
	data, err := base64.StdEncoding.DecodeString(body)
	if err != nil {
		return bundle.Image{}, errors.New("the image data is not valid base64")
	}
	w, h, err := bundle.CheckImage(mediaType, data)
	if err != nil {
		return bundle.Image{}, err
	}
	return bundle.Image{MediaType: mediaType, Data: data, Width: w, Height: h}, nil
}

func kindOf(c bundle.Category) string {
	switch c {
	case bundle.CategorySlow:
		return KindSlowness
	case bundle.CategoryCrash:
		return KindCrashFollowup
	case bundle.CategoryBug, bundle.CategoryPlugin:
		return KindIssue
	}
	return KindIssue
}

// Prepare freezes the draft, the form and the extra answers into one reviewed archive and a new submission id. It
// replaces any earlier revision. Any later change of the draft drops the revision.
func (s *Service) Prepare(form Form, extra Support) (Prepared, error) {
	if why := s.unavailable(); why != "" {
		return Prepared{}, errors.New(why)
	}
	f, err := s.freeze(form, extra)
	if err != nil {
		return Prepared{}, err
	}
	b := f.b
	if b.Item(bundle.ItemFlight) != nil {
		return Prepared{}, errors.New("flight recordings can only be saved locally; deselect the recording to send this report")
	}
	// Subset shares selected evidence, but the local capture and session are
	// properties of the collector, not consent to correlate a private report.
	b.SessionID = ""
	if b.Item(bundle.ItemTraces) == nil {
		b.TraceIDs = nil
	}
	if b.Item(bundle.ItemProfiles) == nil && b.Item(bundle.ItemPerf) == nil {
		b.Capture = nil
	}
	var buf bytes.Buffer
	if err = b.WriteZip(&buf); err != nil {
		return Prepared{}, fmt.Errorf("cannot build the archive: %w", err)
	}
	if buf.Len() > MaxArchive || buf.Len()+metaAllowance > MaxWire {
		return Prepared{}, tooLarge(b, buf.Len())
	}
	reviewed, err := bundle.Review(buf.Bytes())
	if err != nil {
		return Prepared{}, fmt.Errorf("the archive did not pass review: %w", err)
	}
	raw := make([]byte, sha256.Size)
	if _, err = rand.Read(raw); err != nil {
		return Prepared{}, fmt.Errorf("cannot make the deletion code: %w", err)
	}
	digest := sha256.Sum256(raw)
	// The routing sidecar must not undo "Hide text" or index arbitrary
	// renderer input. Use only an unchanged, scrubbed plugin identifier.
	if b.Report.Plugin != f.plugin || !pluginMetaRE.MatchString(f.plugin) {
		f.plugin = ""
	}
	final := finalOf(b, reviewed)
	p := &prepared{
		revision: uuid.NewString(), code: hex.EncodeToString(raw), bundle: b,
		form: final.Form, extra: final.Extra, cancel: nil, sending: false, receipt: nil,
		up: Upload{
			Data: buf.Bytes(), SubmissionID: uuid.NewString(), DeletionSHA256: hex.EncodeToString(digest[:]),
			Kind: kindOf(b.Category), Fingerprint: f.fingerprint, PluginID: f.plugin,
		},
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.draft != f.d || s.gen != f.gen {
		return Prepared{}, errStale
	}
	s.dropPrepared()
	s.prepared = p
	return Prepared{Revision: p.revision, Bytes: int64(buf.Len()), Form: p.form, Extra: p.extra}, nil
}

// tooLarge names the biggest items so that the person can remove some.
func tooLarge(b *bundle.Bundle, n int) error {
	items := slices.Clone(b.Items)
	slices.SortFunc(items, func(x, y *bundle.Item) int { return int(y.Size() - x.Size()) })
	var names []string
	for _, it := range items {
		if it.Size() > 0 && len(names) < 3 {
			names = append(names, fmt.Sprintf("%s (%d bytes)", it.Title, it.Size()))
		}
	}
	return fmt.Errorf("the report is %d bytes after packing; at most %d can be sent. Remove some items (largest: %s) or save it locally",
		n, MaxArchive, strings.Join(names, ", "))
}

// Submit sends the prepared revision and returns its receipt. A stale revision is refused. After a failure the same
// revision can be submitted again with the same bytes and ids. After success the same receipt is returned.
func (s *Service) Submit(revision string) (Receipt, error) {
	if why := s.unavailable(); why != "" {
		return Receipt{}, errors.New(why)
	}
	s.mu.Lock()
	p := s.prepared
	switch {
	case p == nil || p.revision != revision:
		s.mu.Unlock()
		return Receipt{}, errStale
	case p.receipt != nil:
		r := *p.receipt
		s.mu.Unlock()
		return r, nil
	case p.sending:
		s.mu.Unlock()
		return Receipt{}, errors.New("this report is already being sent")
	}
	ctx, cancel := context.WithCancel(context.Background())
	p.sending, p.cancel = true, cancel
	s.mu.Unlock()
	id, err := s.cfg.Send(ctx, p.up)
	canceled := ctx.Err() != nil
	cancel()
	if err == nil && !priorRE.MatchString(id) {
		err = errors.New("the service answered with an unexpected receipt")
	}
	s.mu.Lock()
	p.sending, p.cancel = false, nil
	var r Receipt
	if err == nil {
		r = Receipt{ReportID: id, DeletionCode: p.code}
		p.receipt = &r
	}
	s.mu.Unlock()
	if err != nil {
		if canceled {
			return Receipt{}, ErrCanceled
		}
		return Receipt{}, err
	}
	s.reportCreated(p.bundle)
	return r, nil
}

// Cancel stops a send in flight. The revision stays prepared; data the service already accepted is not retracted.
func (s *Service) Cancel() {
	s.mu.Lock()
	defer s.mu.Unlock()
	if p := s.prepared; p != nil && p.cancel != nil {
		p.cancel()
	}
}

var errStale = errors.New("the report changed since it was prepared: review and send again")

// clip cuts s to at most n bytes at a character boundary.
func clip(s string, n int) string {
	if len(s) <= n {
		return s
	}
	for n > 0 && !utf8.RuneStart(s[n]) {
		n--
	}
	return s[:n]
}

// finalOf describes what was frozen: the scrubbed text as it is in the archive and the images as they are in it.
func finalOf(b *bundle.Bundle, r *bundle.Reviewed) Prepared {
	var out Prepared
	out.Form = Form{
		Category: string(b.Category), Title: b.Report.Title, Description: b.Report.Description,
		Steps: b.Report.Steps, Plugin: b.Report.Plugin,
	}
	doc := r.Support
	out.Extra = Support{
		Expected: doc.Expected, Frequency: doc.Frequency, Impact: doc.Impact, Email: doc.Email,
		PriorReport: doc.PriorReport, AllowAI: doc.AllowAI, Images: []string{},
	}
	for _, a := range doc.Attachments {
		out.Extra.Images = append(out.Extra.Images, "data:"+a.MediaType+";base64,"+base64.StdEncoding.EncodeToString(r.Files[a.Path]))
	}
	return out
}
