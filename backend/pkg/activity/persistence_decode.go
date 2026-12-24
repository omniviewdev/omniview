package activity

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/omniviewdev/omniview/backend/pkg/access"
	sdk "github.com/omniviewdev/plugin-sdk/pkg/activity"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

const (
	legacyActivityDiskVersion = 1
	activityDiskVersion       = 2
	// Match the SDK's activity presentation limit before allocating controls.
	maxSavedActivityControls = 8
	savedActivityFieldKind   = "kind"
)

var errSavedActivityControlLimit = errors.New("activity presentation exceeds control count limit")

// Only the action pin and presentation controls have version-specific decoding.
type savedActivityRecord struct {
	owner        string
	actor        *storedActor
	origin       *access.Origin
	preImage     *PreImage
	nativeAction *storedNativeAction
	record       sdk.Record
	pin          json.RawMessage
	presentation savedActivityPresentation
}

type savedActivityPresentation struct {
	resourcev2.ActivityPresentation
	Actions []json.RawMessage `json:"actions,omitempty"`
}

// decodePersistedState takes JSON already checked for duplicate keys and structural budgets. It also returns the
// version the history was saved with; the state is always of the current one.
func decodePersistedState(data []byte) (diskState, uint32, error) {
	var version uint32
	var revision uint64
	var records map[string]savedActivityRecord
	decoder := activityJSONDecoder(data)
	if err := decodeActivityObject(decoder, "activity history", func(key string) error {
		switch key {
		case "version":
			return decoder.Decode(&version)
		case "revision":
			return decoder.Decode(&revision)
		case "records":
			var err error
			records, err = decodeSavedActivityRecords(decoder)
			return err
		default:
			return errors.New("unknown activity history field")
		}
	}); err != nil {
		return diskState{}, 0, err
	}
	legacy := version == legacyActivityDiskVersion
	if !legacy && version != activityDiskVersion {
		return diskState{}, 0, fmt.Errorf("unsupported activity schema version %d", version)
	}
	if records == nil {
		return diskState{}, 0, errors.New("activity records must be an object")
	}
	state := diskState{Version: activityDiskVersion, Revision: revision, Records: make(map[string]storedRecord, len(records))}
	for id, entry := range records {
		record, err := entry.decode(legacy)
		if err != nil {
			return diskState{}, 0, err
		}
		state.Records[id] = record
	}
	if err := validatePersistedState(state); err != nil {
		return diskState{}, 0, err
	}
	return state, version, nil
}

func (entry *savedActivityRecord) decode(legacy bool) (storedRecord, error) {
	if legacy && entry.nativeAction != nil {
		return storedRecord{}, errors.New("legacy activity cannot carry native action lineage")
	}
	if err := entry.decodePin(legacy); err != nil {
		return storedRecord{}, err
	}
	presentation, err := entry.presentation.decode(entry.owner, legacy)
	if err != nil {
		return storedRecord{}, err
	}
	entry.record.Presentation = presentation
	return storedRecord{Owner: entry.owner, Record: entry.record, Actor: entry.actor, Origin: entry.origin, PreImage: entry.preImage, NativeAction: entry.nativeAction}, nil
}

func (entry *savedActivityRecord) decodePin(legacy bool) error {
	if len(entry.pin) == 0 {
		return nil
	}
	pin, err := decodeSavedActionPin(entry.pin, legacy)
	if err != nil {
		return err
	}
	if !legacy {
		entry.record.Action = &pin
		return nil
	}
	if entry.record.Kind != kindTask || !strings.HasPrefix(entry.owner, "native:") {
		return errors.New("legacy action pin requires a host-owned task")
	}
	// A v1 pin is not an observation of the current descriptor or its effect.
	return validateActionPinIdentity(&pin)
}

