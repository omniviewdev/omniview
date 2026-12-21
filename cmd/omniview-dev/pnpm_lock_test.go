package main

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"
)

func TestCanonicalLockRequiresExplicitPreviewApproval(t *testing.T) {
	for _, args := range [][]string{{}, {"--consumer", "host", "--apply="}, {"--consumer", "host", "--apply", "not-an-approval"}} {
		var out, diagnostics bytes.Buffer
		code := run(append([]string{"workspace", "pnpm-lock", "--json"}, args...), &out, &diagnostics)
		var response struct {
			Error struct {
				Code    string `json:"code"`
				Message string `json:"message"`
			} `json:"error"`
		}
		if code != 2 || json.Unmarshal(out.Bytes(), &response) != nil || response.Error.Code != "usage" || strings.Contains(out.String(), "not-an-approval") || diagnostics.Len() != 0 {
			t.Fatalf("unexpected lock approval failure: exit=%d out=%s diagnostics=%s", code, &out, &diagnostics)
		}
		if len(args) == 0 && !strings.Contains(response.Error.Message, "--consumer") || len(args) != 0 && !strings.Contains(response.Error.Message, "--apply") {
			t.Fatalf("missing correction: %q", response.Error.Message)
		}
	}
}
