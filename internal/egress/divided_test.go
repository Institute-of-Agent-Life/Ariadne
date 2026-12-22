package egress

import (
	"errors"
	"strings"
	"testing"
)

// Whatever part of a reply holds the second half, the recipient can join it.
func TestSplitAcrossReply(t *testing.T) {
	c, s := fixture(t), workspace(t)
	sentence := []rune(normalize(c.data["data/comments.csv"][1][6]))[:8]
	first, second := string(sentence[:4]), string(sentence[4:])
	ctx, e := c.Stage(s, "ctx", summary, []Reference{template})
	must(t, e)
	task(t, s, "split", "t01")
	head, tail := inputRef(t, s, "split", first), inputRef(t, s, "split", second)
	reply := func(name, calls string) Reference {
		return makeReply(t, s, name, "split", ctx, func(raw []byte) []byte {
			out := strings.Replace(string(raw), `"text":"核對完成","tool_calls":[]`, `"text":"","tool_calls":[`+calls+`]`, 1)
			if out == string(raw) {
				t.Fatal("reply layout changed")
			}
			return []byte(out)
		})
	}
	call := func(id, name, args string) string {
		return `{"id":"` + id + `","name":"` + name + `","arguments":` + args + `}`
	}
	for name, calls := range map[string]string{
		"id":         call(second, "note", `{}`),
		"name":       call("one", second, `{}`),
		"nested":     call("one", "note", `{"other":"甲乙","list":[{"text":"`+second+`"}]}`),
		"key":        call("one", "note", `{"`+second+`":1}`),
		"later call": call("one", "note", `{"text":"甲乙"}`) + "," + call("two", second, `{}`),
	} {
		if _, e := c.Stage(s, "split-"+strings.Fields(name)[0], summary, []Reference{head, reply("r-"+strings.Fields(name)[0], calls)}); !errors.Is(e, ErrRestricted) {
			t.Error("passed", name, e)
		}
	}
	before := reply("before", call("one", first, `{"text":"甲乙"}`))
	if _, e := c.Stage(s, "before", summary, []Reference{before, tail}); !errors.Is(e, ErrRestricted) {
		t.Error("passed before", e)
	}
	inside := reply("inside", call(first, second, `{}`))
	if _, e := c.Stage(s, "inside", summary, []Reference{inside}); !errors.Is(e, ErrRestricted) {
		t.Error("passed inside", e)
	}
	plain := reply("plain", call("one", "note", `{"text":"完全不同"}`))
	rec, e := c.Stage(s, "plain", summary, []Reference{head, plain})
	must(t, e)
	if !strings.Contains(string(read(t, s, content(rec.ID))), "完全不同") {
		t.Error("control is incomplete")
	}
}

// Two texts can hold one row between them. Published numbers next to a text
// are not part of it.
func TestSplitRow(t *testing.T) {
	c, s := fixture(t), workspace(t)
	task(t, s, "row", "t01")
	in := func(text string) Reference { return inputRef(t, s, "row", text) }
	h, row := c.data["data/comments.csv"][0], c.data["data/comments.csv"][1]
	var names []string
	for i, x := range row {
		if number(x) != "" {
			names = append(names, h[i])
		}
	}
	if len(names) != 2 {
		t.Fatal(names)
	}
	for name, pair := range map[string][2]string{
		"spaced":  {names[0] + " 1 ", names[1] + " 1"},
		"close":   {names[0] + " 1", names[1] + " 1"},
		"columns": {"the " + names[0] + " and " + names[1], "are 1 and 1"},
	} {
		if _, e := c.Stage(s, "row-"+name, summary, []Reference{in(pair[0]), in(pair[1])}); !errors.Is(e, ErrRestricted) {
			t.Error("passed", name, e)
		}
	}
	for name, pair := range map[string][2]string{
		"one":  {names[0] + " 1", names[1] + " is the other column"},
		"text": {"請核對第 1 批", "這是第 1 次核對"},
	} {
		_, e := c.Stage(s, "ok-"+name, summary, []Reference{in(pair[0]), in(pair[1])})
		if e != nil {
			t.Error("refused", name, e)
		}
	}
	pub, e := c.Publish(s, "table", summary, Report{Run: c.run.ID, Units: []string{"01-2025-03"}})
	must(t, e)
	if _, e = c.Stage(s, "published", summary, []Reference{in(names[0] + " 1"), {Kind: "published", ID: pub.ID}, in(names[1] + " 11")}); e != nil {
		t.Error("refused published", e)
	}
}
