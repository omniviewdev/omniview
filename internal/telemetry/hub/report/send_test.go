package report

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"os"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/internal/telemetry/hub/bundle"
)

func pngURL(t *testing.T) string {
	t.Helper()
	im := image.NewRGBA(image.Rect(0, 0, 8, 6))
	im.Set(1, 1, color.RGBA{R: 200, A: 255})
	var buf bytes.Buffer
	require.NoError(t, png.Encode(&buf, im))
	return "data:image/png;base64," + base64.StdEncoding.EncodeToString(buf.Bytes())
}

func sendService(t *testing.T, send func(context.Context, Upload) (string, error)) *Service {
	t.Helper()
	now := time.Now()
	s := newService(t, state(t, "zz-secret", now), now)
	s.cfg.Send = send
	_, err := s.Begin(context.Background(), Launch{Category: "bug"})
	require.NoError(t, err)
	return s
}

func TestPrepareSubmitSendsTheReviewedArchiveOnce(t *testing.T) {
	var got []Upload
	s := sendService(t, func(_ context.Context, up Upload) (string, error) {
		got = append(got, up)
		return "ovr_abcdef1201234567", nil
	})
	extra := Support{Expected: "it works", Impact: "blocked", Email: "a@example.com", AllowAI: true, Images: []string{pngURL(t)}}
	p, err := s.Prepare(Form{Description: "broken", Title: "t"}, extra)
	require.NoError(t, err)

	rec, err := s.Submit(p.Revision)
	require.NoError(t, err)
	again, err := s.Submit(p.Revision)
	require.NoError(t, err)
	require.Equal(t, rec, again)
	require.Len(t, got, 1, "a delivered revision is not sent twice")
	require.Equal(t, "ovr_abcdef1201234567", rec.ReportID)
	require.EqualValues(t, len(got[0].Data), p.Bytes)

	raw, err := hex.DecodeString(rec.DeletionCode)
	require.NoError(t, err)
	sum := sha256.Sum256(raw)
	require.Equal(t, hex.EncodeToString(sum[:]), got[0].DeletionSHA256)
	require.NotContains(t, string(got[0].Data), rec.DeletionCode)

	r, err := bundle.Review(got[0].Data)
	require.NoError(t, err)
	require.Equal(t, "a@example.com", r.Support.Email)
	require.Empty(t, r.Manifest.SessionID)
	require.Empty(t, r.Manifest.TraceIDs)
	require.Empty(t, r.Manifest.Items)
	require.Nil(t, r.Manifest.Capture)
	require.Len(t, r.Support.Attachments, 1)
	require.Equal(t, KindIssue, got[0].Kind)
}

func TestEditsAndNewRevisionsInvalidateOldOnes(t *testing.T) {
	s := sendService(t, func(context.Context, Upload) (string, error) { return "ovr_abcdef1201234567", nil })
	p, err := s.Prepare(Form{Description: "a"}, Support{})
	require.NoError(t, err)
	_, err = s.SetItem("logs", false)
	require.NoError(t, err)
	_, err = s.Submit(p.Revision)
	require.ErrorIs(t, err, errStale)

	p1, err := s.Prepare(Form{Description: "a"}, Support{})
	require.NoError(t, err)
	p2, err := s.Prepare(Form{Description: "b"}, Support{})
	require.NoError(t, err)
	_, err = s.Submit(p1.Revision)
	require.ErrorIs(t, err, errStale)
	_, err = s.Submit(p2.Revision)
	require.NoError(t, err)
}

func TestRetryReusesTheSameBytesAndIDs(t *testing.T) {
	var got []Upload
	fail := true
	s := sendService(t, func(_ context.Context, up Upload) (string, error) {
		got = append(got, up)
		if fail {
			fail = false
			return "", errors.New("timeout")
		}
		return "ovr_abcdef1201234567", nil
	})
	p, err := s.Prepare(Form{Description: "a"}, Support{})
	require.NoError(t, err)
	_, err = s.Submit(p.Revision)
	require.Error(t, err)
	_, err = s.Submit(p.Revision)
	require.NoError(t, err)
	require.Equal(t, got[0], got[1])
}

func TestCancelStopsTheSendAndKeepsTheRevision(t *testing.T) {
	started := make(chan struct{})
	var calls atomic.Int32
	s := sendService(t, func(ctx context.Context, _ Upload) (string, error) {
		if calls.Add(1) == 1 {
			close(started)
			<-ctx.Done()
			return "", ctx.Err()
		}
		return "ovr_abcdef1201234567", nil
	})
	p, err := s.Prepare(Form{Description: "a"}, Support{})
	require.NoError(t, err)
	done := make(chan error, 1)
	go func() { _, e := s.Submit(p.Revision); done <- e }()
	<-started
	s.Cancel()
	require.ErrorIs(t, <-done, ErrCanceled)
	_, err = s.Submit(p.Revision)
	require.NoError(t, err)
}

