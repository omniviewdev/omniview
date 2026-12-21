package fieldgateway

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"net/textproto"
	"regexp"
	"runtime"
	"strconv"
	"time"

	"github.com/omniviewdev/omniview/internal/telemetry/hub/report"
)

var (
	receiptID          = regexp.MustCompile(`^ovr_[0123456789abcdefghjkmnpqrstvwxyz]{16}$`)
	errDeliveryUnknown = errors.New("We couldn't confirm delivery. Retry this report or save a bundle.")
	errOversize        = errors.New("This report is too large. Remove an attachment or diagnostic item and review again.")
	errDenied          = errors.New("The reporting service refused this submission. Save a bundle instead.")
)

// SendBundle shares install registration with the field exporter, not its
// telemetry spool. Only an explicit user action may send or retry a report.
func (c *Client) SendBundle(ctx context.Context, upload report.Upload, version, channel string) (string, error) {
	if len(upload.Data) > report.MaxArchive {
		return "", errOversize
	}
	ctx, cancel := context.WithTimeout(ctx, 25*time.Second)
	defer cancel()
	select {
	case c.gate <- struct{}{}:
		defer func() { <-c.gate }()
	case <-ctx.Done():
		return "", errDeliveryUnknown
	}
	if delay := time.Until(c.bundleRetry); delay > 0 {
		return "", retryMessage(delay)
	}
	id, err := c.ids.InstallID()
	if err != nil || id == c.revoked {
		return "", errDenied
	}
	prefix, suffix, contentType, err := envelope(upload, version, channel)
	if err != nil {
		return "", err
	}
	length := len(prefix) + len(upload.Data) + len(suffix)
	if length > report.MaxWire {
		return "", errOversize
	}
	client := http.Client{CheckRedirect: stopRedirect}
	for attempt := range 2 {
		token, expires, current := c.ids.TokenFor(id)
		if !current {
			return "", errDenied
		}
		if attempt != 0 || token == "" || !expires.After(time.Now()) {
			if delay, failure := c.renew(ctx, id); failure != nil {
				if delay > 0 {
					return "", c.waitForRetry(delay)
				}
				return "", errors.New("Could not register with the reporting service. Try again later.")
			}
			token = c.last.Token
		}
		body := io.MultiReader(bytes.NewReader(prefix), bytes.NewReader(upload.Data), bytes.NewReader(suffix))
		req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.base+"/v1/bundle", body)
		if err != nil {
			return "", errDenied
		}
		req.ContentLength = int64(length)
		req.Header.Set("Content-Type", contentType)
		req.Header.Set("Authorization", "Bearer "+token)
		resp, err := client.Do(req)
		if err != nil {
			return "", errDeliveryUnknown
		}
		data, readErr := io.ReadAll(io.LimitReader(resp.Body, maxResponse+1))
		_ = resp.Body.Close()
		switch resp.StatusCode {
		case http.StatusUnauthorized:
			continue
		case http.StatusForbidden:
			// Intake can be disabled independently of install registration.
			// Do not revoke OTLP credentials for a reports-only restriction.
			return "", errDenied
		case http.StatusRequestEntityTooLarge:
			return "", errOversize
		case http.StatusTooManyRequests:
			seconds, parseErr := strconv.ParseUint(resp.Header.Get("Retry-After"), 10, 32)
			if parseErr != nil || seconds == 0 {
				seconds = 60
			}
			return "", c.waitForRetry(time.Duration(seconds) * time.Second)
		}
		if resp.StatusCode >= 400 && resp.StatusCode < 500 {
			return "", errDenied
		}
		var result struct {
			ID string `json:"report_id"`
		}
		if resp.StatusCode/100 != 2 || readErr != nil || len(data) > maxResponse || json.Unmarshal(data, &result) != nil || !receiptID.MatchString(result.ID) {
			return "", errDeliveryUnknown
		}
		return result.ID, nil
	}
	return "", errDenied
}

func (c *Client) waitForRetry(delay time.Duration) error {
	c.bundleRetry = time.Now().Add(delay)
	return retryMessage(delay)
}

func retryMessage(delay time.Duration) error {
	return fmt.Errorf("Report limit reached. Try again in %s.", delay.Truncate(time.Second).String())
}

// Frame the reviewed bytes without allocating a second copy of the archive.
func envelope(upload report.Upload, version, channel string) ([]byte, []byte, string, error) {
	sum := sha256.Sum256(upload.Data)
	meta := map[string]string{
		"app_version": version, "channel": channel, "os": runtime.GOOS, "arch": runtime.GOARCH,
		"kind": upload.Kind, "submission_id": upload.SubmissionID, "deletion_sha256": upload.DeletionSHA256,
		"payload_sha256": hex.EncodeToString(sum[:]),
	}
	if upload.Fingerprint != "" {
		meta["fingerprint"] = upload.Fingerprint
	}
	if upload.PluginID != "" {
		meta["plugin_id"] = upload.PluginID
	}
	var buf bytes.Buffer
	writer := multipart.NewWriter(&buf)
	part, err := writer.CreateFormField("meta")
	if err != nil {
		return nil, nil, "", err
	}
	if err = json.NewEncoder(part).Encode(meta); err != nil {
		return nil, nil, "", err
	}
	if _, err = writer.CreatePart(textproto.MIMEHeader{
		"Content-Disposition": {`form-data; name="file"; filename="report.zip"`},
		"Content-Type":        {"application/zip"},
	}); err != nil {
		return nil, nil, "", err
	}
	n := buf.Len()
	if err = writer.Close(); err != nil {
		return nil, nil, "", err
	}
	return buf.Bytes()[:n], buf.Bytes()[n:], writer.FormDataContentType(), nil
}
