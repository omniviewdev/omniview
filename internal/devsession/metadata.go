package devsession

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/omniviewdev/omniview/internal/devcontract"
)

// EnsurePrivateDirectory creates/canonicalizes a dedicated private runtime
// directory and applies the platform's owner-only permissions. Callers choose
// the development root explicitly; this does not infer workspace identity.
func EnsurePrivateDirectory(path string) (string, error) {
	if path == "" {
		return "", fmt.Errorf("%w: private directory is required", ErrOwnership)
	}
	canonical, err := devcontract.CanonicalPath(path)
	if err != nil {
		return "", err
	}
	if err := os.MkdirAll(canonical, 0700); err != nil {
		return "", err
	}
	info, err := os.Lstat(canonical)
	if err != nil {
		return "", err
	}
	if !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
		return "", fmt.Errorf("%w: runtime root must be a directory", ErrOwnership)
	}
	if err := restrictPrivatePath(canonical, true); err != nil {
		return "", err
	}
	return canonical, nil
}

// ValidatePrivateFile rejects symlinks, nonregular files, foreign owners and
// permissions/ACLs that allow other principals. It does not repair/adopt files.
// This is a point-in-time pathname check, not a retained file handle: appenders
// must bind validation to their opened handle (SameFile/no-follow checks) and
// keep their own serialization. Initialize a new log with WritePrivateFile.
func ValidatePrivateFile(path string) error {
	info, err := os.Lstat(path)
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() {
		return fmt.Errorf("%w: runtime file is not a regular file", ErrOwnership)
	}
	return checkPrivatePath(path, info)
}

// RecordError carries only known labels. Never expose decoder messages: even
// the name of an unexpected field can contain private data.
type RecordError struct {
	Kind   string
	Reason string
	cause  error
}

func (e *RecordError) Error() string {
	return "cannot read private " + e.Kind + " record: " + e.Reason +
		"; preserve existing state and check ownership and controller compatibility. Use the matching controller or a separate fresh workspace"
}

func (e *RecordError) Unwrap() error { return e.cause }

func privateRecordError(path, reason string, cause error) error {
	kind := filepath.Base(path)
	switch kind {
	case "launch.json", "launch-status.json", "launch-preferences.json", "refresh.json", "supervisor.json", "discovery.json", "leases.json", "link-protocol.json":
	default:
		kind = "runtime"
	}
	return &RecordError{Kind: kind, Reason: reason, cause: cause}
}

func privateAccessError(path string, err error) error {
	// Callers use os.IsNotExist to distinguish an absent record from a refusal.
	if os.IsNotExist(err) {
		return err
	}
	reason := "read failed"
	if errors.Is(err, ErrOwnership) {
		reason = "unsafe ownership, permissions or file type"
	} else if errors.Is(err, os.ErrPermission) {
		reason = "permission denied"
	}
	return privateRecordError(path, reason, err)
}

// ReadPrivateJSON decodes one complete private JSON document. Workspace and
// generation checks remain the consuming record's responsibility. Unknown
// fields and trailing documents are rejected rather than silently discarded.
func ReadPrivateJSON(path string, value any) error {
	if err := ValidatePrivateFile(path); err != nil {
		return privateAccessError(path, err)
	}
	file, err := os.Open(path)
	if err != nil {
		return privateAccessError(path, err)
	}
	defer file.Close()
	decoder := json.NewDecoder(file)
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(value); err != nil {
		reason := "malformed or incompatible JSON"
		var readErr *os.PathError
		switch {
		case errors.As(err, &readErr):
			return privateAccessError(path, err)
		case (filepath.Base(path) == "launch.json" || filepath.Base(path) == "refresh.json") && err.Error() == `json: unknown field "reviewedSDKRevision"`:
			reason = "obsolete SDK approval; this controller cannot import legacy launch settings"
		case strings.HasPrefix(err.Error(), "json: unknown field "):
			reason = "unsupported field in record schema"
		}
		return privateRecordError(path, reason, nil)
	}
	if _, tokenErr := decoder.Token(); !errors.Is(tokenErr, io.EOF) {
		return privateRecordError(path, "trailing content in runtime file", ErrOwnership)
	}
	return nil
}

// WritePrivateJSON atomically publishes json.Encoder bytes, including its final
// newline, with platform-private ownership/permissions. Ensure the dedicated
// parent directory first. Existing public/foreign/nonregular files are rejected.
// This writes one file; callers own generation checks and multi-file locking.
func WritePrivateJSON(path string, value any) error {
	return atomicPrivateWrite(path, func(file *os.File) error { return json.NewEncoder(file).Encode(value) })
}

// WritePrivateFile atomically publishes exact raw bytes, without JSON encoding
// or stdout output. Use for supervisor/MCP secret files and initial empty logs;
// appending remains the owner's retained-handle responsibility. Ensure the
// dedicated private parent directory first.
func WritePrivateFile(path string, content []byte) error {
	return atomicPrivateWrite(path, func(file *os.File) error { _, err := file.Write(content); return err })
}
