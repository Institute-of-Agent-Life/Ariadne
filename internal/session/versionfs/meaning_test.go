package versionfs

import (
	"encoding/json"
	"testing"
)

func TestMeaning(t *testing.T) {
	t.Parallel()
	type request struct {
		ID   string                     `json:"id"`
		More map[string]json.RawMessage `json:"more"`
	}
	of := func(raw string) string {
		return Meaning(request{"a", map[string]json.RawMessage{"x": json.RawMessage(raw)}})
	}
	one := of(`{"b":["base",1],"a":"<é>"}`)
	for _, same := range []string{` { "a" : "\u003c\u00e9\u003e", "b" : ["b\u0061se", 1] } `, `{"b":["base",1],"a":"<\u00E9>"}`} {
		if of(same) != one {
			t.Error(same)
		}
	}
	for _, other := range []string{`{"b":["base",1.0],"a":"<é>"}`, `{"b":["base","1"],"a":"<é>"}`, `{"b":[1,"base"],"a":"<é>"}`, `{"b":["base",1]}`, `{"b":["base",1],"a":null}`} {
		if of(other) == one {
			t.Error(other)
		}
	}
	if of(`{"a":"x","a":1}`) == of(`{"a":1}`) {
		t.Error("a value was dropped")
	}
	// As floating point numbers these are one.
	if of(`9007199254740993`) == of(`9007199254740992`) || of(`1`) == of(`1.0`) {
		t.Error("a number was not kept as it is written")
	}
	if Meaning(json.RawMessage(`{`)) != "" || Meaning(func() {}) != "" {
		t.Error("something that is not JSON has a meaning")
	}
}
