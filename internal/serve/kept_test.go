package serve

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/refs"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/suggest"
)

// What was changed after it was saved may still look sound. It is named as unread,
// nobody gets it, and nothing is built on it. The others stay.
func TestChangedRecordsAreUnread(t *testing.T) {
	w := newWindow(t, t.TempDir())
	allow(t, w.a.desk.s, v86)
	source, passage, claim := w.brought()
	other := w.send("library/sources", object{"id": "b", "title": "预印本", "edition": "preprint", "file": object{"sha256": hashed([]byte(articleText)), "kind": "text"}, "relations": []object{{"kind": "preprint_of", "source": source}}})["ref"]
	w.send("library/passages", object{"id": "q", "source": source, "loc": object{"page": 1, "paragraph": 1}, "quote": "第一段", "span": []int{0, 3}})
	w.send("library/claims/c/adopt", object{"base_version": 1, "reason": "看过原文"})
	said := object{"id": "n", "text": "带一个数的主张", "relation": "association", "scope": object{"design": "survey"}, "strength": "weak", "measurable": "pending",
		"passages": []object{{"ref": passage, "role": "support"}}, "statistics": []object{{"kind": "coef", "value": "-0.42", "unit": "raw", "passage": passage, "value_span": []int{3, 8}}}}
	numbered := w.send("library/claims", said)["ref"].(object)
	w.send("library/claims", with(said, object{"id": "z", "text": "另一条"}))
	rows := []object{}
	for _, name := range []string{"population", "definition", "time", "design", "statistic", "proposition"} {
		rows = append(rows, object{"dimension": name, "cells": []object{{"claim": claim, "text": "甲", "state": "same", "passages": []object{passage}}, {"claim": numbered, "text": "乙", "state": "same", "passages": []object{passage}}}})
	}
	table := object{"id": "x", "claims": []object{claim, numbered}, "rows": rows, "conflicts": []object{}}
	w.send("library/alignments", table)
	begin := object{"kind": "phenomenon", "original": "有人抱怨", "phenomenon": object{"scene": "选择页", "falsifiers": []string{"自行选择也抱怨"}}}
	start := w.send("starts", begin)["ref"].(object)
	w.send("ideas", object{"id": "i", "text": "想法", "anchor": source})
	way := object{"id": "d", "phenomenon": start, "explanations": []object{{"id": "x", "text": "自主"}}, "stop_when": "没有纪录", "searched": []string{"合成数据库"}}
	w.send("directions", way)
	job := w.send("library/searches", object{"library": "one", "discipline": "psychology", "query": "reply speed", "filters": object{}})["job"].(string)
	screen := func(reason string) object {
		return object{"results": []object{{"result": 0, "decision": "include", "reason": reason}}}
	}
	w.send("library/searches/"+job+"/screening", screen("相关"))

	at := func(top, file string) string { return filepath.Join(w.work, top, v86.Dir(), file) }
	for _, c := range []struct {
		name, file, path, lists, id string
		open                        int
		set                         object
		write                       string // a change on top of it
		body                        object
		older                       bool
	}{
		{"a relation", at("library", "sources/b/v1.json"), "library/sources", "sources", "b", 1, object{"relations": []object{}}, "library/sources", object{"id": "b", "base_version": 1, "title": "新", "edition": "preprint", "file": object{"sha256": hashed([]byte(articleText)), "kind": "text"}}, false},
		{"a title", at("library", "sources/b/v1.json"), "library/sources", "sources", "b", 1, object{"title": "别的题名"}, "library/sources/b/status", object{"target": other, "status": "retracted", "reason": "撤回", "affected": "all"}, false},
		{"a quote", at("library", "passages/q/v1.json"), "library/passages", "passages", "q", 1, object{"quote": "第一", "span": []int{0, 2}}, "", nil, false},
		{"a value", at("library", "claims/n/v1.json"), "library/claims", "claims", "n", 2, object{"text": "改过的主张"}, "library/claims/n/adopt", object{"base_version": 1, "reason": "看过原文"}, false},
		{"a decision", at("library", "claims/c/v2.json"), "library/claims", "claims", "c", 2, object{"decision": passage}, "library/claims/c/measurable", object{"base_version": 2, "measure": "量表", "measurable": "no"}, true},
		{"a cell", at("library", "alignments/x/v1.json"), "library/alignments", "objects", "x", 0, object{"conflicts": []object{{"text": "没有人写过", "claims": []object{claim, numbered}}}}, "library/alignments", with(table, object{"base_version": 1}), false},
		{"the words of the start", at("starts", "v1.json"), "starts", "objects", "start", 0, object{"original": "没有人抱怨"}, "starts", with(begin, object{"base_version": 1}), false},
		{"an idea", at("ideas", "i/v1.json"), "ideas", "objects", "i", 0, object{"text": "别的想法"}, "ideas", object{"id": "i", "base_version": 1, "text": "想法", "anchor": source, "kind": "run"}, false},
		{"when to stop", at("directions", "d/v1.json"), "directions", "directions", "d", 0, object{"stop_when": "从不"}, "directions", with(way, object{"base_version": 1}), false},
		{"what was asked", at("library", "searches/"+job+".json"), "library/searches", "searches", job, 0, object{"query": object{"library": "one", "discipline": "psychology", "query": "别的", "filters": object{}}}, "library/searches/" + job + "/screening", with(screen("别的"), object{"base_version": 1}), false},
		{"why it is used", at("library", "searches/"+job+"/screening/v1.json"), "library/searches", "searches", job, 0, screen("别的"), "library/searches/" + job + "/screening", with(screen("相关"), object{"base_version": 1}), false},
	} {
		t.Run(c.name, func(t *testing.T) {
			old, e := os.ReadFile(c.file)
			must(t, e)
			var changed any = c.set["results"] // a screening is a list of them
			if changed == nil {
				content := unpack[object](t, old)
				if _, flat := content["query"].(string); flat {
					c.set = object{"query": "别的"}
				}
				changed = with(content, c.set)
			}
			for how, change := range map[string]func() error{
				"changed": func() error { return os.WriteFile(c.file, raw(t, changed), 0600) },
				"gone":    func() error { return os.Remove(c.file) },
			} {
				must(t, change())
				got := w.get(c.path + ofV86)
				left := list(t, got, "unread")
				if len(list(t, got, c.lists)) != c.open || len(left) != 1 || left[0].(object)["id"] != c.id || left[0].(object)["code"] != "damaged" {
					t.Errorf("%s: %v", how, got)
				}
				if c.path == "library/sources" && got["works"] != nil {
					t.Errorf("%s: it is counted: %v", how, got["works"])
				}
				w.ask("GET", c.path+ofV86+"&id="+c.id, nil, 409, "damaged")
				if c.path != "library/searches" {
					n := 1
					if c.older {
						n = 2
					}
					w.ask("GET", fmt.Sprint(c.path, ofV86, "&id=", c.id, "&version=", n), nil, 409, "damaged")
				}
				if c.write != "" {
					w.refuse(c.write, c.body, 409, "damaged")
				}
				must(t, os.WriteFile(c.file, old, 0600))
			}
			got := w.get(c.path + ofV86)
			if len(list(t, got, c.lists)) != c.open+1 || len(list(t, got, "unread")) != 0 {
				t.Errorf("as it was: %v", got)
			}
		})
	}

	// Nobody can tell what a damaged journal does not say, and the list says so.
	intents, e := filepath.Glob(filepath.Join(w.work, "intents", v86.Dir(), "i-*.json"))
	must(t, e)
	for _, name := range intents {
		if text, e := os.ReadFile(name); e == nil && strings.Contains(string(text), "预印本") {
			must(t, os.WriteFile(name, []byte("{"), 0600))
		}
	}
	got := w.get("library/sources" + ofV86)
	if left := list(t, got, "unread"); len(list(t, got, "sources")) != 2 || len(left) != 1 || left[0].(object)["id"] != nil || left[0].(object)["code"] != "damaged" || got["works"] != nil {
		t.Error(got)
	}
	if got := w.get("library/sources" + ofV86 + "&id=a"); len(list(t, got, "sources")) != 1 {
		t.Error(got)
	}
	// Without any journal the study is read as it is.
	must(t, os.RemoveAll(filepath.Join(w.work, "intents", v86.Dir())))
	if got := w.get("library/sources" + ofV86); len(list(t, got, "sources")) != 2 || len(list(t, got, "unread")) != 0 || got["works"] == nil {
		t.Error(got)
	}
}

