package activity

import (
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"time"

	sdkaction "github.com/omniviewdev/plugin-sdk/pkg/action"
)

const (
	maxPreImageEntries = 16
	maxPreImagePath    = 128
	maxPreImageValue   = 256
	maxPreImageBytes   = 4 << 10
)

// PreImage is private rollback evidence. Never offer rollback from an
// incomplete image, including one with withheld or redacted values.
type PreImage struct {
	Entries     []PreImageEntry `json:"entries"`
	Truncated   bool            `json:"truncated"`
	PreviewedAt time.Time       `json:"previewedAt"`
}

// PreImageEntry names a JSON Pointer and the JSON text at that path before
// the change. A withheld value has no Before, not the JSON value null.
type PreImageEntry struct {
	Path   string `json:"path"`
	Before string `json:"before,omitempty"`
}

// SetActionPreImage binds the hub's validated, redacted preview once, while
// the owned run is still awaiting dispatch. No image enters an Activity view.
func (s *Service) SetActionPreImage(owner, id string, changes []sdkaction.Change, previewedAt time.Time) error {
	image, err := actionPreImage(changes, previewedAt)
	if err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	v, err := s.ownedLocked(owner, id)
	if err != nil {
		return err
	}
	if v.Origin == nil || v.PreImage != nil || v.Record.Task.State != stateStarting {
		return errors.New("action cannot accept a pre-image")
	}
	v.PreImage = image
	if err = s.fitOpenLocked(owner, &v); err != nil {
		return err
	}
	_, err = s.persistAndPublishLocked(v)
	return err
}

// PreImageOf returns a detached copy for native host code only.
func (s *Service) PreImageOf(id string) (PreImage, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	image := s.state.Records[id].PreImage
	if image == nil {
		return PreImage{Entries: nil, Truncated: false, PreviewedAt: time.Time{}}, false
	}
	return PreImage{Entries: slices.Clone(image.Entries), Truncated: image.Truncated, PreviewedAt: image.PreviewedAt}, true
}

// Cut only whole entries or whole values. Never turn a path or JSON value
// into a different one by keeping a prefix. Count escaped bytes on disk.
func actionPreImage(changes []sdkaction.Change, previewedAt time.Time) (*PreImage, error) {
	if previewedAt.IsZero() {
		return nil, errors.New("activity pre-image requires a preview time")
	}
	if err := (sdkaction.Preview{Changes: changes, Warnings: nil, Blockers: nil}).Validate(); err != nil {
		return nil, err
	}
	image := &PreImage{
		Entries: make([]PreImageEntry, 0, min(len(changes), maxPreImageEntries)), Truncated: false, PreviewedAt: previewedAt.UTC(),
	}
	remaining := maxPreImageBytes - len(`{"entries":[],"truncated":false,"previewedAt":""}`) - len(image.PreviewedAt.Format(time.RFC3339Nano))
	for _, change := range changes {
		if change.Op != sdkaction.ChangeReplace && change.Op != sdkaction.ChangeRemove {
			continue
		}
		if len(image.Entries) == maxPreImageEntries {
			image.Truncated = true
			break
		}
		if len(change.Path) > maxPreImagePath {
			image.Truncated = true
			continue
		}
		entry := PreImageEntry{Path: change.Path, Before: change.Before}
		if len(entry.Before) > maxPreImageValue {
			entry.Before = ""
		}
		if entry.Before == "" || strings.Contains(entry.Path, "[REDACTED]") || strings.Contains(entry.Before, "[REDACTED]") {
			image.Truncated = true
		}
		encoded, err := json.Marshal(entry)
		if err != nil {
			return nil, err
		}
		if len(encoded) > remaining {
			image.Truncated = true
			break
		}
		remaining -= len(encoded) + 1 // Reserve the next comma.
		image.Entries = append(image.Entries, entry)
	}
	return image, nil
}

// Decode only the two fields written by the host. Case aliases, extra fields
// and incomplete evidence presented as complete must not enable a rollback.
func (entry *savedActivityRecord) decodePreImage(decoder *json.Decoder) error {
	var raw json.RawMessage
	if err := decoder.Decode(&raw); err != nil {
		return err
	}
	if len(raw) > maxPreImageBytes {
		return errors.New("activity pre-image exceeds size limit")
	}
	var rows []json.RawMessage
	var truncated *bool
	var previewedAt time.Time
	fieldsDecoder := activityJSONDecoder(raw)
	err := decodeActivityObject(fieldsDecoder, "activity pre-image", func(key string) error {
		switch key {
		case "entries":
			return fieldsDecoder.Decode(&rows)
		case "truncated":
			return fieldsDecoder.Decode(&truncated)
		case "previewedAt":
			return fieldsDecoder.Decode(&previewedAt)
		default:
			return errors.New("unknown activity pre-image field")
		}
	})
	if err != nil || rows == nil || len(rows) > maxPreImageEntries || truncated == nil {
		return errors.New("invalid activity pre-image")
	}
	changes := make([]sdkaction.Change, len(rows))
	for i, row := range rows {
		var fields map[string]*string
		if json.Unmarshal(row, &fields) != nil || fields["path"] == nil {
			return errors.New("invalid activity pre-image path")
		}
		changes[i].Path, changes[i].Op = *fields["path"], sdkaction.ChangeRemove
		delete(fields, "path")
		if value := fields["before"]; value != nil && len(*value) <= maxPreImageValue {
			changes[i].Before = *value
			delete(fields, "before")
		}
		if len(fields) != 0 {
			return errors.New("unknown activity pre-image entry field")
		}
	}
	image, err := actionPreImage(changes, previewedAt)
	if err != nil || len(image.Entries) != len(rows) || image.Truncated && !*truncated {
		return errors.New("invalid activity pre-image evidence")
	}
	image.Truncated = *truncated
	entry.preImage = image
	return nil
}