// Stream exact field names at each envelope around pins and controls. Go's
// struct decoder would otherwise let a differently cased key replace a value.
func decodeSavedActivityRecords(decoder *json.Decoder) (map[string]savedActivityRecord, error) {
	records := make(map[string]savedActivityRecord)
	err := decodeActivityObject(decoder, "activity records", func(id string) error {
		if len(records) == maxPersistedActivities {
			return fmt.Errorf("persisted activity count exceeds %d", maxPersistedActivities)
		}
		var entry savedActivityRecord
		err := decodeActivityObject(decoder, "stored activity", func(key string) error {
			switch key {
			case "owner":
				return decoder.Decode(&entry.owner)
			case "actor":
				return entry.decodeActor(decoder)
			case "origin":
				return entry.decodeOrigin(decoder)
			case "preImage":
				return entry.decodePreImage(decoder)
			case "nativeAction":
				return entry.decodeNativeAction(decoder)
			case "record":
				return entry.decodeRecord(decoder)
			default:
				return errors.New("unknown stored activity field")
			}
		})
		if err != nil {
			return err
		}
		records[id] = entry
		return nil
	})
	return records, err
}

func (entry *savedActivityRecord) decodeOrigin(decoder *json.Decoder) error {
	origin := new(access.Origin)
	entry.origin = origin
	return decodeActivityObject(decoder, "activity origin", func(key string) error {
		switch key {
		case savedActivityFieldKind:
			return decoder.Decode(&origin.Kind)
		case "checkID":
			return decoder.Decode(&origin.CheckID)
		case "checkVersion":
			return decoder.Decode(&origin.CheckVersion)
		case "findingID":
			return decoder.Decode(&origin.FindingID)
		case "fixID":
			return decoder.Decode(&origin.FixID)
		case "evidenceHash":
			return decoder.Decode(&origin.EvidenceHash)
		case "ofRun":
			return decoder.Decode(&origin.OfRun)
		default:
			return errors.New("unknown activity origin field")
		}
	})
}

func (entry *savedActivityRecord) decodeActor(decoder *json.Decoder) error {
	actor := new(storedActor)
	entry.actor = actor
	return decodeActivityObject(decoder, "activity actor", func(key string) error {
		switch key {
		case savedActivityFieldKind:
			return decoder.Decode(&actor.Kind)
		case "sessionID":
			return decoder.Decode(&actor.SessionID)
		default:
			return errors.New("unknown activity actor field")
		}
	})
}

func (entry *savedActivityRecord) decodeNativeAction(decoder *json.Decoder) error {
	m := new(storedNativeAction)
	entry.nativeAction = m
	return decodeActivityObject(decoder, "native action metadata", func(key string) error {
		switch key {
		case "retryRootId":
			return decoder.Decode(&m.RetryRootID)
		case "attempt":
			return decoder.Decode(&m.Attempt)
		case "superseded":
			return decoder.Decode(&m.Superseded)
		case "typeTarget":
			return decoder.Decode(&m.TypeTarget)
		case "batchSize":
			return decoder.Decode(&m.BatchSize)
		case "batchChild":
			return decoder.Decode(&m.BatchChild)
		case "batchSkipped":
			return decoder.Decode(&m.BatchSkipped)
		default:
			return errors.New("unknown native action field")
		}
	})
}

func (entry *savedActivityRecord) decodeRecord(decoder *json.Decoder) error {
	r := &entry.record
	return decodeActivityObject(decoder, "activity record", func(key string) error {
		var dst any
		switch key {
		case "id":
			dst = &r.ID
		case "revision":
			dst = &r.Revision
		case "source":
			dst = &r.Source
		case savedActivityFieldKind:
			dst = &r.Kind
		case "severity":
			dst = &r.Severity
		case "createdAt":
			dst = &r.CreatedAt
		case "updatedAt":
			dst = &r.UpdatedAt
		case "observedAt":
			dst = &r.ObservedAt
		case "finishedAt":
			dst = &r.FinishedAt
		case "parentId":
			dst = &r.ParentID
		case "presentation":
			return entry.presentation.decodeFields(decoder)
		case "task":
			dst = &r.Task
		case "alert":
			dst = &r.Alert
		case "action":
			dst = &entry.pin
		case "data":
			dst = &r.Data
		case "visibility":
			dst = &r.Visibility
		default:
			return errors.New("unknown activity record field")
		}
		return decoder.Decode(dst)
	})
}

