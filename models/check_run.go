package models

import (
	"encoding/hex"
	"encoding/json"
	"fmt"
	"strings"
	"time"
)

// CheckRunEvent is the repository/organization check_run webhook payload.
// It deliberately keeps native check values independent of JobStatus.
type CheckRunEvent struct {
	Action     string          `json:"action"`
	Repository CheckRepository `json:"repository"`
	CheckRun   CheckRun        `json:"check_run"`
}

// CheckRepository identifies the repository that owns the check run.
type CheckRepository struct {
	ID       int64  `json:"id"`
	FullName string `json:"full_name"`
}

// CheckApp identifies a GitHub App without relying on a provider name.
type CheckApp struct {
	ID    int64  `json:"id"`
	Slug  string `json:"slug"`
	Name  string `json:"name"`
	Owner *struct {
		Login string `json:"login"`
	} `json:"owner"`
}

// CheckPullRequest retains the optional association and base repository identity.
type CheckPullRequest struct {
	Number int64 `json:"number"`
	Base   struct {
		Repo CheckRepository `json:"repo"`
	} `json:"base"`
}

// CheckRun is a provider-neutral observation of a GitHub check. A missing
// timestamp or PR association remains unknown rather than inferred.
type CheckRun struct {
	ID           int64              `json:"id"`
	Name         string             `json:"name"`
	HeadSHA      string             `json:"head_sha"`
	Status       string             `json:"status"`
	Conclusion   string             `json:"conclusion"`
	DetailsURL   string             `json:"details_url"`
	HTMLURL      string             `json:"html_url"`
	StartedAt    *time.Time         `json:"started_at"`
	CompletedAt  *time.Time         `json:"completed_at"`
	App          *CheckApp          `json:"app"`
	PullRequests []CheckPullRequest `json:"pull_requests"`
}

// DecodeCheckRunEvent validates the identity and required fields of created
// and completed observations. Unknown native statuses and conclusions remain
// intact. It neither assigns a lifecycle priority nor infers a timestamp.
// Callers should ignore unsupported webhook actions before persistence.
func DecodeCheckRunEvent(data []byte) (CheckRunEvent, error) {
	var event CheckRunEvent
	if err := json.Unmarshal(data, &event); err != nil {
		return CheckRunEvent{}, fmt.Errorf("invalid check_run payload: %w", err)
	}
	if event.Action != "created" && event.Action != "completed" {
		return CheckRunEvent{}, fmt.Errorf("unsupported check_run action")
	}
	if event.Repository.ID <= 0 || strings.TrimSpace(event.Repository.FullName) == "" ||
		event.CheckRun.ID <= 0 || strings.TrimSpace(event.CheckRun.Name) == "" ||
		strings.TrimSpace(event.CheckRun.Status) == "" {
		return CheckRunEvent{}, fmt.Errorf("check_run payload missing required identity or status")
	}
	if len(event.CheckRun.HeadSHA) != 40 {
		return CheckRunEvent{}, fmt.Errorf("invalid check_run head SHA")
	}
	if _, err := hex.DecodeString(event.CheckRun.HeadSHA); err != nil {
		return CheckRunEvent{}, fmt.Errorf("invalid check_run head SHA: %w", err)
	}
	if event.Action == "completed" && event.CheckRun.Status != "completed" {
		return CheckRunEvent{}, fmt.Errorf("completed check_run action has nonterminal status")
	}
	return event, nil
}
