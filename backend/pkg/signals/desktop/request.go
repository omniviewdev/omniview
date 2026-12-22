package desktop

import (
	"bytes"
	"encoding/json"
	"errors"
	"time"

	"github.com/omniviewdev/omniview/backend/pkg/apperror"
	hub "github.com/omniviewdev/omniview/backend/pkg/signals"
	"github.com/omniviewdev/omniview/backend/pkg/transportjson"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
	"github.com/omniviewdev/plugin-sdk/pkg/signals"
)

// maxRequestBytes bounds the JSON text of a request. It is checked before anything of the text is decoded.
const maxRequestBytes = 4 << 20

type catalogRequest struct {
	Subject subjectRequest `json:"subject"`
}

type queryRequest struct {
	Subjects subjectList   `json:"subjects"`
	Signals  signalList    `json:"signals"`
	Window   windowRequest `json:"window"`
}

type readRequest struct {
	Subjects subjectList   `json:"subjects"`
	Signals  signalList    `json:"signals"`
	Window   windowRequest `json:"window"`
	MaxRows  int           `json:"maxRows"`
	Cursor   string        `json:"cursor"`
	Mode     hub.ReadMode  `json:"mode"`
}

// subjectRequest is a subject as a frame's subject table writes it, without the number and the address key.
type subjectRequest struct {
	PluginID string `json:"pluginId"`
	resourcev2.Subject
}

type windowRequest struct {
	Current *currentRequest `json:"current"`
	Range   *rangeRequest   `json:"range"`
	Rows    *rowsRequest    `json:"rows"`
}

// currentRequest, rangeRequest and rowsRequest hold microseconds, as the times of a frame do.
type currentRequest struct {
	At           int64 `json:"at"`
	MaxSampleAge int64 `json:"maxSampleAge"`
}

type rangeRequest struct {
	From int64 `json:"from"`
	To   int64 `json:"to"`
	Step int64 `json:"step"`
}

type rowsRequest struct {
	Since int64         `json:"since"`
	Until int64         `json:"until"`
	Limit int           `json:"limit"`
	Order signals.Order `json:"order"`
}

// subjectList and signalList refuse the element after their cap before they decode it, so a request cannot make the
// host allocate a list longer than the hub would read.
type (
	subjectList []subjectRequest
	signalList  []string
)

func (l *subjectList) UnmarshalJSON(data []byte) error {
	return decodeCapped(data, signals.MaxSubjects, (*[]subjectRequest)(l))
}

func (l *signalList) UnmarshalJSON(data []byte) error {
	return decodeCapped(data, signals.MaxSignals, (*[]string)(l))
}

func decodeCapped[T any](data []byte, limit int, out *[]T) error {
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	opening, err := decoder.Token()
	if err != nil {
		return err
	}
	// A member written twice under two spellings replaces the list, as it does for any other member, and never joins
	// two lists into one.
	*out = nil
	if opening == nil {
		return nil
	}
	if opening != json.Delim('[') {
		return resourcev2.NewError("INVALID_REQUEST", "A list is required.")
	}
	for decoder.More() {
		if len(*out) == limit {
			return resourcev2.NewError("RESOURCE_LIMIT", "The list is over its limit.")
		}
		var element T
		if err = decoder.Decode(&element); err != nil {
			return err
		}
		*out = append(*out, element)
	}
	return nil
}

// decode reads one request strictly. Its error carries the host's words only: nothing of the request is repeated.
func decode(encoded string, out any) error {
	if len(encoded) > maxRequestBytes {
		return classError(hub.ClassTooLarge)
	}
	err := transportjson.Decode(encoded, out)
	if err == nil {
		return nil
	}
	var refused *apperror.AppError
	if errors.As(err, &refused) && refused.Code == "RESOURCE_LIMIT" {
		return classError(hub.ClassTooLarge)
	}
	return classError(hub.ClassInvalid)
}

func (s subjectRequest) query() signals.QuerySubject {
	return signals.QuerySubject{PluginID: s.PluginID, Subject: s.Subject}
}

// valid checks what an admission is asked with, so that nothing over a bound of the hub reaches the resource controller.
func (s subjectRequest) valid() error {
	if len(s.PluginID) > signals.MaxIDBytes || len(s.Route.Connection) > signals.MaxIDBytes {
		return classError(hub.ClassTooLarge)
	}
	if s.PluginID == "" || resourcev2.ValidateSubject(s.Subject) != nil {
		return classError(hub.ClassInvalid)
	}
	return nil
}

// query is the hub's request for the admitted subjects, the signal ids and the window.
func (w windowRequest) query(subjects []signals.QuerySubject, ids []string) (hub.QueryRequest, error) {
	window, err := w.sdk()
	return hub.QueryRequest{Subjects: subjects, Signals: ids, Window: window}, err
}

func (w windowRequest) sdk() (signals.ReadWindow, error) {
	var out signals.ReadWindow
	if current := w.Current; current != nil {
		// Checked before the conversion, which would wrap a large number into one the hub accepts.
		if current.MaxSampleAge < 0 || current.MaxSampleAge > signals.MaxInterval.Microseconds() {
			return out, classError(hub.ClassInvalid)
		}
		out.Current = &signals.CurrentRead{At: current.At, MaxSampleAge: time.Duration(current.MaxSampleAge) * time.Microsecond}
	}
	if span := w.Range; span != nil {
		out.Range = &signals.Window{From: span.From, To: span.To, Step: span.Step}
	}
	if rows := w.Rows; rows != nil {
		out.Rows = &signals.RowsRead{Since: rows.Since, Until: rows.Until, Limit: rows.Limit, Cursor: "", Order: rows.Order}
	}
	return out, nil
}