func (p *savedActivityPresentation) decodeFields(decoder *json.Decoder) error {
	return decodeActivityObject(decoder, "activity presentation", func(key string) error {
		var dst any
		switch key {
		case "title":
			dst = &p.Title
		case "message":
			dst = &p.Message
		case "details":
			dst = &p.Details
		case "progress":
			dst = &p.Progress
		case "metrics":
			dst = &p.Metrics
		case "actions":
			var err error
			p.Actions, err = decodeSavedActivityControls(decoder)
			return err
		default:
			return errors.New("unknown activity presentation field")
		}
		return decoder.Decode(dst)
	})
}

func decodeSavedActivityControls(decoder *json.Decoder) ([]json.RawMessage, error) {
	token, err := decoder.Token()
	if err != nil {
		return nil, err
	}
	if token != json.Delim('[') {
		return nil, errors.New("activity presentation controls must be an array")
	}
	var controls []json.RawMessage
	for decoder.More() {
		if len(controls) == maxSavedActivityControls {
			return nil, errSavedActivityControlLimit
		}
		var control json.RawMessage
		if decodeErr := decoder.Decode(&control); decodeErr != nil {
			return nil, decodeErr
		}
		controls = append(controls, control)
	}
	_, err = decoder.Token()
	return controls, err
}

func decodeActivityObject(decoder *json.Decoder, label string, field func(string) error) error {
	token, err := decoder.Token()
	if err != nil {
		return err
	}
	if token != json.Delim('{') {
		return fmt.Errorf("%s must be an object", label)
	}
	for decoder.More() {
		key, keyErr := decoder.Token()
		if keyErr != nil {
			return keyErr
		}
		name, ok := key.(string)
		if !ok {
			return fmt.Errorf("%s has a non-string field name", label)
		}
		if fieldErr := field(name); fieldErr != nil {
			return fieldErr
		}
	}
	_, err = decoder.Token()
	return err
}

func decodeSavedActionPin(data json.RawMessage, legacy bool) (sdk.ActionPin, error) {
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(data, &fields); err != nil || fields == nil {
		return sdk.ActionPin{}, errors.New("invalid action pin object")
	}
	if _, hasLabel := fields["label"]; !legacy && !hasLabel {
		return sdk.ActionPin{}, errors.New("missing action pin label")
	}
	var pin sdk.ActionPin
	var discardedDangerous bool
	// Match exact names. Case aliases must not overwrite a recorded effect.
	for name, value := range fields {
		var dst any
		switch name {
		case "id":
			dst = &pin.ID
		case "label":
			dst = &pin.Label
		case "streaming":
			dst = &pin.Streaming
		case "scope":
			dst = &pin.Scope
		case "digest":
			dst = &pin.Digest
		case "effect":
			if !legacy {
				dst = &pin.Effect
			}
		case "dangerous":
			if legacy {
				dst = &discardedDangerous
			}
		}
		if dst == nil || bytes.Equal(value, []byte("null")) || json.Unmarshal(value, dst) != nil {
			return sdk.ActionPin{}, errors.New("invalid action pin field")
		}
	}
	return pin, nil
}

