package egress

import (
	"encoding/csv"
	"errors"
	"os"
	"strings"
	"testing"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/jobs"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/policy"
)

func TestRepeatedNumbers(t *testing.T) {
	c, s := fixture(t), workspace(t)
	h := c.data["data/comments.csv"][0]
	row := c.data["data/comments.csv"][1]
	var names []string
	for i, x := range row {
		if number(x) != "" {
			names = append(names, h[i])
			if number(x) != "1" {
				t.Fatal("the first record changed", h[i], x)
			}
		}
	}
	if len(names) != 2 {
		t.Fatal(names)
	}
	bad := names[0] + " 1 " + names[1] + " 1"
	if c.Log([]byte(bad)) != "" || !errors.Is(c.Check(s, summary, []byte(bad)), ErrRestricted) {
		t.Fatal(bad)
	}
	task(t, s, "numbers", "t01")
	ref := inputRef(t, s, "numbers", bad)
	if _, e := c.Stage(s, "numbers", summary, []Reference{ref}); !errors.Is(e, ErrRestricted) {
		t.Fatal(e)
	}
	for _, ok := range []string{names[0] + " 1 " + names[1], names[0] + " and " + names[1] + " in 1 table", names[0] + " 11 " + names[1] + " 1"} {
		if c.Log([]byte(ok)) == "" || c.Check(s, summary, []byte(ok)) != nil {
			t.Fatal(ok)
		}
	}
}

// Short originals compare in one normalized form, at the word boundaries of the text.
func TestShortPunctuation(t *testing.T) {
	for original, texts := range map[string][3]string{
		"甲，乙": {"甲，乙", "見「甲，乙」。", "看甲，乙好"},
		"ＯＫ！": {"ok", "reply: ＯＫ!", "book"},
	} {
		c := Catalog{fields: fields, data: map[string][][]string{"data": {{"comment_id", "text"}, {"record-1", original}}}}
		for _, x := range append(texts[:2:2], original) {
			if c.Log([]byte(x)) != "" {
				t.Error("passed", x)
			}
		}
		if c.Log([]byte(texts[2])) == "" {
			t.Error("refused inside another word", texts[2])
		}
		files, e := c.copy(selection{}, "seed", false)
		must(t, e)
		if contains(files["data"], normalize(original)) {
			t.Error("original in the copy")
		}
	}
}

// A sentence split between an input and the arguments of a reply is still a sentence.
func TestSplitAcrossArguments(t *testing.T) {
	c, s := fixture(t), workspace(t)
	sentence := []rune(normalize(c.data["data/comments.csv"][1][6]))[:8]
	ctx, e := c.Stage(s, "ctx", summary, []Reference{template})
	must(t, e)
	task(t, s, "split", "t01")
	head := inputRef(t, s, "split", string(sentence[:4]))
	for name, args := range map[string]string{"plain": string(sentence[4:]), "other": "完全不同"} {
		reply := makeReply(t, s, name, "split", ctx, func(raw []byte) []byte {
			out := strings.Replace(string(raw), `"text":"核對完成","tool_calls":[]`, `"text":"","tool_calls":[{"id":"one","name":"note","arguments":{"text":"`+args+`"}}]`, 1)
			if out == string(raw) {
				t.Fatal("reply layout changed")
			}
			return []byte(out)
		})
		_, e := c.Stage(s, "split-"+name, summary, []Reference{head, reply})
		if (name == "plain") != errors.Is(e, ErrRestricted) || name == "other" && e != nil {
			t.Error(name, e)
		}
	}
}

// Selected cells keep their own state, so only the other empty cells may move.
func TestSelectedMissing(t *testing.T) {
	for _, kind := range []string{"moved", "selected"} {
		rows := [][]string{{"id", "text", "label"}, {"a", "第一句", "0"}, {"b", "第二句", "1"}, {"c", "第三句", ""}}
		sel := selection{text: map[string]string{"a": "第一"}, labels: map[string]string{"a": "0"}}
		if kind == "selected" {
			rows[1][2], sel.labels["a"] = "", ""
		}
		c := Catalog{fields: Fields{Key: "id", Text: "text", Label: "label"}, data: map[string][][]string{"a": rows}}
		for _, seed := range []string{"test", "seed", "7", "8", "9"} {
			files, e := c.copy(sel, seed, false)
			must(t, e)
			got, e := csv.NewReader(strings.NewReader(files["a"])).ReadAll()
			must(t, e)
			for i := range rows[0] {
				if have, want := empties(got, i), empties(rows, i); have != want {
					t.Error(kind, seed, rows[0][i], have, want)
				}
			}
			if got[1][1] != "第一" || got[1][2] != rows[1][2] {
				t.Error(got[1])
			}
		}
	}
}

func empties(rows [][]string, i int) int {
	n := 0
	for _, row := range rows[1:] {
		if row[i] == "" {
			n++
		}
	}
	return n
}

// The process that delivers has no policy hooks, so it must notice the marker.
func TestPendingWithdrawal(t *testing.T) {
	c, s := fixture(t), workspace(t)
	a := selectText(t, s, c, pick{"c00001", 2, 4})
	grant(t, s, c, a, 0)
	before, passed := launch(t, c, s, "before", a, false, "")
	before()
	if !passed() {
		t.Fatal("control refused")
	}
	p, e := policy.Current(s, a.owner())
	must(t, e)
	p.Grants = nil
	s.Fault = func(at string) error {
		if at == "policy-pending" {
			return os.ErrDeadlineExceeded
		}
		return nil
	}
	if policy.Publish(s, p, true, p.Version) == nil {
		t.Fatal("not interrupted")
	}
	after, accepted := launch(t, c, &jobs.Store{Root: s.Root}, "after", a, false, "")
	after()
	if accepted() {
		t.Fatal("delivered under the withdrawn grant")
	}
}
