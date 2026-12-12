package models

import "time"

// CheckRunObservation is a stored webhook observation. ID is a local
// pagination cursor, not a GitHub execution ID or lifecycle sequence.
type CheckRunObservation struct {
	ID         int64         `json:"id"`
	DeliveryID string        `json:"delivery_id"`
	ReceivedAt time.Time     `json:"received_at"`
	Event      CheckRunEvent `json:"event"`
}
