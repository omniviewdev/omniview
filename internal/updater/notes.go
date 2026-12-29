package updater

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"
)

// notesSchema is what a payload of release notes says it is, so that no other signed payload is taken for one.
const notesSchema = "omniview-release-notes/v1"

const notesTimeout = 15 * time.Second

type notesPayload struct {
	Schema  string `json:"schema"`
	Product string `json:"product"`
	Channel string `json:"channel"`
	// Releases stays raw: the page draws what it knows of each document and leaves out the rest.
	Releases json.RawMessage `json:"releases"`
}

// Notes returns the documents of the newest releases of the active channel as a JSON array. They are signed as an update is, in an envelope of their own: an update never
// waits for its notes, and corrected notes need no new release. An update without notes is offered all the same.
func (p *Provider) Notes(ctx context.Context) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, notesTimeout)
	defer cancel()
	target := p.activeTarget()
	resp, err := p.get(ctx, p.base+"/notes/"+target+".json")
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	payload, err := p.open(resp.Body)
	if err != nil {
		return "", err
	}
	var notes notesPayload
	if err = json.Unmarshal(payload, &notes); err != nil {
		return "", fmt.Errorf("invalid release notes: %w", err)
	}
	if notes.Schema != notesSchema || notes.Product != product || notes.Channel != target {
		return "", errors.New("invalid release notes identity")
	}
	if len(notes.Releases) == 0 || notes.Releases[0] != '[' {
		return "", errors.New("invalid release notes: no list of releases")
	}
	return string(notes.Releases), nil
}