// A claim that came from a suggestion says who took it over.
func TestOriginOfAdoptedClaim(t *testing.T) {
	w := newWindow(t, t.TempDir())
	_, passage, _ := w.brought()
	o, e := w.a.desk.bench.Suggestions.Submit(v86, refs.Assistant("job-1", "main"), suggest.Submission{RequestID: "s-1", Tool: "extract_claims", Kind: "claim",
		Content: raw(t, object{"passages": []object{}, "claims": []object{{"text": "助手摘出的主张", "relation": "association", "scope": object{"design": "survey"}, "strength": "weak", "measurable": "pending",
			"passages": []object{{"passage": passage, "role": "support"}}, "statistics": []object{}}}})})
	must(t, e)
	choice := object{"selection": object{"claims": []int{0}}}
	shown := w.ask("POST", "suggestions/"+o.Ref.ID+"/preview", with(choice, object{"study": v86}), 200, "")
	made := w.send("suggestions/"+o.Ref.ID+"/adopt", with(choice, object{"suggestion_sha256": o.Ref.SHA256, "preview_sha256": shown["preview_sha256"], "reason": "看过原文"}))
	id := list(t, made, "outputs")[0].(object)["ref"].(object)["id"].(string)
	reads := func(open int, left ...string) {
		t.Helper()
		got, ids := w.get("library/claims"+ofV86), []string{}
		for _, x := range list(t, got, "unread") {
			ids = append(ids, x.(object)["id"].(string))
		}
		if len(list(t, got, "claims")) != open || !slices.Equal(ids, left) {
			t.Error(got)
		}
	}
	reads(2, []string{}...)
	file := filepath.Join(w.work, "library", v86.Dir(), "claims", id, "v1.json")
	old, e := os.ReadFile(file)
	must(t, e)
	content := unpack[object](t, old)
	if content["origin"] == nil || content["decided_by"] == nil {
		t.Fatal(content)
	}
	for _, by := range []any{nil, "", "assistant"} {
		less := with(content, object{"decided_by": by})
		if by == nil {
			delete(less, "decided_by")
		}
		must(t, os.WriteFile(file, raw(t, less), 0600))
		reads(1, id)
		w.ask("GET", "library/claims"+ofV86+"&id="+id, nil, 409, "damaged")
		w.refuse("library/claims/"+id+"/adopt", object{"base_version": 1, "reason": "看过原文"}, 409, "damaged")
	}
	must(t, os.WriteFile(file, old, 0600))
	reads(2, []string{}...)
	w.send("library/claims/"+id+"/measurable", object{"base_version": 1, "measure": "量表", "measurable": "no"})
	reads(2, []string{}...)
}
