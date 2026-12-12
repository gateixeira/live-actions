package models

import (
	"encoding/hex"
	"encoding/json"
	"fmt"
	"strings"
	"time"
	"unicode/utf8"
)

// CommitStatusEvent is a typed GitHub status webhook. Context is a
// status stream name, not proof of the provider's identity.
type CommitStatusEvent struct {
	ID          int64           `json:"id"`
	Repository  CheckRepository `json:"repository"`
	SHA         string          `json:"sha"`
	Context     string          `json:"context"`
	State       string          `json:"state"`
	Description string          `json:"description"`
	TargetURL   string          `json:"target_url"`
	CreatedAt   time.Time       `json:"created_at"`
	UpdatedAt   *time.Time      `json:"updated_at"`
	Sender      *StatusSender   `json:"sender"`
}

// StatusSender identifies the observed event actor, not necessarily an app.
type StatusSender struct {
	ID    int64  `json:"id"`
	Login string `json:"login"`
}

// DecodeCommitStatusEvent validates identity and native creation time.
// Unknown state values remain intact for forward compatibility.
func DecodeCommitStatusEvent(data []byte) (CommitStatusEvent, error) {
	var event CommitStatusEvent
	if err := json.Unmarshal(data, &event); err != nil {
		return CommitStatusEvent{}, fmt.Errorf("invalid status payload: %w", err)
	}
	if event.ID <= 0 || event.Repository.ID <= 0 || strings.TrimSpace(event.Repository.FullName) == "" ||
		strings.TrimSpace(event.Context) == "" || strings.TrimSpace(event.State) == "" ||
		event.CreatedAt.IsZero() {
		return CommitStatusEvent{}, fmt.Errorf("status payload missing required identity, state or creation time")
	}
	if len(event.SHA) != 40 {
		return CommitStatusEvent{}, fmt.Errorf("invalid status commit SHA")
	}
	if _, err := hex.DecodeString(event.SHA); err != nil {
		return CommitStatusEvent{}, fmt.Errorf("invalid status commit SHA: %w", err)
	}
	event.SHA = strings.ToLower(event.SHA)
	return event, nil
}

// CommitStatusState represents the latest observed publication for a stream.
// FirstObservationID is a local cursor, not a provider execution sequence.
type CommitStatusState struct {
	FirstObservationID int64             `json:"first_observation_id"`
	LastReceivedAt     time.Time         `json:"last_received_at"`
	Event              CommitStatusEvent `json:"event"`
}

// CommitStatusFilter applies after latest-publication selection.
type CommitStatusFilter struct {
	RepositoryID int64
	Context      string
	State        string
	BeforeID     int64
	Limit        int
}

// CommitStatusContextFilterLimit bounds the exact-context query in Unicode
// code points, not UTF-8 bytes. The filter does not normalize whitespace.
const CommitStatusContextFilterLimit = 512

func ValidCommitStatusContextFilter(value string) bool {
	return len(value) <= CommitStatusContextFilterLimit*utf8.UTFMax &&
		utf8.ValidString(value) && utf8.RuneCountInString(value) <= CommitStatusContextFilterLimit
}
