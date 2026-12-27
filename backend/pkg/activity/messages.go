package activity

import (
	"cmp"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"math"
	"slices"
	"time"

	sdk "github.com/omniviewdev/plugin-sdk/pkg/activity"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

const (
	messagesPerSecond = 5
	messagesPerMinute = 20
	// repeatWindow is how long after it was told last the same text is the same message.
	repeatWindow = time.Minute
	// maxReadMarks is the most records that one call marks read.
	maxReadMarks = 1000

	severityWarning = "warning"
	severityError   = "error"
)

func isWorse(severity, than string) bool {
	return severity == severityError && than != severityError || severity == severityWarning && than != severityError && than != severityWarning
}

// messageRate is what one producer told lately. It is held in memory only.
type messageRate struct {
	told []time.Time
	// rest is the message that stands for the ones above the rate, and kept how many they are.
	rest string
	kept int
}

// admits says whether one more message is within the rate, and counts it when it is.
func (r *messageRate) admits(at time.Time) bool {
	r.told = slices.DeleteFunc(r.told, func(told time.Time) bool { return at.Sub(told) >= time.Minute })
	inSecond := 0
	for _, told := range r.told {
		if at.Sub(told) < time.Second {
			inSecond++
		}
	}
	if len(r.told) >= messagesPerMinute || inSecond >= messagesPerSecond {
		return false
	}
	r.told = append(r.told, at)
	return true
}

func (s *Service) publishMessage(owner string, spec sdk.Spec) (sdk.Record, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	// Its differences are of the clock that never goes back. The time of the day is only shown.
	at := time.Now()
	page, spec, err := pageOf(owner, spec)
	if err != nil {
		return sdk.Record{}, err
	}
	r, err := s.specLocked(owner, spec, at.UTC().Format(time.RFC3339Nano))
	if err != nil {
		return r, err
	}
	r.Kind = kindMessage
	// The text as it came: what is taken out of it may be all that tells two apart.
	text, err := json.Marshal([]any{source(owner), page, r.Severity, r.Source, r.ParentID, spec.Presentation})
	if err != nil {
		return sdk.Record{}, err
	}
	key := sha256.Sum256(text)
	maps.DeleteFunc(s.told, func(_ [sha256.Size]byte, told toldMessage) bool { return at.Sub(told.at) > repeatWindow })
	if told, ok := s.told[key]; ok {
		if v, held := s.state.Records[told.id]; held {
			s.told[key] = toldMessage{id: told.id, at: at}
			s.repeats[told.id] = repeated{count: max(s.repeats[told.id].count, 1) + 1, at: r.CreatedAt}
			v.Owner, v.Record.Presentation = owner, r.Presentation
			// The host tells an error again where the person asked again for what did not happen: it is unread again, and known at once.
			anew := owner == hostOwner && r.Severity == severityError
			if anew {
				v.Record.Visibility.Read, v.Record.Visibility.ToastDismissed = false, false
				delete(s.runNotices, told.id) // One window tells of it again.
			}
			return s.commitMessageLocked(v, anew)
		}
	}
	rate := s.messageRateLocked(owner, at)
	if !rate.admits(at) {
		return s.countAboveRateLocked(owner, page, &r, rate, at)
	}
	v := storedRecord{Record: r, Owner: owner, Actor: nil, Origin: nil, PreImage: nil, NativeAction: nil}
	if err = s.fitUnitsLocked(openUnitWeight, &v); err != nil {
		return sdk.Record{}, err
	}
	s.holdPageLocked(r.ID, page)
	r, err = s.commitMessageLocked(v, r.Severity == severityError)
	if err != nil {
		s.dropPageLocked(v.Record.ID)
	} else {
		s.told[key] = toldMessage{id: r.ID, at: at}
	}
	return r, err
}

// Tell publishes a message of the host's own to the person, as an error: it is shown at once. It is signed by the app, where a page's message is signed by its plugin.
func (s *Service) Tell(said resourcev2.ActivityPresentation) error {
	_, err := s.publishMessage(hostOwner, sdk.Spec{Presentation: said, Source: nil, Severity: severityError, ParentID: ""})
	return err
}

// repeated is how often a message was told, and when it was told last.
type repeated struct {
	count int
	at    string
}

// toldMessage is a message that was told lately, and when.
type toldMessage struct {
	id string
	at time.Time
}

// messageRateLocked is the rate of the source of owner. The ones that told nothing for a minute are forgotten.
func (s *Service) messageRateLocked(owner string, at time.Time) *messageRate {
	maps.DeleteFunc(s.messageRates, func(_ string, rate *messageRate) bool { return at.Sub(rate.told[len(rate.told)-1]) >= time.Minute })
	name := source(owner)
	rate := s.messageRates[name]
	if rate == nil {
		rate = &messageRate{told: []time.Time{}, rest: "", kept: 0}
		if s.messageRates == nil {
			s.messageRates = map[string]*messageRate{}
		}
		s.messageRates[name] = rate
	}
	return rate
}

// countAboveRateLocked counts a message above the rate in the one that stands for all of them, which has the worst severity of them.
func (s *Service) countAboveRateLocked(owner, page string, r *sdk.Record, rate *messageRate, at time.Time) (sdk.Record, error) {
	rest, ok := s.state.Records[rate.rest]
	if !ok {
		rate.kept = 0
		rest = storedRecord{Record: *r, Owner: owner, Actor: nil, Origin: nil, PreImage: nil, NativeAction: nil}
		rest.Record.Source = sdk.Source{PluginID: r.Source.PluginID, ConnectionID: "", Resource: nil}
		rest.Record.ParentID = ""
	}
	rate.kept++
	worst := rest.Record.Presentation.Details
	worse := !ok || isWorse(r.Severity, rest.Record.Severity)
	if worse {
		rest.Record.Severity, worst = r.Severity, r.Presentation.Title
	}
	// An error that came after the row was seen was seen by nobody.
	isNews := r.Severity == severityError && (worse || rest.Record.Visibility.Read || rest.Record.Visibility.ToastDismissed)
	if isNews {
		rest.Record.Visibility.Read, rest.Record.Visibility.ToastDismissed, worst = false, false, r.Presentation.Title
	}
	words := "%d were not kept."
	if rate.kept == 1 {
		words = "%d was not kept."
	}
	rest.Record.Presentation = resourcev2.ActivityPresentation{
		Title: "Too many messages", Message: fmt.Sprintf(words, rate.kept), Details: worst, Progress: nil, Metrics: nil, Actions: nil, Run: nil,
	}
	record, err := s.commitMessageLocked(rest, isNews)
	if err != nil {
		rate.kept--
		return record, err
	}
	rate.rest = record.ID
	if !ok {
		s.holdPageLocked(record.ID, page)
	} else if s.pages[record.ID] != page {
		s.dropPageLocked(record.ID) // It stands for the pages of more than one.
	}
	s.repeats[record.ID] = repeated{count: 0, at: r.CreatedAt}
	// The rate goes on while more comes than it lets through.
	rate.told[len(rate.told)-1] = at
	return record, nil
}

// commitMessageLocked writes a message at once, or with the next checkpoint.
func (s *Service) commitMessageLocked(v storedRecord, atOnce bool) (sdk.Record, error) {
	// A first file is written first: the next host reads there above which revision it has to start.
	if atOnce || s.writtenRevision == 0 {
		return s.commitLocked(v)
	}
	r, err := s.commitWaitingLocked(v)
	if err != nil {
		return sdk.Record{}, err
	}
	return cloneRecord(r), nil
}

var errTooManyReadMarks = errors.New("too many activities to mark read")

// markRead keeps that records were read, with one write. The ones that are gone or were read already are passed over.
func (s *Service) markRead(ids []string) error {
	if len(ids) > maxReadMarks {
		return errTooManyReadMarks
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	ids = slices.Compact(slices.SortedFunc(slices.Values(ids), cmp.Compare[string]))
	at, revision := time.Now().UTC(), s.state.Revision
	marked := make([]*storedRecord, 0, len(ids))
	for _, id := range ids {
		v, ok := s.state.Records[id]
		if !ok || v.Record.Visibility.Read {
			continue
		}
		v.Record.Visibility.Read = true
		if revision == math.MaxUint64 {
			return errActivityRevisionExhausted
		}
		if s.prepareCommitLocked(&v, revision+1, at) != nil {
			continue // The others are read all the same.
		}
		revision++
		marked = append(marked, &v)
	}
	if len(marked) == 0 {
		return nil
	}
	return s.commitPreparedLocked("", marked...)
}
