package models

import (
	"strings"
	"testing"
)

const commitStatusPayload = `{"id":41,"repository":{"id":12,"full_name":"owner/repo"},"sha":"ABCDEF0123456789012345678901234567890123","context":"ci/quality","state":"pending","created_at":"2026-12-11T12:00:00Z","description":null,"target_url":null,"sender":null}`

func TestDecodeCommitStatusEvent(t *testing.T) {
	event, err := DecodeCommitStatusEvent([]byte(commitStatusPayload))
	if err != nil {
		t.Fatal(err)
	}
	if event.ID != 41 || event.SHA != strings.ToLower(event.SHA) ||
		event.Context != "ci/quality" || event.State != "pending" || event.Sender != nil {
		t.Fatalf("unexpected event: %+v", event)
	}
	for _, payload := range []string{
		"{",
		strings.Replace(commitStatusPayload, `"id":41`, `"id":0`, 1),
		strings.Replace(commitStatusPayload, `"ci/quality"`, `""`, 1),
		strings.Replace(commitStatusPayload, `"2026-12-11T12:00:00Z"`, "null", 1),
		strings.Replace(commitStatusPayload, `"ABCDEF0123456789012345678901234567890123"`, `"bad"`, 1),
	} {
		if _, err := DecodeCommitStatusEvent([]byte(payload)); err == nil {
			t.Fatalf("accepted invalid payload: %s", payload)
		}
	}
}
