// Package session journals researcher activity and restores its historical target.
package session

import (
	"encoding/json"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/lineage"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/refs"
)

type Object struct {
	Kind    string `json:"kind"`
	ID      string `json:"id"`
	Version string `json:"version"`
}
type Place struct {
	Branch    string          `json:"branch"`
	Run       string          `json:"run"`
	RunSHA256 string          `json:"run_sha256"`
	Map       string          `json:"map"`
	Object    Object          `json:"object"`
	Context   lineage.Context `json:"context"`
}
type Viewport struct {
	Map  string  `json:"map"`
	X    float64 `json:"x"`
	Y    float64 `json:"y"`
	Zoom float64 `json:"zoom"`
}
type Discussion struct {
	TaskID    string  `json:"task_id"`
	MessageID *string `json:"message_id"`
	Start     int     `json:"start"`
	End       int     `json:"end"`
}
type Position struct {
	Place      Place                      `json:"place"`
	Viewport   Viewport                   `json:"viewport"`
	Filters    map[string]json.RawMessage `json:"filters"`
	Breakpoint *string                    `json:"breakpoint"`
	Version    int                        `json:"version"`
	Discussion *Discussion                `json:"discussion"`
}
type Condition struct {
	Kind   string `json:"kind"`
	TodoID string `json:"todo_id,omitempty"`
}
type Class string

const (
	Research Class = "research"
	Browse   Class = "browse"
)

type Classes map[string]Class
type Event struct {
	Seq       int64  `json:"seq"`
	At        string `json:"at"`
	Actor     string `json:"actor"`
	Type      string `json:"type"`
	RequestID string `json:"request_id"`
	// Study is written by the store. A place has only the id, which a real study
	// and a synthetic one can share.
	Study       refs.Study `json:"study,omitzero"`
	Pos         *Position  `json:"pos,omitempty"`
	Surface     string     `json:"surface,omitempty"`
	Place       *Place     `json:"place,omitempty"`
	Ref         string     `json:"ref,omitempty"`
	To          string     `json:"to,omitempty"`
	EventsSeq   *int64     `json:"events_seq,omitempty"`
	MarkID      string     `json:"mark_id,omitempty"`
	Condition   *Condition `json:"condition,omitempty"`
	MarkBase    *int64     `json:"mark_base,omitempty"`
	TodoID      string     `json:"todo_id,omitempty"`
	Title       string     `json:"title,omitempty"`
	Breakpoint  string     `json:"breakpoint,omitempty"`
	Classes     Classes    `json:"classes,omitempty"`
	ClassesBase *int64     `json:"classes_base,omitempty"`
	Shown       *Shown     `json:"shown,omitempty"`
}

type MarkStatus string

const (
	Active    MarkStatus = "active"
	Replaced  MarkStatus = "replaced"
	Cancelled MarkStatus = "cancelled"
	Released  MarkStatus = "released"
)

type Mark struct {
	ID        string     `json:"id"`
	State     MarkStatus `json:"state"`
	Pos       Position   `json:"pos"`
	Seq       int64      `json:"seq"` // Original mark_set.
	Condition Condition  `json:"condition"`
}
type Todo struct {
	ID         string `json:"todo_id"`
	Title      string `json:"title"`
	Breakpoint string `json:"breakpoint"`
	DoneSeq    int64  `json:"done_seq"`
}
type State struct {
	Mark               *Mark            `json:"mark"`
	MarkVersion        int64            `json:"mark_version"`
	Prior              []Mark           `json:"prior"`
	Todos              map[string]Todo  `json:"todos"`
	Classes            Classes          `json:"classes"`
	ClassesVersion     int64            `json:"classes_version"`
	LastEdit           *Event           `json:"last_edit"`
	LastDiscussion     *Event           `json:"last_discussion"`
	LastView           *Event           `json:"last_view"`
	LastLeave          *Event           `json:"last_leave"`
	LastResearchTarget *Event           `json:"last_research_target"`
	Cursors            map[string]Event `json:"cursors"`
}
type Target struct {
	Rule string    `json:"rule"`
	Seq  int64     `json:"seq"`
	Pos  *Position `json:"pos"`
}

type Piece struct {
	Run    string `json:"run"`
	Record string `json:"record"`
	Start  int    `json:"start"`
	End    int    `json:"end"`
}
type Selection struct {
	ID     string  `json:"id,omitempty"`
	SHA256 string  `json:"sha256,omitempty"`
	Pieces []Piece `json:"pieces,omitempty"`
}
type Focus struct {
	Field     string `json:"field"`
	Start     int    `json:"start"`
	End       int    `json:"end"`
	Direction string `json:"direction"`
}
type Editor struct {
	Surface string                     `json:"surface"`
	Target  json.RawMessage            `json:"target"`
	Fields  map[string]json.RawMessage `json:"fields"`
	Focus   Focus                      `json:"focus"`
}
type Anchor struct {
	Run          string `json:"run"`
	RunSHA256    string `json:"run_sha256"`
	Record       string `json:"record"`
	RecordSHA256 string `json:"record_sha256"`
	Start        int    `json:"start"`
	End          int    `json:"end"`
	Caret        int    `json:"caret"`
	Text         string `json:"text"`
	Before       string `json:"before"`
	After        string `json:"after"`
}
type Relink struct {
	Version int    `json:"version"`
	By      string `json:"by"`
	At      string `json:"at"`
}
type Breakpoint struct {
	Kind      string     `json:"kind"`
	Place     Place      `json:"place"`
	Viewport  Viewport   `json:"viewport"`
	Selection *Selection `json:"selection"`
	Editor    Editor     `json:"editor"`
	Anchors   []Anchor   `json:"anchors"`
	EventsSeq int64      `json:"events_seq"`
	Relinks   *Relink    `json:"relinks,omitempty"`
}
type Write struct {
	BPID        string `json:"bp_id"`
	RequestID   string `json:"request_id"`
	BaseVersion int    `json:"base_version"`
	Breakpoint
	Event *Event `json:"event,omitempty"`
}
type Version struct {
	BPID      string     `json:"bp_id"`
	RequestID string     `json:"request_id"`
	Study     refs.Study `json:"study"`
	Version   int        `json:"version"`
	SHA256    string     `json:"sha256"`
	Breakpoint
	EventSHA256 string `json:"event_sha256,omitempty"`
}
type Conflict struct {
	Latest         *Version `json:"latest,omitempty"`
	Mark           *Mark    `json:"mark"`
	MarkVersion    int64    `json:"mark_version"`
	ClassesVersion int64    `json:"classes_version"`
}

// Store uses an existing workspace root. Each operation takes session.lock
// and completes interrupted publications before returning a snapshot.
type Store struct {
	Workspace string
	Study     refs.Study
	stage     func(string)
}
