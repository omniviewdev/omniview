package fieldgateway

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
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

// userError is a message shown to the user verbatim, so it keeps sentence
// capitalization and punctuation.
type userError string

func (e userError) Error() string { return string(e) }

const (
	bundleTimeout     = 25 * time.Second
	defaultRetryAfter = 60
	attempts          = 2
)

var (
	receiptID          = regexp.MustCompile(`^ovr_[0123456789abcdefghjkmnpqrstvwxyz]{16}$`)
	errDeliveryUnknown = userError("We couldn't confirm delivery. Retry this report or save a bundle.")
	errOversize        = userError("This report is too large. Remove an attachment or diagnostic item and review again.")
	errDenied          = userError("The reporting service refused this submission. Save a bundle instead.")
	errRegister        = userError("Could not register with the reporting service. Try again later.")
)

// SendBundle shares install registration with the field exporter, not its
// telemetry spool. Only an explicit user action may send or retry a report.
func (c *Client) SendBundle(ctx context.Context, upload report.Upload, version, channel string) (string, error) {
	if len(upload.Data) > report.MaxArchive {
		return "", errOversize
	}
	ctx, cancel := context.WithTimeout(ctx, bundleTimeout)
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
	for attempt := range attempts {
		token, tokenErr := c.bundleToken(ctx, id, attempt != 0)
		if tokenErr != nil {
			return "", tokenErr
		}
		body := io.MultiReader(bytes.NewReader(prefix), bytes.NewReader(upload.Data), bytes.NewReader(suffix))
		req, reqErr := http.NewRequestWithContext(ctx, http.MethodPost, c.base+"/v1/bundle", body)
		if reqErr != nil {
			return "", errDenied
		}
		req.ContentLength = int64(length)
		req.Header.Set("Content-Type", contentType)
		req.Header.Set("Authorization", "Bearer "+token)
		receipt, retry, outcome := c.postBundle(&client, req)
		if !retry {
			return receipt, outcome
		}
	}
	return "", errDenied
}

// bundleToken returns a bearer token, renewing registration when forced or
// when the cached token is missing or expired.
func (c *Client) bundleToken(ctx context.Context, id string, force bool) (string, error) {
	token, expires, current := c.ids.TokenFor(id)
	if !current {
		return "", errDenied
	}
	if force || token == "" || !expires.After(time.Now()) {
		if delay, failure := c.renew(ctx, id); failure != nil {
			if delay > 0 {
				return "", c.waitForRetry(delay)
			}
			return "", errRegister
		}
		token = c.last.Token
	}
	return token, nil
}

// postBundle performs one upload. retry reports a 401 that warrants renewing
// the token and trying again.
func (c *Client) postBundle(client *http.Client, req *http.Request) (string, bool, error) {
	resp, err := client.Do(req)
	if err != nil {
		return "", false, errDeliveryUnknown
	}
	data, readErr := io.ReadAll(io.LimitReader(resp.Body, maxResponse+1))
	_ = resp.Body.Close()
	switch resp.StatusCode {
	case http.StatusUnauthorized:
		return "", true, nil
	case http.StatusForbidden:
		// Intake can be disabled independently of install registration.
		// Do not revoke OTLP credentials for a reports-only restriction.
		return "", false, errDenied
	case http.StatusRequestEntityTooLarge:
		return "", false, errOversize
	case http.StatusTooManyRequests:
		seconds, parseErr := strconv.ParseUint(resp.Header.Get("Retry-After"), 10, 32)
		if parseErr != nil || seconds == 0 {
			seconds = defaultRetryAfter
		}
		return "", false, c.waitForRetry(time.Duration(seconds) * time.Second)
	}
	if resp.StatusCode >= http.StatusBadRequest && resp.StatusCode < http.StatusInternalServerError {
		return "", false, errDenied
	}
	var result struct {
		ID string `json:"report_id"`
	}
	if resp.StatusCode/100 != 2 || readErr != nil || len(data) > maxResponse || json.Unmarshal(data, &result) != nil || !receiptID.MatchString(result.ID) {
		return "", false, errDeliveryUnknown
	}
	return result.ID, false, nil
}

func (c *Client) waitForRetry(delay time.Duration) error {
	c.bundleRetry = time.Now().Add(delay)
	return retryMessage(delay)
}

func retryMessage(delay time.Duration) error {
	return userError("Report limit reached. Try again in " + delay.Truncate(time.Second).String() + ".")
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