func (p *savedActivityPresentation) decode(owner string, legacy bool) (resourcev2.ActivityPresentation, error) {
	presentation := p.ActivityPresentation
	if len(p.Actions) == 0 {
		return presentation, nil
	}
	if legacy {
		// Count the original controls and descriptor bytes against the presentation
		// budget before removing any obsolete payloads.
		encoded, err := json.Marshal(p)
		if err != nil || len(encoded) > resourcev2.MaxActivityPresentationBytes {
			return resourcev2.ActivityPresentation{}, errors.New("legacy activity presentation exceeds limit")
		}
	}
	presentation.Actions = make([]resourcev2.ActivityAction, len(p.Actions))
	for i, data := range p.Actions {
		if err := decodeSavedActivityControl(data, &presentation.Actions[i], legacy); err != nil {
			return resourcev2.ActivityPresentation{}, err
		}
	}
	if legacy {
		if err := validatePresentation(presentation, owner, true); err != nil {
			return resourcev2.ActivityPresentation{}, err
		}
		presentation.Actions = slices.DeleteFunc(presentation.Actions, func(a resourcev2.ActivityAction) bool {
			return a.Kind == "resource-action" || a.Kind == "cancel-task"
		})
		if len(presentation.Actions) == 0 {
			presentation.Actions = nil
		}
	}
	return presentation, nil
}

func decodeSavedActivityControl(data json.RawMessage, control *resourcev2.ActivityAction, legacy bool) error {
	decoder := activityJSONDecoder(data)
	return decodeActivityObject(decoder, "activity control", func(key string) error {
		switch key {
		case "id":
			return decoder.Decode(&control.ID)
		case savedActivityFieldKind:
			return decoder.Decode(&control.Kind)
		case "label":
			return decoder.Decode(&control.Label)
		case "taskId":
			return decoder.Decode(&control.TaskID)
		case "target":
			control.Target = new(resourcev2.ResourceNavigationIntent)
			return decodeSavedControlTarget(decoder, control.Target)
		case "intent":
			control.Intent = new(resourcev2.ResourceActionIntent)
			return decodeSavedControlIntent(decoder, control.Intent, legacy)
		default:
			return errors.New("unknown activity control field")
		}
	})
}

func decodeSavedControlTarget(decoder *json.Decoder, target *resourcev2.ResourceNavigationIntent) error {
	return decodeActivityObject(decoder, "activity navigation target", func(key string) error {
		switch key {
		case "pluginID":
			return decoder.Decode(&target.PluginID)
		case "targetId":
			return decoder.Decode(&target.TargetID)
		case "route":
			return decoder.Decode(&target.Route)
		case "reference":
			return decoder.Decode(&target.Reference)
		case "representation":
			return decoder.Decode(&target.Representation)
		default:
			return errors.New("unknown activity navigation target field")
		}
	})
}

func decodeSavedControlIntent(decoder *json.Decoder, intent *resourcev2.ResourceActionIntent, legacy bool) error {
	return decodeActivityObject(decoder, "activity action intent", func(key string) error {
		switch key {
		case "pluginID":
			return decoder.Decode(&intent.PluginID)
		case "request":
			if legacy {
				return decodeLegacyActionRequest(decoder, &intent.Request)
			}
			// The SDK decoder checks the current request's exact fields and descriptor.
			return decoder.Decode(&intent.Request)
		default:
			return errors.New("unknown activity action intent field")
		}
	})
}

func decodeLegacyActionRequest(decoder *json.Decoder, request *resourcev2.ActionRequest) error {
	return decodeActivityObject(decoder, "legacy action request", func(key string) error {
		switch key {
		case "route":
			return decoder.Decode(&request.Route)
		case "reference":
			return decoder.Decode(&request.Reference)
		case "typeTarget":
			return decoder.Decode(&request.TypeTarget)
		case "action":
			return decoder.Decode(&request.Action)
		case "input":
			return decoder.Decode(&request.Input)
		case "operationId":
			return decoder.Decode(&request.OperationID)
		case "expectedDescriptor":
			return decoder.Decode(new(discardedLegacyDescriptor))
		default:
			return errors.New("unknown legacy action request field")
		}
	})
}

// A legacy advertisement has no trustworthy effect. Check the outer shape
// without interpreting its schema or retaining its bytes.
type discardedLegacyDescriptor struct{}

func (*discardedLegacyDescriptor) UnmarshalJSON(data []byte) error {
	if data[0] != '{' {
		return errors.New("invalid legacy action descriptor object")
	}
	return nil
}

func activityJSONDecoder(data []byte) *json.Decoder {
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	return decoder
}
