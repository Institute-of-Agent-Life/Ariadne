// Package notes stores immutable node-note versions under dispatch.lock.
package notes

import "github.com/Institute-of-Agent-Life/Ariadne/internal/refs"

type Key struct {
	Study  refs.Study `json:"study"`
	Branch string     `json:"branch"`
	Node   string     `json:"node"`
}
type Note struct {
	Text              string `json:"text"`
	RequestID         string `json:"request_id"`
	DecisionRequestID string `json:"decision_request_id"`
}
type Write struct {
	Key
	BaseVersion int `json:"base_version"`
	Note
}
type Version struct {
	Note
	Version int    `json:"version"`
	SHA256  string `json:"sha256"`
}
type Conflict struct {
	Latest *Version `json:"latest"`
}