func TestUnavailableBlocksPrepareAndSubmitButNotSave(t *testing.T) {
	why := ""
	s := sendService(t, func(context.Context, Upload) (string, error) { return "ovr_abcdef1201234567", nil })
	s.cfg.Unavailable = func() string { return why }
	p, err := s.Prepare(Form{Description: "a"}, Support{})
	require.NoError(t, err)
	why = "Your organisation does not allow private reports."
	_, err = s.Submit(p.Revision)
	require.ErrorContains(t, err, "organisation")
	_, err = s.Prepare(Form{Description: "a"}, Support{})
	require.ErrorContains(t, err, "organisation")
	d, err := s.Rebuild(context.Background(), RebuildRequest{Category: "bug"})
	require.NoError(t, err)
	require.Equal(t, why, d.Unavailable)
	res, err := s.SaveBundle(Form{Description: "a"}, Support{Email: "a@example.com"})
	require.NoError(t, err)
	require.True(t, res.Saved)
	zr, err := zip.OpenReader(res.Path)
	require.NoError(t, err)
	defer zr.Close()
	raw, err := os.ReadFile(res.Path)
	require.NoError(t, err)
	r, err := bundle.Review(raw)
	require.NoError(t, err)
	require.Empty(t, r.Support.Email, "a local export holds no contact address")
}

func TestReportBindingRejectsForeignRenderer(t *testing.T) {
	b := NewBinding(nil, func(context.Context) bool { return false })
	ctx := t.Context()
	_, err := b.Begin(ctx, Launch{})
	require.ErrorIs(t, err, errWrongWindow)
	_, err = b.Rebuild(ctx, RebuildRequest{})
	require.ErrorIs(t, err, errWrongWindow)
	_, err = b.SetItem(ctx, "logs", true)
	require.ErrorIs(t, err, errWrongWindow)
	_, err = b.Preview(ctx, "logs")
	require.ErrorIs(t, err, errWrongWindow)
	_, err = b.SaveBundle(ctx, Form{}, Support{})
	require.ErrorIs(t, err, errWrongWindow)
	_, err = b.Prepare(ctx, Form{}, Support{})
	require.ErrorIs(t, err, errWrongWindow)
	_, err = b.Submit(ctx, "revision")
	require.ErrorIs(t, err, errWrongWindow)
	require.ErrorIs(t, b.Cancel(ctx), errWrongWindow)
	require.ErrorIs(t, b.Discard(ctx), errWrongWindow)
}

func TestFlightRecordingIsLocalOnly(t *testing.T) {
	var saved []*bundle.Bundle
	s, capture := slowService(t, &saved)
	capture.Flight = []bundle.CaptureFile{{Name: "trace", Data: []byte("binary recording")}}
	s.cfg.Send = func(context.Context, Upload) (string, error) {
		t.Fatal("flight recording must not leave the device")
		return "", nil
	}
	_, err := s.Begin(t.Context(), Launch{Category: "slow"})
	require.NoError(t, err)
	_, err = s.SetItem("flight", true)
	require.NoError(t, err)
	form := Form{Description: "slow"}
	_, err = s.Prepare(form, Support{})
	require.ErrorContains(t, err, "saved locally")
	_, err = s.SaveBundle(form, Support{})
	require.NoError(t, err)
	require.NotNil(t, saved[0].Item(bundle.ItemFlight))
}

func TestInvalidExtraIsRefused(t *testing.T) {
	s := sendService(t, func(context.Context, Upload) (string, error) { return "ovr_abcdef1201234567", nil })
	var jpg bytes.Buffer
	require.NoError(t, jpeg.Encode(&jpg, image.NewGray(image.Rect(0, 0, 4, 4)), nil))
	withComment := append(append([]byte{}, jpg.Bytes()[:2]...), 0xff, 0xfe, 0x00, 0x04, 'h', 'i')
	withComment = append(withComment, jpg.Bytes()[2:]...)
	for name, extra := range map[string]Support{
		"impact":     {Impact: "huge"},
		"email":      {Email: "Name <a@example.com>"},
		"prior":      {PriorReport: "../x"},
		"jpeg meta":  {Images: []string{"data:image/jpeg;base64," + base64.StdEncoding.EncodeToString(withComment)}},
		"svg":        {Images: []string{"data:image/svg+xml;base64,PHN2Zz48L3N2Zz4="}},
		"four":       {Images: []string{pngURL(t), pngURL(t), pngURL(t), pngURL(t)}},
		"not base64": {Images: []string{"data:image/png;base64,***"}},
	} {
		_, err := s.Prepare(Form{Description: "a"}, extra)
		require.Error(t, err, name)
	}
	_, err := s.Prepare(Form{Description: string(bytes.Repeat([]byte("a"), maxDescriptionBytes+1))}, Support{})
	require.Error(t, err)
	_, err = s.Prepare(Form{Description: string(bytes.Repeat([]byte("a"), maxDescriptionBytes))}, Support{})
	require.NoError(t, err)
}
