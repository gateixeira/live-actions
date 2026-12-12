package models

import "time"

// CheckRunState describes the best available webhook evidence for a check.
// It is not a live query of the provider. LastReceivedAt is a receipt time,
// not a provider heartbeat; OrderingUncertain flags competing observations
// whose lifecycle order cannot be established from native timestamps.
type CheckRunState struct {
	FirstObservationID int64               `json:"first_observation_id"`
	Observation        CheckRunObservation `json:"observation"`
	LastReceivedAt     time.Time           `json:"last_received_at"`
	OrderingUncertain  bool                `json:"ordering_uncertain"`
}

// CheckRunFilter filters representative observations by stable repository
// and app IDs and native status. AppID -1 selects unidentified apps;
// zero selects all apps. BeforeID is an exclusive first-observation cursor.
type CheckRunFilter struct {
	RepositoryID         int64
	AppID                int64
	Status               string
	BeforeID             int64
	Limit                int
	ExcludeNativeActions bool
}

// CheckRunOption is a stable filter identity and its last observed display label.
type CheckRunOption struct {
	ID    int64  `json:"id"`
	Label string `json:"label"`
}

// CheckRunOptions contains bounded discovery results from retained observations.
type CheckRunOptions struct {
	Repositories []CheckRunOption `json:"repositories"`
	Providers    []CheckRunOption `json:"providers"`
	Truncated    bool             `json:"truncated"`
}
