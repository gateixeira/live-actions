package models

import (
	"strings"
	"testing"
	"time"
)

const checkPayload = `{
	"action":"created",
	"repository":{"id":12,"full_name":"owner/repo"},
	"check_run":{
		"id":41,"name":"Quality Gate",
		"head_sha":"0123456789012345678901234567890123456789",
		"status":"queued","conclusion":null,
		"started_at":null,"completed_at":null,
		"app":null,"pull_requests":[]
	}
}`

func TestDecodeCheckRunEventPreservesUnknownMetadata(t *testing.T) {
	event, err := DecodeCheckRunEvent([]byte(checkPayload))
	if err != nil {
		t.Fatal(err)
	}
	if event.Repository.ID != 12 || event.Repository.FullName != "owner/repo" ||
		event.CheckRun.ID != 41 || event.CheckRun.Status != "queued" {
		t.Fatalf("unexpected observation: %+v", event)
	}
	if event.CheckRun.App != nil || event.CheckRun.StartedAt != nil ||
		event.CheckRun.CompletedAt != nil || event.CheckRun.Conclusion != "" ||
		len(event.CheckRun.PullRequests) != 0 {
		t.Fatalf("missing metadata must not be inferred: %+v", event.CheckRun)
	}
}

func TestDecodeCheckRunEventCompleted(t *testing.T) {
	payload := `{
		"action":"completed",
		"repository":{"id":12,"full_name":"owner/repo"},
		"check_run":{
			"id":42,"name":"Quality Gate",
			"head_sha":"0123456789012345678901234567890123456789",
			"status":"completed","conclusion":"neutral",
			"started_at":"2026-12-11T12:00:00Z",
			"completed_at":"2026-12-11T12:01:00Z",
			"details_url":"https://example.org/checks/42",
			"html_url":"https://github.com/owner/repo/runs/42",
			"app":{"id":99,"slug":"quality-app","name":"Quality App","owner":{"login":"example"}},
			"pull_requests":[{"number":7,"base":{"repo":{"id":12,"full_name":"owner/repo"}}}]
		}
	}`
	event, err := DecodeCheckRunEvent([]byte(payload))
	if err != nil {
		t.Fatal(err)
	}
	run := event.CheckRun
	if run.ID != 42 || run.Status != "completed" || run.Conclusion != "neutral" ||
		run.App == nil || run.App.ID != 99 || run.App.Owner == nil ||
		run.App.Owner.Login != "example" || run.App.Slug != "quality-app" ||
		len(run.PullRequests) != 1 || run.PullRequests[0].Number != 7 ||
		run.PullRequests[0].Base.Repo.ID != 12 ||
		run.DetailsURL != "https://example.org/checks/42" ||
		run.HTMLURL != "https://github.com/owner/repo/runs/42" {
		t.Fatalf("unexpected completed observation: %+v", run)
	}
	if run.StartedAt == nil || run.CompletedAt == nil ||
		run.CompletedAt.Sub(*run.StartedAt) != time.Minute {
		t.Fatalf("unexpected timestamps: %+v", run)
	}
}

func TestDecodeCheckRunEventPreservesNativeValues(t *testing.T) {
	for _, tc := range []struct {
		name       string
		status     string
		conclusion string
	}{
		{"in progress", "in_progress", ""},
		{"future status", "future_status", ""},
		{"new conclusion", "completed", "future_conclusion"},
		{"completed on creation", "completed", "skipped"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			payload := strings.Replace(checkPayload, `"status":"queued"`, `"status":"`+tc.status+`"`, 1)
			payload = strings.Replace(payload, `"conclusion":null`, `"conclusion":"`+tc.conclusion+`"`, 1)
			event, err := DecodeCheckRunEvent([]byte(payload))
			if err != nil {
				t.Fatal(err)
			}
			if event.CheckRun.Status != tc.status || event.CheckRun.Conclusion != tc.conclusion {
				t.Fatalf("native values lost: %+v", event.CheckRun)
			}
		})
	}
}

func TestDecodeCheckRunEventRejectsInvalidPayload(t *testing.T) {
	for _, tc := range []struct {
		name    string
		payload string
	}{
		{"malformed", "{"},
		{"missing check", `{"action":"created","repository":{"id":12,"full_name":"owner/repo"}}`},
		{"unsupported action", strings.Replace(checkPayload, `"created"`, `"rerequested"`, 1)},
		{"repository ID", strings.Replace(checkPayload, `"id":12`, `"id":0`, 1)},
		{"repository name", strings.Replace(checkPayload, `"owner/repo"`, `""`, 1)},
		{"check ID", strings.Replace(checkPayload, `"id":41`, `"id":0`, 1)},
		{"check name", strings.Replace(checkPayload, `"Quality Gate"`, `""`, 1)},
		{"head SHA length", strings.Replace(checkPayload, `0123456789012345678901234567890123456789`, `abc`, 1)},
		{"head SHA encoding", strings.Replace(checkPayload, `0123456789012345678901234567890123456789`, `z123456789012345678901234567890123456789`, 1)},
		{"missing status", strings.Replace(checkPayload, `"queued"`, `""`, 1)},
		{"completed mismatch", strings.Replace(checkPayload, `"action":"created"`, `"action":"completed"`, 1)},
		{"invalid timestamp", strings.Replace(checkPayload, `"started_at":null`, `"started_at":"invalid"`, 1)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := DecodeCheckRunEvent([]byte(tc.payload)); err == nil {
				t.Fatal("expected invalid payload to be rejected")
			}
		})
	}
}
