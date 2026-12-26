package serve

import (
	"bytes"
	"fmt"
	"maps"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/budget"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/causal"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/library"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/lineage"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/refs"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/suggest"
)

// window is what the researcher uses: the routes of a running core.
type window struct {
	*testing.T
	a    *api
	work string
	n    int
}

const ofV86 = "?study=v86&synthetic=true"

func newWindow(t *testing.T, runs string) *window {
	t.Helper()
	w := &window{T: t, work: t.TempDir()}
	databases(t, w.work)
	w.a = setup(t, runs, w.work)
	var e error
	w.a.desk, e = openDesk(t.Context(), w.a)
	must(t, e)
	t.Cleanup(w.a.desk.Close)
	return w
}

// forget takes the journal away, as in a workspace that is older. The journal knows of
// every change, and what is wrong has to be noticed without it too.
func (w *window) forget() {
	w.Helper()
	must(w.T, os.RemoveAll(filepath.Join(w.work, "intents", v86.Dir())))
}

// ask makes one request and checks how it is answered.
func (w *window) ask(method, path string, body object, status int, code string) object {
	w.Helper()
	var data []byte
	if body != nil {
		data = raw(w.T, body)
	}
	got := call(w.a, method, "/v1/"+path, data)
	out := unpack[object](w.T, got.Body.Bytes())
	said, _ := out["error"].(object)
	if got.Code != status || code != "" && said["code"] != code || status >= 400 && said["message"] == "" {
		w.Fatalf("%s %s: want %d %s, got %d %.900s", method, path, status, code, got.Code, got.Body.String())
	}
	return out
}

func (w *window) get(path string) object { w.Helper(); return w.ask("GET", path, nil, 200, "") }

// send makes a write of the study, twice: the second time changes nothing.
func (w *window) send(path string, body object) object {
	w.Helper()
	w.n++
	body = with(body, object{"study": v86, "request_id": fmt.Sprint("r-", w.n)})
	first := w.ask("POST", path, body, 200, "")
	if again := w.ask("POST", path, body, 200, ""); string(raw(w.T, again)) != string(raw(w.T, first)) {
		w.Fatalf("%s: a repeated request got another answer: %s", path, raw(w.T, again))
	}
	return first
}

func (w *window) refuse(path string, body object, status int, code string) object {
	w.Helper()
	w.n++
	return w.ask("POST", path, with(object{"study": v86, "request_id": fmt.Sprint("r-", w.n)}, body), status, code)
}

func with(a, b object) object {
	out := maps.Clone(a)
	maps.Copy(out, b)
	return out
}

func list(t *testing.T, of object, name string) []any {
	t.Helper()
	out, ok := of[name].([]any)
	if !ok {
		t.Fatalf("no list %s in %v", name, of)
	}
	return out
}

const articleText = "第一段说明样本。\n回覆越慢，感受到的拥有感越低，系数 -0.42。\n另一段写明测量用三题量表。"

// brought puts a source with one passage and one claim into the library.
func (w *window) brought() (source, passage, claim object) {
	w.Helper()
	text := []byte(articleText)
	up := w.send("library/uploads", object{"name": "a.txt", "size": len(text), "sha256": hashed(text)})
	id := up["upload_id"].(string)
	w.ask("POST", "library/uploads/"+id+"/chunks", object{"index": 0, "data": text}, 200, "")
	w.ask("POST", "library/uploads/"+id+"/finish", nil, 200, "")
	source = w.send("library/sources", object{"id": "a", "title": "合成文章", "authors": []string{"合成作者"}, "edition": "published", "file": object{"sha256": hashed(text), "kind": "text"}})["ref"].(object)
	quote := []rune("系数 -0.42")
	at := strings.Index(string([]rune(strings.Split(articleText, "\n")[1])), string(quote))
	start := len([]rune(strings.Split(articleText, "\n")[1][:at]))
	passage = w.send("library/passages", object{"id": "p", "source": source, "loc": object{"page": 1, "paragraph": 2}, "quote": string(quote), "span": []int{start, start + len(quote)}})["ref"].(object)
	claim = w.send("library/claims", object{"id": "c", "text": "回覆慢时拥有感较低", "relation": "association", "scope": object{"design": "survey"}, "strength": "moderate", "measurable": "pending",
		"passages": []object{{"ref": passage, "role": "support"}}})["ref"].(object)
	return source, passage, claim
}

// The researcher gets from a sentence to an adopted claim, and is told what is
// wrong at every step.
func TestLiteratureRoutes(t *testing.T) {
	w := newWindow(t, t.TempDir())
	start := w.send("starts", object{"kind": "question", "original": "回覆慢会不会影响拥有感？"})["ref"].(object)
	if got := list(t, w.get("starts"), "studies"); len(got) != 1 || got[0].(object)["has_runs"] != false {
		t.Fatal(got)
	}
	w.refuse("starts", object{"kind": "question", "original": "别的话"}, 409, "stale")
	latest := w.refuse("starts", object{"kind": "guess", "original": "别的话"}, 400, "bad_request")
	if !strings.Contains(latest["error"].(object)["message"].(string), "kind") {
		t.Fatal(latest)
	}
	w.send("starts/v86/files", object{"base_version": 1, "files": []object{{"name": "a.csv", "bytes": 3, "sha256": strings.Repeat("a", 64)}}})
	stale := w.refuse("starts/v86/files", object{"base_version": 1, "files": []object{{"name": "b.csv", "bytes": 3, "sha256": strings.Repeat("a", 64)}}}, 409, "stale")
	if stale["latest"].(object)["ref"].(object)["version"] != 2.0 {
		t.Fatal("the present version is missing:", stale)
	}
	w.refuse("starts/other/files", object{"base_version": 2, "files": []object{{"name": "b.csv", "bytes": 3, "sha256": strings.Repeat("a", 64)}}}, 400, "bad_request")
	if root := list(t, w.get("starts"+ofV86+"&id=start&version=1"), "objects"); fmt.Sprint(root[0].(object)["ref"]) != fmt.Sprint(start) {
		t.Fatal("the root changed:", root)
	}

	w.send("ideas", object{"id": "i", "text": "是不是价格导致的", "anchor": start, "node": "", "kind": ""})
	w.refuse("ideas", object{"text": " ", "anchor": start}, 400, "bad_request")
	if got := list(t, w.get("ideas"+ofV86), "objects"); len(got) != 1 {
		t.Fatal(got)
	}
	w.get("ideas") // of a remote assistant, as before

	source, passage, claim := w.brought()
	w.refuse("library/passages", object{"source": with(source, object{"id": "none"}), "loc": object{"page": 1, "paragraph": 1}, "quote": "无", "span": []int{0, 1}}, 404, "not_found")
	w.refuse("library/sources", object{"id": "b", "title": "没有文件", "edition": "published", "file": object{"sha256": strings.Repeat("b", 64), "kind": "text"}}, 404, "not_found")
	wrong := w.send("library/passages", object{"id": "q", "source": source, "loc": object{"page": 1, "paragraph": 1}, "quote": "没有这句", "span": []int{0, 4}})["ref"].(object)
	if got := list(t, w.get("library/passages"+ofV86+"&id=q"), "passages")[0].(object)["usable"].(object); got["ok"] != false {
		t.Fatal(got)
	}
	if page := w.get("library/sources/a/pages/1" + ofV86 + "&part=text"); len(page["page"].(object)["paragraphs"].([]any)) != 3 {
		t.Fatal(page)
	}
	w.ask("GET", "library/sources/a/pages/2"+ofV86+"&part=text", nil, 404, "not_found")
	w.ask("GET", "library/sources/a/pages/1"+ofV86+"&part=image", nil, 404, "not_found")
	w.ask("GET", "library/sources/a/pages/1"+ofV86, nil, 400, "bad_request")

	said := object{"text": "引文不符的主张", "relation": "causal", "scope": object{"design": "survey"}, "strength": "weak", "measurable": "pending"}
	w.send("library/claims", with(said, object{"id": "d", "passages": []object{{"ref": wrong, "role": "support"}}}))
	w.refuse("library/claims", with(said, object{"passages": []object{{"ref": with(passage, object{"sha256": strings.Repeat("0", 64)}), "role": "support"}}}), 409, "digest")
	no := w.refuse("library/claims/d/adopt", object{"base_version": 1, "reason": "看过原文"}, 409, "refused")
	if message := no["error"].(object)["message"]; message != "引文与原文不符" || fmt.Sprint(no["reasons"]) != "[quote_mismatch]" {
		t.Fatal(no)
	}
	adopted := w.send("library/claims/c/adopt", object{"base_version": 1, "reason": "看过原文"})["ref"].(object)
	if got := list(t, w.get("library/claims"+ofV86+"&id=c"), "claims")[0].(object); got["direction"] != "unverified" || got["usable"].(object)["ok"] != true {
		t.Fatal(got)
	}
	if got := list(t, w.get("research-decisions"+ofV86), "decisions"); len(got) != 1 || got[0].(object)["by"] != "researcher" {
		t.Fatal(got)
	}
	for _, field := range []string{"by", "decided_by", "set_at"} {
		no = w.refuse("library/claims/c/adopt", object{"base_version": 2, "reason": "x", field: "researcher"}, 400, "bad_request")
		if fmt.Sprint(no["fields"]) != "["+field+"]" {
			t.Fatal(no)
		}
	}

	w.refuse("library/claims/c/adopt", object{"id": "d", "base_version": 2, "reason": "x"}, 400, "bad_request")
	w.refuse("library/claims/c/adopt", object{"study": object{"id": "v86", "synthetic": true, "x": 1}, "base_version": 2, "reason": "x"}, 400, "bad_request")
	w.ask("POST", "library/claims/c/adopt", object{"request_id": "no-study", "base_version": 2, "reason": "x"}, 400, "bad_request")

	measurable := w.send("library/claims/c/measurable", object{"base_version": 2, "measure": "三题量表", "measurable": "yes"})["ref"].(object)
	w.refuse("library/claims/c/measurable", object{"base_version": 3, "measurable": "maybe"}, 400, "bad_request")
	second := w.send("library/claims", with(said, object{"id": "e", "passages": []object{{"ref": passage, "role": "support"}}}))["ref"].(object)
	cell := func(claim object, state string) object {
		return object{"claim": claim, "text": "相同样本", "state": state, "passages": []object{passage}}
	}
	rows := []object{}
	for _, name := range []string{"population", "definition", "time", "design", "statistic", "proposition"} {
		rows = append(rows, object{"dimension": name, "cells": []object{cell(measurable, "same"), cell(second, "same")}})
	}
	w.send("library/alignments", object{"id": "x", "claims": []object{measurable, second}, "rows": rows, "conflicts": []object{}})
	w.refuse("library/alignments", object{"claims": []object{measurable}}, 400, "bad_request")
	if got := list(t, w.get("library/alignments"+ofV86), "objects"); len(got) != 1 {
		t.Fatal(got)
	}
	_, _ = claim, adopted

	// A correction opens a review, and says what it touched.
	line := w.send("library/sources/a/status", object{"status": "corrected", "reason": "系数更正", "affected": object{"passages": []object{passage}}})
	if len(list(t, line["impact"].(object), "claims")) == 0 {
		t.Fatal(line)
	}
	w.refuse("library/sources/a/status", object{"status": "lost", "reason": "x", "affected": "all"}, 400, "bad_request")
	if got := list(t, w.get("library/sources"+ofV86), "sources")[0].(object); len(list(t, got, "status")) != 1 {
		t.Fatal(got)
	}
	open := list(t, w.get("library/reviews"+ofV86), "reviews")
	w.refuse("library/reviews", object{"target": measurable, "base_seq": len(open), "settles": []int{1}, "state": "kept", "keep": object{"passages": []int{0}}, "reason": "仍然成立"}, 409, "refused")
	w.send("library/reviews", object{"target": open[0].(object)["target"], "base_seq": len(open), "settles": []any{open[0].(object)["seq"]}, "state": "revised", "keep": object{}, "reason": "要改写"})

	// The same text as another edition has no differences to show.
	w.send("library/sources", object{"id": "b", "title": "预印本", "edition": "preprint", "file": object{"sha256": hashed([]byte(articleText)), "kind": "text"}, "relations": []object{{"kind": "preprint_of", "source": source}}})
	if got := w.get("library/sources" + ofV86)["works"].(object); got["articles"] != 2.0 || got["independent"] != 1.0 {
		t.Fatal(got)
	}
	if got := w.get("library/sources/b/changes" + ofV86 + "&from=a"); len(list(t, got, "paragraphs")) != 0 {
		t.Fatal(got)
	}
	w.ask("GET", "library/sources/b/changes"+ofV86, nil, 400, "bad_request")
	w.ask("GET", "library/sources/b/changes"+ofV86+"&from=none", nil, 404, "not_found")
	for _, query := range []string{"", "?study=v86", "?study=v86&synthetic=1", "?study=v86&study=x&synthetic=true", ofV86 + "&synthetic=false"} {
		w.ask("GET", "library/claims"+query, nil, 400, "bad_request")
	}
	if got := list(t, w.get("library/claims?study=v86&synthetic=false"), "claims"); len(got) != 0 {
		t.Fatal("a real study shows a synthetic claim")
	}
}

func TestDirectionRoutes(t *testing.T) {
	w := newWindow(t, t.TempDir())
	start := w.send("starts", object{"kind": "phenomenon", "original": "有人抱怨", "phenomenon": object{"scene": "选择页", "observation": "有人抱怨被代选", "falsifiers": []string{"自行选择也抱怨"}}})["ref"].(object)
	_, _, _ = w.brought()
	adopted := w.send("library/claims/c/adopt", object{"base_version": 1, "reason": "看过原文"})["ref"].(object)
	predicts := func(id, sign string) object {
		return object{"id": id, "text": id, "mechanism": "机制", "predictions": []object{{"observation": "o", "expected": sign}}}
	}
	plan := object{"id": "d", "phenomenon": start, "explanations": []object{predicts("自主", "+"), predicts("隐私", "-")}, "observations": []object{{"id": "o", "text": "恢复选择后抱怨减少", "measurable": "yes"}},
		"next_test": object{"what": "恢复选择", "cost": "低", "observations": []string{"o"}}, "stop_when": "没有纪录", "searched": []string{"合成数据库"}}
	w.send("directions", plan)
	if got := list(t, w.get("directions"+ofV86), "directions")[0].(object)["outlook"].(object); got["undecided"] != true || got["competing"] != true {
		t.Fatal(got)
	}
	w.refuse("directions", with(plan, object{"id": "e", "searched": []string{}}), 409, "refused")
	w.send("directions/d/evidence", object{"base_version": 1, "observation": "o", "ref": adopted, "parts": object{"passages": []int{0}}, "favors": "自主", "reason": "引文支持"})
	w.refuse("directions/d/evidence", object{"base_version": 1, "observation": "o", "ref": adopted, "parts": object{"passages": []int{0}}, "favors": "自主", "reason": "引文支持"}, 409, "stale")
}

// A file of 20 MiB comes in chunks, in any order.
func TestUpload(t *testing.T) {
	w := newWindow(t, t.TempDir())
	data := bytes.Repeat([]byte("合成原文，每一行都一样。\n"), 20<<20/37+1)[:20<<20]
	begin := object{"name": "big.txt", "size": len(data), "sha256": hashed(data)}
	id := w.send("library/uploads", begin)["upload_id"].(string)
	w.refuse("library/uploads", with(begin, object{"request_id": "r-1", "size": 5}), 409, "conflict")
	w.refuse("library/uploads", with(begin, object{"size": 129 << 20}), 413, "payload_too_large")
	w.refuse("library/uploads", with(begin, object{"sha256": "x"}), 400, "bad_request")
	chunk := func(i int, data []byte, status int, code string) object {
		t.Helper()
		return w.ask("POST", "library/uploads/"+id+"/chunks", object{"index": i, "data": data}, status, code)
	}
	chunk(0, data[:maxChunk+1], 400, "bad_request")
	chunk(maxChunks, data[:1], 400, "bad_request")
	parts := slices.Collect(slices.Chunk(data, maxChunk))
	for _, i := range []int{4, 0, 1, 3} {
		chunk(i, parts[i], 200, "")
	}
	no := w.ask("POST", "library/uploads/"+id+"/finish", nil, 409, "incomplete")
	if fmt.Sprint(no["missing"]) != "[2]" {
		t.Fatal(no)
	}
	chunk(0, parts[0], 200, "")
	chunk(0, parts[2], 409, "conflict")
	chunk(2, append(slices.Clone(parts[2]), 'x'), 400, "bad_request")
	chunk(5, nil, 400, "bad_request")
	spoiled := slices.Clone(parts[2])
	spoiled[7] ^= 1
	chunk(2, spoiled, 200, "")
	chunk(5, []byte("more"), 400, "bad_request") // than was announced
	w.ask("POST", "library/uploads/"+id+"/finish", nil, 409, "digest")
	if got := chunk(0, parts[0], 200, ""); len(list(t, got, "received")) != 1 {
		t.Fatal("chunks of the wrong file were kept:", got)
	}
	w.ask("POST", "library/uploads/"+id+"/finish", nil, 409, "incomplete")
	for i, part := range parts {
		chunk(i, part, 200, "")
	}
	for range 2 {
		if got := w.ask("POST", "library/uploads/"+id+"/finish", object{}, 200, ""); got["sha256"] != hashed(data) {
			t.Fatal(got)
		}
	}
	kept, e := w.a.desk.bench.Journal.Kept(v86, "files/"+hashed(data))
	must(t, e)
	left, e := entriesOf(w.a.desk.work, uploadDir(id))
	must(t, e)
	if !bytes.Equal(kept, data) || !slices.Equal(left, []string{"done.json", "upload.json"}) {
		t.Fatal(len(kept), left)
	}

	// Each upload answers for itself, whatever is in the library by now.
	finish := func(id string, status int, code string) object {
		t.Helper()
		return w.ask("POST", "library/uploads/"+id+"/finish", nil, status, code)
	}
	done, small := id, []byte("一篇很短的合成文章")
	begin = object{"name": "small.txt", "size": len(small), "sha256": hashed(small)}
	uploads := [3]string{}
	for i := range uploads {
		uploads[i] = w.send("library/uploads", begin)["upload_id"].(string)
	}
	id = uploads[0]
	chunk(0, small[:5], 200, "")
	chunk(1, small[5:], 200, "")
	finish(id, 200, "")
	id = uploads[1]
	chunk(0, small[:5], 200, "")
	finish(id, 409, "incomplete")
	chunk(1, small[5:], 200, "")
	finish(id, 200, "")
	id = uploads[2]
	other := slices.Clone(small)
	other[3] ^= 1
	chunk(0, other, 200, "")
	finish(id, 409, "digest")
	finish(id, 409, "incomplete")
	// Another core knows what the first one took.
	w.a.desk.Close()
	w.a.desk, e = openDesk(t.Context(), w.a)
	must(t, e)
	t.Cleanup(w.a.desk.Close)
	finish(done, 200, "")
	id = uploads[0]
	finish(id, 200, "")
	if got := chunk(0, small[:5], 200, ""); fmt.Sprint(got["received"], got["bytes"]) != fmt.Sprint("[0 1] ", len(small)) {
		t.Fatal(got)
	}
	chunk(0, small[:4], 409, "conflict")
	chunk(1, other[5:4+5], 409, "conflict")
	chunk(2, small[5:], 409, "conflict")
	finish(id, 200, "")
	finish(uploads[2], 409, "incomplete")
	// It was cut off after the receipt.
	must(t, w.a.desk.place(id, "0", small[:5]))
	finish(id, 200, "")
	if left, e := entriesOf(w.a.desk.work, uploadDir(id)); e != nil || len(left) != 2 {
		t.Fatal(left, e)
	}
	must(t, os.WriteFile(filepath.Join(w.work, receiptFile(id)), []byte("{}"), 0600))
	finish(id, 409, "damaged")

	// All the bytes are there, and yet one chunk is missing.
	id = w.send("library/uploads", object{"name": "gap.txt", "size": 2, "sha256": hashed([]byte("ab"))})["upload_id"].(string)
	chunk(0, []byte("a"), 200, "")
	chunk(2, []byte("b"), 200, "")
	if no := w.ask("POST", "library/uploads/"+id+"/finish", nil, 409, "incomplete"); fmt.Sprint(no["missing"]) != "[1]" {
		t.Fatal(no)
	}
	w.ask("POST", "library/uploads/upload-none/finish", nil, 404, "not_found")
	w.ask("POST", "library/uploads/upload-none/chunks", object{"index": 0, "data": []byte("x")}, 404, "not_found")
}

func TestSearchRoutes(t *testing.T) {
	w := newWindow(t, t.TempDir())
	words := func(q string) object {
		return object{"library": "one", "discipline": "psychology", "query": q, "filters": object{}}
	}
	w.refuse("library/searches", words("reply speed"), 403, "unauthorized")
	allow(t, w.a.desk.s, v86)
	found := w.send("library/searches", words("reply speed"))
	job := found["job"].(string)
	w.refuse("library/searches", with(words("reply speed"), object{"discipline": "law"}), 409, "refused")

	// The answer is lost. Asking again finds out what became of it.
	w.n++
	lost := with(words("lost"), object{"study": v86, "request_id": fmt.Sprint("r-", w.n)})
	if got := w.ask("POST", "library/searches", lost, 200, ""); got["state"] != "unverified" {
		t.Fatal(got)
	}
	if got := list(t, w.get("library/searches"+ofV86), "searches"); len(got) != 2 || got[1].(object)["state"] != "unverified" {
		t.Fatal(got)
	}
	if got := w.ask("POST", "library/searches", lost, 200, ""); got["state"] != "finished" {
		t.Fatal(got)
	}
	if n := w.a.desk.bench.adapters["one"].(*library.Scripted).Requests(); n != 2 {
		t.Fatal("searched again:", n)
	}
	w.send("library/searches/"+job+"/screening", object{"results": []object{{"result": 0, "decision": "include", "reason": "相关"}}})
	w.refuse("library/searches/"+job+"/screening", object{"base_version": 1, "results": []object{{"result": 9, "decision": "include", "reason": "相关"}}}, 400, "bad_request")
	seen := 0
	for _, x := range list(t, w.get("library/searches"+ofV86), "searches") {
		if x := x.(object); x["job"] == job {
			seen++
			if x["screening"] == nil || fmt.Sprint(x["labels"]) != "[仅摘要]" {
				t.Fatal(x)
			}
		}
	}
	if seen != 1 {
		t.Fatal(seen)
	}

	// The record of a search says what was asked, what came, and what the provider made
	// of it. One without any of that is not shown as a search that found nothing.
	file := filepath.Join(w.work, "library", v86.Dir(), "searches", job+".json")
	good, e := os.ReadFile(file)
	must(t, e)
	record := unpack[object](t, good)
	w.forget()
	for _, x := range []object{{"filters": nil}, {"usage": nil}, {"usage": object{}}, {"not_obtained": nil}, {"results": nil}, {"provider_request_id": ""}, {"provider_request_id": nil}, {"at": "0001-01-01T00:00:00Z"}, {"job": "other"}} {
		must(t, os.WriteFile(file, raw(t, with(record, x)), 0600))
		got := w.get("library/searches" + ofV86)
		left := list(t, got, "unread")
		if len(list(t, got, "searches")) != 1 || len(left) != 1 || left[0].(object)["id"] != job || strings.Contains(fmt.Sprint(left), "reply speed") {
			t.Errorf("%v: %v", x, got)
		}
	}
	must(t, os.WriteFile(file, good, 0600))
}

// The price goes up while a search waits. What was agreed to does not cover it, and
// the provider hears nothing until the researcher accepts what it asks now.
func TestPriceChangesBeforeSending(t *testing.T) {
	w := newWindow(t, t.TempDir())
	allow(t, w.a.desk.s, v86)
	must(t, budget.Publish(w.a.desk.s, budget.Config{}, true, 1)) // each price is asked about
	database := w.a.desk.bench.adapters["one"].(*library.Scripted)
	search := object{"library": "one", "discipline": "psychology", "query": "reply speed", "filters": object{"year": "2020"}, "study": v86, "request_id": "s-1"}
	w.ask("POST", "library/searches", search, 409, "budget")
	waits := func(asks float64) object {
		t.Helper()
		got := list(t, w.get("library/searches"+ofV86), "searches")
		if len(got) != 1 || got[0].(object)["asks"] != asks || fmt.Sprint(got[0].(object)["query"].(object)["filters"]) != "map[year:2020]" {
			t.Fatal(got)
		}
		return got[0].(object)
	}
	confirm := func(id string, amount, status int, code string) {
		t.Helper()
		w.ask("POST", "budget/confirm", object{"request_id": id, "body": object{"job_id": waits(3)["job"], "amount": amount, "confirm": confirmCost}}, status, code)
	}
	confirm("c-1", 3, 200, "")
	// It is agreed to and not sent yet, also for a window that opens now.
	agreed := func(amount float64) {
		t.Helper()
		got := list(t, w.get("library/searches"+ofV86), "searches")
		if len(got) != 1 || got[0].(object)["agreed"] != amount || got[0].(object)["asks"] != nil || got[0].(object)["request_id"] != "s-1" || database.Requests() != 0 {
			t.Fatal(got, database.Requests())
		}
	}
	agreed(3)
	database.About.Price = 5
	if got := list(t, w.get("library/databases"+ofV86), "databases"); got[1].(object)["price"] != 5.0 {
		t.Fatal(got)
	}
	for range 2 {
		if w.ask("POST", "library/searches", search, 409, "budget"); database.Requests() != 0 {
			t.Fatal("sent at a price that nobody accepted")
		}
	}
	job := waits(5)["job"]
	w.ask("POST", "budget/confirm", object{"request_id": "c-2", "body": object{"job_id": job, "amount": 3, "confirm": confirmCost}}, 409, "conflict")
	w.ask("POST", "library/searches", search, 409, "budget")
	w.ask("POST", "budget/confirm", object{"request_id": "c-3", "body": object{"job_id": job, "amount": 5, "confirm": confirmCost}}, 200, "")
	agreed(5)
	if got := w.ask("POST", "library/searches", search, 200, ""); got["state"] != library.Finished || database.Requests() != 1 {
		t.Fatal(got, database.Requests())
	}
}

// The researcher draws a model, sees what a change touches, makes it and writes
// the draft of an experiment.
func TestModelRoutes(t *testing.T) {
	runs, id := fixture(t)
	w := newWindow(t, runs)
	record, e := os.ReadFile(filepath.Join(runs, id, "run.json"))
	must(t, e)
	run := object{"study": v86, "kind": "run", "id": id, "version": 0, "sha256": hashed(record)}
	column := object{"run": run, "file": "data/units.csv", "column": "y"}
	preview := func(q object) object { return with(object{"study": v86}, q) }
	w.ask("POST", "dictionary/preview-column", preview(column), 200, "")
	w.ask("POST", "dictionary/preview-column", preview(with(column, object{"column": "none"})), 400, "bad_request")

	nodes := []object{}
	for _, name := range []string{"speed", "trust", "own", "price"} {
		c := w.send("dictionary/constructs", object{"id": name, "name": name})
		nodes = append(nodes, object{"id": name, "construct": c["ref"]})
	}
	w.refuse("dictionary/constructs", object{"name": ""}, 400, "bad_request")
	w.send("dictionary/measures", object{"id": "own-y", "construct": nodes[2]["construct"], "kind": "column", "column": object{"run": run, "file": "data/units.csv", "column": "y", "variable": ""}})
	w.refuse("dictionary/measures", object{"construct": nodes[2]["construct"], "kind": "guess"}, 400, "bad_request")
	if got := list(t, w.get("dictionary/constructs"+ofV86), "constructs"); len(got) != 4 {
		t.Fatal(got)
	}
	if got := list(t, w.get("dictionary/measures"+ofV86), "objects"); len(got) != 1 {
		t.Fatal(got)
	}
	_, passage, _ := w.brought()
	w.send("dictionary/variables", object{"name": "拥有感", "definition": object{"text": "系数 -0.42", "passage": passage}})
	w.refuse("dictionary/variables", object{"name": "没有出处"}, 400, "bad_request")

	edge := func(from, to string) object {
		return object{"id": from + "-" + to, "from": from, "to": to, "expected": "-"}
	}
	first := w.send("models", object{"id": "m", "nodes": nodes[:3], "edges": []object{edge("speed", "own"), edge("speed", "trust"), edge("trust", "own")}})
	w.refuse("models", object{"id": "n", "nodes": nodes[:1], "edges": []object{edge("speed", "own")}}, 400, "bad_request")
	w.refuse("models", object{"id": "m", "nodes": nodes[:3], "edges": []object{}}, 409, "stale")

	op := object{"kind": "add_moderation", "node": nodes[3], "edge": "speed-own", "question": "价格高时会不会减弱？"}
	shown := w.ask("POST", "models/m/preview", preview(object{"base_version": 1, "op": op}), 200, "")
	w.ask("POST", "models/m/preview", preview(object{"base_version": 1, "op": with(op, object{"edge": "none"})}), 409, "refused")
	confirm := object{"base_version": 1, "op": op, "preview_sha256": shown["preview_sha256"], "rerun": []string{}, "reason": "加入价格"}
	changed := w.refuse("models/m/apply", with(confirm, object{"preview_sha256": strings.Repeat("0", 64)}), 409, "preview_stale")
	if changed["now"].(object)["preview_sha256"] != shown["preview_sha256"] {
		t.Fatal(changed)
	}
	w.send("models/m/apply", confirm)
	if got := w.refuse("models/m/apply", confirm, 409, "stale"); got["latest"].(object)["ref"].(object)["version"] != 2.0 {
		t.Fatal(got)
	}
	now := w.get("models/m" + ofV86)
	if now["latest"] != 2.0 || len(list(t, now["model"].(object), "moderations")) != 1 || now["layout"] != nil {
		t.Fatal(now)
	}
	if old := w.get("models/m" + ofV86 + "&version=1"); fmt.Sprint(old["ref"]) != fmt.Sprint(first["ref"]) || old["latest"] != 2.0 {
		t.Fatal(old)
	}
	w.ask("GET", "models/none"+ofV86, nil, 404, "not_found")
	w.ask("GET", "models/m"+ofV86+"&version=9", nil, 404, "not_found")
	if got := list(t, w.get("models/m/equations"+ofV86), "equations"); len(got) == 0 {
		t.Fatal(got)
	}
	if got := list(t, w.get("models"+ofV86), "objects"); len(got) != 1 {
		t.Fatal(got)
	}

	places := object{"speed": object{"x": 0, "y": 0}, "own": object{"x": 100, "y": 0}, "trust": object{"x": 50, "y": 80}, "price": object{"x": 50, "y": -80}}
	w.send("models/m/layout", object{"positions": places})
	w.refuse("models/m/layout", object{"positions": places}, 409, "stale")
	near := func(x, y float64) object {
		return w.ask("POST", "models/m/hit", preview(object{"at": object{"x": x, "y": y}, "threshold": 10}), 200, "")
	}
	if got := near(50, 3); got["state"] != "edge" || fmt.Sprint(got["edges"]) != "[speed-own]" {
		t.Fatal(got)
	}
	if got := near(100, 1); got["state"] != "node" {
		t.Fatal(got)
	}
	w.ask("POST", "models/m/hit", preview(object{"at": object{"x": 1, "y": 1}, "threshold": 0}), 400, "bad_request")

	if got := list(t, w.get("models/m/links"+ofV86), "links"); len(got) != 0 {
		t.Fatal(got)
	}
	w.refuse("models/m/links", object{"base_version": 2, "kind": "run", "elements": []string{"speed-own"}, "ref": run, "equation": "none"}, 400, "bad_request")
	w.refuse("models/m/links", object{"base_version": 2, "kind": "hypothesis", "elements": []string{"speed-own"}, "ref": with(run, object{"kind": "hypothesis"})}, 409, "unsupported")

	model := now["ref"].(object)
	draft := w.send("experiments", object{"id": "x", "model": model, "edges": []string{"speed-own"}, "judgment_rule": object{"text": "先查区分效度与时序", "test": "两因素相关"}, "factors": []object{{"node": "speed", "kind": "manipulated", "levels": []object{{"id": "slow", "operation": "一天后回覆", "element": "speed"}, {"id": "fast", "operation": "立即回覆", "element": "speed"}}}}})
	w.refuse("experiments", object{"model": with(model, object{"id": "none"})}, 404, "not_found")
	w.send("experiments/x/sample", object{"base_version": 1, "n": 312, "reason": "按预算"})
	w.refuse("experiments/x/sample", object{"base_version": 1, "n": 312, "reason": "按预算"}, 409, "stale")
	w.refuse("experiments/x/sample", object{"base_version": 2, "n": 0, "reason": "按预算"}, 400, "bad_request")
	w.send("experiments/x/verdict", object{"base_version": 2, "matter": "discriminant", "judgment": "untested", "reason": "还没有检验"})
	w.refuse("experiments/x/verdict", object{"base_version": 3, "matter": "discriminant", "judgment": "maybe", "reason": "x"}, 400, "bad_request")
	if got := list(t, w.get("experiments"+ofV86), "experiments")[0].(object); draft["ref"] == nil || got["experiment"].(object)["sample"] == nil {
		t.Fatal(got)
	}
}

func TestForkRoutes(t *testing.T) {
	w := newWindow(t, t.TempDir())
	nodes := []object{}
	for _, name := range []string{"x", "warm", "worth", "y"} {
		nodes = append(nodes, object{"id": name, "construct": w.send("dictionary/constructs", object{"id": name, "name": name})["ref"]})
	}
	w.send("models", object{"id": "m", "nodes": []object{nodes[0], nodes[3]}, "edges": []object{{"id": "x-y", "from": "x", "to": "y", "expected": "+"}}})
	op := object{"kind": "fork_order", "edge": "x-y", "mediators": nodes[1:3], "keep_direct": true}
	shown := w.ask("POST", "models/m/preview", object{"study": v86, "base_version": 1, "op": op}, 200, "")
	w.send("models/m/apply", object{"base_version": 1, "op": op, "preview_sha256": shown["preview_sha256"], "reason": "两个中介次序未定"})
	forks := list(t, w.get("forks"+ofV86), "forks")
	if len(forks) != 1 || len(list(t, forks[0].(object), "judgments")) != 3 {
		t.Fatal(forks)
	}
	fork := unpack[refs.Object](t, raw(t, forks[0]))
	content, e := refs.Read[causal.Fork](fork)
	must(t, e)
	order := object{"id": fork.Ref.ID, "base_version": 1, "branch": content.Branches[0].ID, "order_basis": "undetermined", "predictions": []string{"先变的是温度"}, "limits": "没有时点", "reason": "没有可查的次序"}
	w.send("forks", order)
	w.refuse("forks", order, 409, "stale")
	w.refuse("forks", with(order, object{"base_version": 2, "order_basis": "p_value"}), 400, "bad_request")
}

func TestSuggestionRoutes(t *testing.T) {
	w := newWindow(t, t.TempDir())
	_, passage, _ := w.brought()
	content := object{"passages": []object{}, "claims": []object{{"text": "助手摘出的主张", "relation": "association", "scope": object{"design": "survey"}, "strength": "weak", "measurable": "pending",
		"passages": []object{{"passage": passage, "role": "support"}}, "statistics": []object{}}}}
	submit := func(request string) string {
		t.Helper()
		o, e := w.a.desk.bench.Suggestions.Submit(v86, refs.Assistant("job-1", "main"), suggest.Submission{RequestID: request, Tool: "extract_claims", Kind: "claim", Content: raw(t, content)})
		must(t, e)
		return o.Ref.ID
	}
	id, other := submit("s-1"), submit("s-2")
	all := w.get("suggestions" + ofV86)
	if len(list(t, all, "suggestions")) != 2 || all["board"] == nil {
		t.Fatal(all)
	}
	choice := object{"selection": object{"claims": []int{0}}}
	shown := w.ask("POST", "suggestions/"+id+"/preview", with(choice, object{"study": v86}), 200, "")
	w.ask("POST", "suggestions/none/preview", with(choice, object{"study": v86}), 404, "not_found")
	adopt := with(choice, object{"suggestion_sha256": shown["suggestion"].(object)["sha256"], "preview_sha256": shown["preview_sha256"], "reason": "看过原文"})
	if no := w.refuse("suggestions/"+id+"/adopt", with(adopt, object{"preview_sha256": strings.Repeat("0", 64)}), 409, "preview_stale"); no["now"] == nil {
		t.Fatal(no)
	}
	if got := w.send("suggestions/"+id+"/adopt", adopt); len(list(t, got, "outputs")) != 1 || len(list(t, got, "decisions")) != 1 {
		t.Fatal(got)
	}
	var sha string
	for _, x := range list(t, all, "suggestions") {
		if ref := x.(object)["ref"].(object); ref["id"] == other {
			sha = ref["sha256"].(string)
		}
	}
	w.send("suggestions/"+other+"/reject", object{"suggestion_sha256": sha, "reason": "与现有主张重复"})
	w.refuse("suggestions/"+other+"/reject", object{"suggestion_sha256": strings.Repeat("0", 64), "reason": "x"}, 409, "")
}

// What an assistant suggests may quote a result as well.
func TestSuggestionQuotesResult(t *testing.T) {
	runs, id := fixture(t)
	w := newWindow(t, runs)
	_, passage, _ := w.brought()
	c, e := lineage.Open(filepath.Join(runs, id)).Coefficient()
	must(t, e)
	submit := func(request, text string) string {
		o, e := w.a.desk.bench.Suggestions.Submit(v86, refs.Assistant("job-1", "main"), suggest.Submission{RequestID: request, Tool: "extract_claims", Kind: "claim",
			Content: raw(t, object{"passages": []object{}, "claims": []object{{"text": text, "relation": "association", "scope": object{"design": "survey"}, "strength": "weak", "measurable": "pending",
				"passages": []object{{"passage": passage, "role": "support"}}, "statistics": []object{}}}})})
		must(t, e)
		return o.Ref.ID
	}
	choice := object{"study": v86, "selection": object{"claims": []int{0}}}
	plain := submit("s-1", "助手摘出的主张")
	w.get("suggestions" + ofV86)
	w.ask("POST", "suggestions/"+plain+"/preview", choice, 200, "")
	if got := w.surfaces(v86); len(got) != 0 {
		t.Fatal("nothing was quoted:", got)
	}
	quoting := submit("s-2", "本研究的系数约为 "+rounded(figures{estimate: c.Estimate}))
	w.ask("POST", "suggestions/"+quoting+"/preview", choice, 200, "")
	if got := w.surfaces(v86); !slices.Equal(got, []string{"task"}) {
		t.Fatal(got)
	}
	must(t, os.RemoveAll(filepath.Join(w.work, "sessions", v86.Dir())))
	must(t, os.MkdirAll(filepath.Join(w.work, "sessions", v86.Dir(), "activity.jsonl"), 0700))
	w.a.desk.bench.Shown = OpenShownLog(runs, w.work)
	w.ask("GET", "suggestions"+ofV86, nil, 503, "unrecorded")
	w.ask("POST", "suggestions/"+quoting+"/preview", choice, 503, "unrecorded")
	w.ask("POST", "suggestions/"+plain+"/preview", choice, 200, "")
}

// Whatever quotes a result is only given to the researcher once that is written
// down: the answer to an adoption, the same answer again, what there is now where
// somebody was faster, and every version that says it.
func TestAnswersQuoteResult(t *testing.T) {
	runs, id := fixture(t)
	w := newWindow(t, runs)
	source, passage, _ := w.brought()
	c, e := lineage.Open(filepath.Join(runs, id)).Coefficient()
	must(t, e)
	said := rounded(figures{estimate: c.Estimate})
	words := "本研究的系数约为 " + said
	o, e := w.a.desk.bench.Suggestions.Submit(v86, refs.Assistant("job-1", "main"), suggest.Submission{RequestID: "s-1", Tool: "extract_claims", Kind: "claim",
		Content: raw(t, object{"passages": []object{}, "claims": []object{{"text": words, "relation": "association", "scope": object{"design": "survey"}, "strength": "weak", "measurable": "pending",
			"passages": []object{{"passage": passage, "role": "support"}}, "statistics": []object{}}}})})
	must(t, e)
	choice := object{"study": v86, "selection": object{"claims": []int{0}}}
	shown := w.ask("POST", "suggestions/"+o.Ref.ID+"/preview", choice, 200, "")
	log := filepath.Join(w.work, "sessions", v86.Dir())
	// again begins the log anew, or puts something there that nobody can write to.
	again := func(writable bool) {
		must(t, os.RemoveAll(log))
		if !writable {
			must(t, os.MkdirAll(filepath.Join(log, "activity.jsonl"), 0700))
		}
		w.a.desk.bench.Shown = OpenShownLog(runs, w.work)
	}
	answer := func(path string, body object) (int, string) {
		if body == nil {
			got := call(w.a, "GET", "/v1/"+path, nil)
			return got.Code, got.Body.String()
		}
		got := call(w.a, "POST", "/v1/"+path, raw(t, body))
		return got.Code, got.Body.String()
	}
	// quotes asks three times: twice while nobody can write that down, and once after.
	quotes := func(name, path string, body object, status int) {
		t.Helper()
		again(false)
		for range 2 {
			if code, text := answer(path, body); code != 503 || !strings.Contains(text, `"unrecorded"`) || strings.Contains(text, said) {
				t.Errorf("%s gives it unrecorded: %d %.400s", name, code, text)
			}
		}
		again(true)
		if code, text := answer(path, body); code != status || !strings.Contains(text, said) {
			t.Errorf("%s: %d %.400s", name, code, text)
		} else if at := w.surfaces(v86); !slices.Equal(at, []string{"task"}) {
			t.Errorf("%s is not written down: %v", name, at)
		}
	}

	adopt := with(choice, object{"request_id": "adopt", "suggestion_sha256": o.Ref.SHA256, "preview_sha256": shown["preview_sha256"], "reason": "看过原文"})
	path := "suggestions/" + o.Ref.ID
	quotes("a stale preview", path+"/adopt", with(adopt, object{"request_id": "other", "preview_sha256": strings.Repeat("0", 64)}), 409)
	quotes("an adoption", path+"/adopt", adopt, 200)
	var found []object
	for _, x := range list(t, w.get("library/claims"+ofV86), "claims") {
		if strings.Contains(string(raw(t, x)), said) {
			found = append(found, x.(object)["ref"].(object))
		}
	}
	if decided := list(t, w.get("research-decisions"+ofV86), "decisions"); len(found) != 1 || found[0]["version"] != 1.0 || len(decided) != 1 {
		t.Fatalf("one adoption made %v and %d decisions", found, len(decided))
	}
	claim := found[0]["id"].(string)
	target := object{"study": v86, "request_id": "stale", "id": claim, "base_version": 0, "text": "别的", "relation": "association", "scope": object{"design": "survey"}, "strength": "weak", "measurable": "pending",
		"passages": []object{{"ref": passage, "role": "support"}}, "statistics": []object{}}
	quotes("a stale target", "library/claims", target, 409)
	quotes("the claims", "library/claims"+ofV86, nil, 200)
	quotes("an old version", "library/claims"+ofV86+"&id="+claim+"&version=1", nil, 200)
	quotes("a claim", "library/claims", with(target, object{"request_id": "mine", "id": "mine", "text": words}), 200)
	quotes("a claim that is adopted", "library/claims/mine/adopt", object{"study": v86, "request_id": "yes", "base_version": 1, "reason": "看过原文"}, 200)
	quotes("an idea", "ideas", object{"study": v86, "request_id": "idea", "text": words, "anchor": source}, 200)
	quotes("the ideas", "ideas"+ofV86, nil, 200)
	quotes("a start", "starts", object{"study": v86, "request_id": "start", "kind": "question", "original": words}, 200)
	quotes("the starts", "starts"+ofV86, nil, 200)

	// Without the log, the start of this study is held back, and those of others are not.
	begin := object{"study": object{"id": "other", "synthetic": true}, "request_id": "other", "kind": "question", "original": "别的问题"}
	w.ask("POST", "starts", begin, 200, "")
	again(false)
	code, text := answer("starts", nil)
	if code != 200 || strings.Contains(text, said) {
		t.Errorf("%d %.400s", code, text)
	}
	got := unpack[object](t, []byte(text))
	if open, held := list(t, got, "studies"), list(t, got, "unread"); len(open) != 1 || open[0].(object)["text"] != "别的问题" ||
		len(held) != 1 || !reflect.DeepEqual(held[0].(object)["study"], object{"id": "v86", "synthetic": true}) || held[0].(object)["code"] != "unrecorded" {
		t.Errorf("%.400s", text)
	}
	again(true)
	if code, text = answer("starts", nil); code != 200 || !strings.Contains(text, said) || !strings.Contains(text, `"unread":[]`) || !slices.Equal(w.surfaces(v86), []string{"task"}) {
		t.Errorf("%d %.400s", code, text)
	}

	// The draft of a task may quote it too, and so may what somebody else saved first.
	saveJSON(t, filepath.Join(w.work, "tasks", "t-1", "task.json"), object{"id": "t-1", "study": "v86"})
	draft := func(request, text string) object {
		return object{"request_id": request, "body": object{"draft_id": "d-1", "task_id": "t-1", "base_version": 0, "by": "researcher", "content": object{"text": text}}}
	}
	quotes("a draft", "drafts", draft("one", words), 200)
	quotes("a stale draft", "drafts", draft("two", "别的"), 409)
	quotes("the drafts", "drafts", nil, 200)
	quotes("the drafts of a task", "drafts?task=t-1", nil, 200)
	quotes("the versions of a draft", "drafts/d-1", nil, 200)

	// The events have the drafts as well. The window goes by their numbers, so it gets
	// those, and none of the content.
	again(false)
	if code, text := answer("events", nil); code != 200 || strings.Contains(text, said) || !strings.Contains(text, `"t-1"`) {
		t.Errorf("%d %.400s", code, text)
	}
	again(true)
	if code, text := answer("events", nil); code != 200 || !strings.Contains(text, said) || !slices.Equal(w.surfaces(v86), []string{"task"}) {
		t.Errorf("%d %.400s %v", code, text, w.surfaces(v86))
	}
}

// A direction can name the record of a search. A search has no later versions, so its
// reference says version 0. One that is wrong in any place names nothing.
func TestDirectionNamesASearch(t *testing.T) {
	w := newWindow(t, t.TempDir())
	allow(t, w.a.desk.s, v86)
	found := w.send("library/searches", object{"library": "one", "discipline": "psychology", "query": "reply speed", "filters": object{}})
	search := found["record"].(object)["ref"].(object)
	start := w.send("starts", object{"kind": "phenomenon", "original": "有人抱怨", "phenomenon": object{"scene": "选择页", "falsifiers": []string{"自行选择也抱怨"}}})["ref"]
	w.send("directions", object{"id": "d", "phenomenon": start, "explanations": []object{{"id": "x", "text": "自主"}}, "stop_when": "没有纪录", "searched": []object{search}})
	reads := func() {
		t.Helper()
		got := w.get("directions" + ofV86)
		if all := list(t, got, "directions"); len(all) != 1 || len(list(t, got, "unread")) != 0 || search["version"] != 0.0 || !reflect.DeepEqual(all[0].(object)["content"].(object)["searched"], []any{search}) {
			t.Fatal(got)
		}
	}
	reads()
	w.forget()
	file := filepath.Join(w.work, "directions", v86.Dir(), "d/v1.json")
	old, e := os.ReadFile(file)
	must(t, e)
	whole := unpack[object](t, old)
	for name, x := range map[string]object{"no id": {"id": ""}, "no digest": {"sha256": ""}, "no study": {"study": nil}, "a study without a name": {"study": object{"id": "", "synthetic": true}},
		"a study that may be real": {"study": object{"id": "v86"}}, "a version": {"version": 1}, "another kind": {"kind": "start"}} {
		must(t, os.WriteFile(file, raw(t, with(whole, object{"searched": []any{with(search, x)}})), 0600))
		got := w.get("directions" + ofV86)
		if left := list(t, got, "unread"); len(list(t, got, "directions")) != 0 || len(left) != 1 || left[0].(object)["id"] != "d" {
			t.Errorf("%s: %v", name, got)
		}
		w.ask("GET", "directions"+ofV86+"&id=d", nil, 409, "damaged")
	}
	must(t, os.WriteFile(file, raw(t, whole), 0600)) // written like the others, only without anything wrong
	reads()
}

// What cannot be read is named in a list. The others are still there, and no count
// or judgement passes over it.
func TestListsNameWhatIsUnread(t *testing.T) {
	w := newWindow(t, t.TempDir())
	if got := w.get("library/sources" + ofV86); got["works"].(object)["articles"] != 0.0 || len(list(t, got, "unread")) != 0 {
		t.Fatal(got)
	}
	source, _, _ := w.brought()
	w.send("library/sources", object{"id": "b", "title": "预印本", "edition": "preprint", "file": object{"sha256": hashed([]byte(articleText)), "kind": "text"}, "relations": []object{{"kind": "preprint_of", "source": source}}})
	w.send("library/passages", object{"id": "q", "source": source, "loc": object{"page": 1, "paragraph": 1}, "quote": "第一段", "span": []int{0, 3}})
	start := w.send("starts", object{"kind": "phenomenon", "original": "有人抱怨", "phenomenon": object{"scene": "选择页", "falsifiers": []string{"自行选择也抱怨"}}})["ref"].(object)
	adopted := w.send("library/claims/c/adopt", object{"base_version": 1, "reason": "看过原文"})["ref"].(object)
	for _, id := range []string{"d", "e"} {
		w.send("ideas", object{"id": id, "text": "想法 " + id, "anchor": start})
		w.send("directions", object{"id": id, "phenomenon": start, "explanations": []object{{"id": "x", "text": "自主", "predictions": []object{{"observation": "o", "expected": "+"}}}, {"id": "y", "text": "隐私", "predictions": []object{{"observation": "o", "expected": "-"}}}},
			"observations": []object{{"id": "o", "text": "恢复选择后抱怨减少", "measurable": "yes"}}, "next_test": object{"what": "恢复选择", "cost": "低", "observations": []string{"o"}}, "stop_when": "没有纪录", "searched": []string{"合成数据库"}})
	}
	w.send("directions/d/evidence", object{"base_version": 1, "observation": "o", "ref": adopted, "parts": object{"passages": []int{0}}, "favors": "x", "reason": "引文支持"})

	w.forget()
	at := func(top, file string) string { return filepath.Join(w.work, top, v86.Dir(), file) }
	// One that lacks anything it was saved with is damaged. It is no object that
	// has nothing to say about that.
	for _, c := range []struct {
		file, path, lists, id string
		open                  int
		never                 []string // null
		odd                   []object // instead of what it was saved with
	}{
		{at("library", "sources/b/v1.json"), "library/sources", "sources", "b", 1, []string{"title", "file", "doi"}, nil},
		{at("library", "passages/q/v1.json"), "library/passages", "passages", "q", 1, nil, nil},
		{at("library", "claims/c/v2.json"), "library/claims", "claims", "c", 0, []string{"passages", "statistics"}, []object{{"constructs": []any{nil}}, {"constructs": []any{" "}}}},
		{at("ideas", "d/v1.json"), "ideas", "objects", "d", 1, nil, []object{{"anchor": with(start, object{"study": nil})}}},
		{at("directions", "e/v1.json"), "directions", "directions", "e", 1, []string{"explanations", "observations", "searched"}, []object{
			{"searched": []any{}}, {"searched": []any{nil}}, {"searched": []any{"合成数据库", nil}}, {"searched": []any{" "}}, {"searched": []any{object{}}}, {"searched": []any{start}}}},
		{at("starts", "v1.json"), "starts", "objects", "start", 0, []string{"wordings"}, nil},
	} {
		old, e := os.ReadFile(c.file)
		must(t, e)
		whole := unpack[object](t, old)
		bad := map[string]object{"nothing": {}}
		for name := range whole {
			less := maps.Clone(whole)
			delete(less, name)
			bad["no "+name] = less
		}
		for _, name := range c.never {
			bad["null "+name] = with(whole, object{name: nil})
		}
		for _, x := range c.odd {
			bad[string(raw(t, x))] = with(whole, x)
		}
		for name, content := range bad {
			must(t, os.WriteFile(c.file, raw(t, content), 0600))
			got := w.get(c.path + ofV86)
			left := list(t, got, "unread")
			if len(list(t, got, c.lists)) != c.open || len(left) != 1 || left[0].(object)["id"] != c.id || strings.Contains(fmt.Sprint(left), "预印本") {
				t.Errorf("%s of %s: %v", name, c.path, got)
			}
			if c.lists == "sources" && got["works"] != nil {
				t.Errorf("%s of a source is counted: %v", name, got["works"])
			}
			if w.ask("GET", c.path+ofV86+"&id="+c.id, nil, 409, "damaged"); c.path == "starts" {
				if all := w.get("starts"); len(list(t, all, "studies")) != 0 || len(list(t, all, "unread")) != 1 {
					t.Errorf("%s: %v", name, all)
				}
			}
		}
		must(t, os.WriteFile(c.file, old, 0600))
	}
	for name, c := range map[string]struct {
		files       []string
		text        string
		path, lists string
		left, open  []string
		works       any
	}{
		"the log of a source":       {[]string{at("library", "sources/a/status.jsonl")}, "x\ny\n", "library/sources", "sources", []string{"a"}, []string{"b"}, nil},
		"a source without content":  {[]string{at("library", "sources/b/v1.json")}, "null", "library/sources", "sources", []string{"b"}, []string{"a"}, nil},
		"a source that is cut off":  {[]string{at("library", "sources/b/v1.json")}, `{"title":`, "library/sources", "sources", []string{"b"}, []string{"a"}, nil},
		"every source":              {[]string{at("library", "sources/a/v1.json"), at("library", "sources/b/v1.json")}, "null", "library/sources", "sources", []string{"a", "b"}, []string{}, nil},
		"a passage":                 {[]string{at("library", "passages/p/v1.json")}, "null", "library/passages", "passages", []string{"p"}, []string{"q"}, nil},
		"what a claim quotes":       {[]string{at("library", "passages/p/v1.json")}, "null", "library/claims", "claims", []string{"c"}, []string{}, nil},
		"the evidence of direction": {[]string{at("library", "claims/c/v2.json")}, "null", "directions", "directions", []string{"d"}, []string{"e"}, nil},
		"an idea":                   {[]string{at("ideas", "d/v1.json")}, "null", "ideas", "objects", []string{"d"}, []string{"e"}, nil},
		"the start":                 {[]string{at("starts", "v1.json")}, "null", "starts", "objects", []string{"start"}, []string{}, nil},
	} {
		t.Run(name, func(t *testing.T) {
			for _, file := range c.files {
				old, e := os.ReadFile(file)
				must(t, os.WriteFile(file, []byte(c.text), 0600))
				defer func() {
					if e == nil {
						must(t, os.WriteFile(file, old, 0600))
					} else {
						must(t, os.Remove(file))
					}
				}()
			}
			got := w.get(c.path + ofV86)
			open, left := []string{}, []string{}
			for _, x := range list(t, got, c.lists) {
				open = append(open, x.(object)["ref"].(object)["id"].(string))
			}
			for _, x := range list(t, got, "unread") {
				x := x.(object)
				left = append(left, x["id"].(string))
				if x["code"] == "" || x["message"] == "" || strings.Contains(fmt.Sprint(x["message"]), w.work) {
					t.Error(x)
				}
			}
			if !slices.Equal(open, c.open) || !slices.Equal(left, c.left) || !reflect.DeepEqual(got["works"], c.works) {
				t.Errorf("%v %v %v", open, left, got["works"])
			}
			// Whoever asks for that one gets no empty list.
			if got := call(w.a, "GET", "/v1/"+c.path+ofV86+"&id="+c.left[0], nil); got.Code < 400 {
				t.Errorf("%d %s", got.Code, got.Body.String())
			}
			// Whoever asks for another one gets no wrong count with it.
			if len(c.open) > 0 {
				if got := w.get(c.path + ofV86 + "&id=" + c.open[0]); !reflect.DeepEqual(got["works"], c.works) {
					t.Error(got["works"])
				}
			}
		})
	}
}

// A page whose text is damaged or gone is not a page that does not exist.
func TestPageWithoutItsText(t *testing.T) {
	w := newWindow(t, t.TempDir())
	w.brought()
	page := "library/sources/a/pages/1" + ofV86 + "&part=text"
	files, e := filepath.Glob(filepath.Join(w.work, "library", v86.Dir(), "text", "*.json"))
	must(t, e)
	if len(files) != 1 {
		t.Fatal(files)
	}
	whole, e := os.ReadFile(files[0])
	must(t, e)
	for _, part := range []string{"text", "image"} { // a page beyond the last one is not there, and nothing is wrong
		w.ask("GET", strings.Replace(strings.Replace(page, "pages/1", "pages/2", 1), "part=text", "part="+part, 1), nil, 404, "not_found")
	}
	w.ask("GET", strings.Replace(page, "part=text", "part=image", 1), nil, 404, "not_found") // a plain text has no pictures
	write := func(text string) func() error {
		return func() error { return os.WriteFile(files[0], []byte(text), 0600) }
	}
	no := unpack[object](t, whole)
	delete(no, "pages")
	for _, spoil := range []func() error{write("{"), write(string(raw(t, no))), write(string(raw(t, with(no, object{"pages": []any{}})))), func() error { return os.Remove(files[0]) }} {
		must(t, spoil())
		for _, part := range []string{"text", "image"} {
			if got := w.ask("GET", strings.Replace(page, "part=text", "part="+part, 1), nil, 409, "damaged")["error"].(object); !strings.Contains(got["message"].(string), "不完整") {
				t.Error(got)
			}
		}
	}
}

// A damaged line of the reviews, or a damaged decision, is named. The others are
// still there, but nothing is settled by a log that is not whole.
func TestLogsNameWhatIsUnread(t *testing.T) {
	w := newWindow(t, t.TempDir())
	_, passage, _ := w.brought()
	w.send("library/claims", object{"id": "e", "text": "另一条", "relation": "association", "scope": object{"design": "survey"}, "strength": "weak", "measurable": "pending", "passages": []object{{"ref": passage, "role": "support"}}})
	for _, id := range []string{"c", "e"} {
		w.send("library/claims/"+id+"/adopt", object{"base_version": 1, "reason": "看过原文"})
	}
	w.send("library/sources/a/status", object{"status": "corrected", "reason": "系数更正", "affected": object{"passages": []object{passage}}})
	reviews := list(t, w.get("library/reviews"+ofV86), "reviews")
	decisions := list(t, w.get("research-decisions"+ofV86), "decisions")
	if len(reviews) != 2 || len(decisions) != 2 {
		t.Fatal(reviews, decisions)
	}
	ask := func(path, key, id string) object {
		t.Helper()
		got := w.get(path + ofV86)
		left := list(t, got, "unread")
		if len(list(t, got, key)) != 1 || len(left) != 1 || left[0].(object)["id"] != id || left[0].(object)["message"] == "" {
			t.Errorf("%s: %v", path, got)
		}
		return got
	}

	log := filepath.Join(w.work, "library", v86.Dir(), "reviews.jsonl")
	whole, e := os.ReadFile(log)
	must(t, e)
	second := strings.SplitAfter(string(whole), "\n")[1]
	settle := object{"target": reviews[1].(object)["target"], "base_seq": 2, "settles": []int{2}, "state": "revised", "keep": object{}, "reason": "要改写"}
	first := unpack[object](t, []byte(strings.SplitAfter(string(whole), "\n")[0]))
	damaged := []string{"{", "null", `{"seq":1}`, `{"seq":7,"kind":"opened"}`}
	for _, change := range []object{{"target": nil}, {"state": nil}, {"state": "fine"}, {"kind": "lost"}, {"correction": nil}, {"extra": 1}} {
		damaged = append(damaged, string(raw(t, with(first, change))))
	}
	for _, line := range damaged {
		must(t, os.WriteFile(log, []byte(line+"\n"+second), 0600))
		if got := ask("library/reviews", "reviews", "1"); list(t, got, "reviews")[0].(object)["seq"] != 2.0 {
			t.Error(line, got)
		}
		w.refuse("library/reviews", settle, 409, "damaged")
	}

	bad := decisions[0].(object)["ref"].(object)["id"].(string)
	files, e := filepath.Glob(filepath.Join(w.work, "*", v86.Dir(), bad+".json"))
	must(t, e)
	if len(files) != 1 {
		t.Fatal(files)
	}
	written, e := os.ReadFile(files[0])
	must(t, e)
	decided := unpack[object](t, written)
	texts := []string{"{", "null", "{}", `{"kind":"claim_adopt"}`, string(raw(t, with(decided, object{"extra": 1}))), string(raw(t, with(decided, object{"kind": "lost"}))), string(raw(t, with(decided, object{"target": object{}})))}
	for name := range decided {
		one := maps.Clone(decided)
		delete(one, name)
		texts = append(texts, string(raw(t, one)))
		if name != "value" && name != "supersedes" { // these are null as they were written
			texts = append(texts, string(raw(t, with(decided, object{name: nil}))))
		}
	}
	texts = append(texts, string(raw(t, with(decided, object{"supersedes": ""}))), string(raw(t, with(decided, object{"at": "0001-01-01T00:00:00Z"}))),
		string(raw(t, with(decided, object{"by": object{"job": "job-1", "seat": "seat-1"}}))))
	target := decided["target"].(object)
	for name := range target {
		less := maps.Clone(target)
		delete(less, name)
		for _, x := range []object{less, with(target, object{name: nil})} {
			texts = append(texts, string(raw(t, with(decided, object{"target": x}))), string(raw(t, with(decided, object{"basis": []any{x}}))))
		}
	}
	for _, x := range []object{{"version": 0}, {"version": -1}, {"sha256": "x"}, {"study": object{"id": "other", "synthetic": true}}} {
		texts = append(texts, string(raw(t, with(decided, object{"target": with(target, x)}))), string(raw(t, with(decided, object{"basis": []any{with(target, x)}}))))
	}
	for _, x := range []any{object{}, nil, "x"} {
		texts = append(texts, string(raw(t, with(decided, object{"basis": []any{x}}))))
	}
	if len(texts) != 7+8+6+3+20+8+3 || decided["value"] != nil || decided["supersedes"] != nil {
		t.Fatal(len(texts), decided)
	}
	for _, text := range texts {
		must(t, os.WriteFile(files[0], []byte(text), 0600))
		if got := ask("research-decisions", "decisions", bad); strings.Contains(fmt.Sprint(got["unread"]), "看过原文") {
			t.Error("the reason is told:", got)
		}
	}
	must(t, os.WriteFile(files[0], written, 0600))
	if got := w.get("research-decisions" + ofV86); len(list(t, got, "decisions")) != 2 || len(list(t, got, "unread")) != 0 {
		t.Error(got)
	}

	// Half a line may be another correction.
	must(t, os.WriteFile(log, append(slices.Clone(whole), `{"seq":3,"kind"`...), 0600))
	got := w.get("library/reviews" + ofV86)
	if left := list(t, got, "unread"); len(list(t, got, "reviews")) != 2 || len(left) != 1 || left[0].(object)["id"] != "3" || got["due"] != nil {
		t.Error(got)
	}
	w.refuse("library/reviews", settle, 409, "damaged")
}

// The core says what may be kept of a claim that waits, how a source stands after
// all that was said about it, and which numbers a quote has. The window only shows it.
func TestCoreJudges(t *testing.T) {
	w := newWindow(t, t.TempDir())
	source, passage, _ := w.brought()
	quote := func(id, words string, paragraph, from int) object {
		return w.send("library/passages", object{"id": id, "source": source, "loc": object{"page": 1, "paragraph": paragraph}, "quote": words, "span": []int{from, from + len([]rune(words))}})["ref"].(object)
	}
	other := quote("q", "说明样本", 1, 3)
	got := w.get("library/passages/p/numbers" + ofV86 + "&version=1")
	if n := list(t, got, "numbers"); len(n) != 1 || fmt.Sprint(n[0]) != "map[percent:false span:[3 8] value:-0.42]" || len(list(t, got, "intervals")) != 0 {
		t.Fatal(got)
	}
	w.ask("GET", "library/passages/p/numbers"+ofV86+"&version=9", nil, 404, "not_found")
	w.ask("GET", "library/passages/none/numbers"+ofV86, nil, 404, "not_found")

	w.send("library/claims", object{"id": "d", "text": "两处依据", "relation": "association", "scope": object{"design": "survey"}, "strength": "weak", "measurable": "pending",
		"passages":   []object{{"ref": passage, "role": "support"}, {"ref": other, "role": "support"}},
		"statistics": []object{{"kind": "coef", "value": "-0.42", "unit": "raw", "passage": passage, "value_span": []int{3, 8}}}})
	w.send("library/claims/d/adopt", object{"base_version": 1, "reason": "看过原文"})
	standing := func() string {
		x := list(t, w.get("library/sources"+ofV86), "sources")[0].(object)["standing"].(object)
		out := fmt.Sprint(x["state"], " ", x["restored"])
		for _, p := range list(t, x, "places") {
			p := p.(object)
			out += fmt.Sprint(", ", p["page"], ".", p["paragraph"], " ", p["state"])
		}
		return out
	}
	if got := standing(); got != "active false" {
		t.Error(got)
	}
	if due := list(t, w.get("library/reviews"+ofV86), "due"); len(due) != 0 {
		t.Error(due)
	}
	w.send("library/sources/a/status", object{"status": "retracted", "reason": "两处撤回", "affected": object{"passages": []object{passage, other}}})
	w.send("library/sources/a/status", object{"status": "active", "reason": "一处恢复", "affected": object{"passages": []object{other}}})
	if got := standing(); got != "retracted true, 1.1 active, 1.2 retracted" {
		t.Error(got)
	}
	due := list(t, w.get("library/reviews"+ofV86), "due")
	if len(due) != 1 {
		t.Fatal(due)
	}
	x := due[0].(object)
	if x["target"].(object)["id"] != "d" || x["problem"] != "" || fmt.Sprint(x["settles"], x["with"]) != "[1] [0]" ||
		fmt.Sprint(x["passages"]) != "[map[ok:false reasons:[passage_affected]] map[ok:true reasons:[]]]" || fmt.Sprint(x["statistics"]) != "[map[ok:false reasons:[passage_affected]]]" {
		t.Error(x)
	}
}

// A line of a source that lacks something may be a withdrawal, so the source is
// named as unread and counts nowhere.
func TestIncompleteCorrection(t *testing.T) {
	w := newWindow(t, t.TempDir())
	source, _, _ := w.brought()
	w.send("library/sources", object{"id": "b", "title": "别的文章", "edition": "preprint", "file": object{"sha256": hashed([]byte(articleText)), "kind": "text"}})
	w.send("library/sources/a/status", object{"status": "retracted", "reason": "合成撤稿理由", "target": source, "affected": "all"})
	file := filepath.Join(w.work, "library", v86.Dir(), "sources", "a", "status.jsonl")
	line, e := os.ReadFile(file)
	must(t, e)
	whole := unpack[object](t, line)
	without := maps.Clone(whole)
	delete(without, "affected")
	place := func(source, file string) object {
		return with(whole, object{"affected": []any{object{"source": source, "file": object{"sha256": file, "kind": "text"}, "page": 1, "paragraph": 1, "cell": []int{0, 0, 0}}}})
	}
	for name, c := range map[string]struct {
		line object
		ok   bool
	}{
		"as it was written": {whole, true}, "affected is null": {with(whole, object{"affected": nil}), false}, "affected is empty": {with(whole, object{"affected": []any{}}), false},
		"affected is not there": {without, false}, "an affected place is null": {with(whole, object{"affected": []any{nil}}), false},
		"it reaches no version": {with(whole, object{"through": 0}), false}, "there is no time": {with(whole, object{"at": nil}), false},
		"nobody knows the state": {with(whole, object{"status": "lost"}), false}, "there is an unknown member": {with(whole, object{"extra": 1}), false},
		"a place of its own": {place("a", hashed([]byte(articleText))), true}, "a place of another source": {place("b", hashed([]byte(articleText))), false},
		"a place of a file that it never had": {place("a", hashed([]byte("别的文件"))), false}, "a version that is not there": {with(whole, object{"through": 2}), false},
	} {
		must(t, os.WriteFile(file, append(raw(t, c.line), '\n'), 0600))
		got := w.get("library/sources" + ofV86)
		ids := func(of string) (out []string) {
			for _, x := range list(t, got, of) {
				x := x.(object)
				if ref, ok := x["ref"].(object); ok {
					x = ref
				}
				out = append(out, x["id"].(string))
			}
			return out
		}
		if c.ok {
			if !slices.Equal(ids("sources"), []string{"a", "b"}) || len(ids("unread")) != 0 || got["works"] == nil {
				t.Errorf("%s: %v", name, got)
			}
			continue
		}
		if !slices.Equal(ids("sources"), []string{"b"}) || !slices.Equal(ids("unread"), []string{"a"}) || got["works"] != nil || strings.Contains(fmt.Sprint(got["unread"]), "合成撤稿理由") {
			t.Errorf("%s: %v", name, got)
		}
		w.ask("GET", "library/sources"+ofV86+"&id=a", nil, 409, "damaged")
		// What quotes the source does not pass for sound either.
		if got = w.get("library/claims" + ofV86); !slices.Equal(ids("unread"), []string{"c"}) {
			t.Errorf("%s: %v", name, got)
		}
	}
}

// The longest id that the core allows goes all the way.
func TestLongestStudy(t *testing.T) {
	w := newWindow(t, t.TempDir())
	id := "A." + strings.Repeat("b_", 99)
	study, of := object{"id": id, "synthetic": false}, "?study="+id+"&synthetic=false"
	write := func(path string, body object) {
		w.n++
		w.ask("POST", path, with(object{"study": study, "request_id": fmt.Sprint("r-", w.n)}, body), 200, "")
	}
	write("starts", object{"kind": "question", "original": "回复会影响录用吗？"})
	got := list(t, w.get("starts"+of), "objects")[0].(object)
	if got["ref"].(object)["version"] != 1.0 || got["content"].(object)["original"] != "回复会影响录用吗？" {
		t.Fatal(got)
	}
	write("starts", object{"base_version": 1, "kind": "question", "original": "回复会影响录用吗？", "question": object{"subject": "应聘者"}})
	write("starts/"+id+"/files", object{"base_version": 2, "files": []object{{"name": "a.csv", "bytes": 1, "sha256": hashed([]byte("a"))}}})
	got = list(t, w.get("starts"+of), "objects")[0].(object)
	if got["ref"].(object)["version"] != 3.0 || len(got["content"].(object)["data"].([]any)) != 1 {
		t.Error(got)
	}
	if all := list(t, w.get("starts"), "studies"); len(all) != 1 {
		t.Error(all)
	}
	if got := w.get("policy/" + id + "?synthetic=false"); got["version"] != 0.0 {
		t.Error(got)
	}
	w.get("session/" + id + "?synthetic=false")
	w.get("budget" + of)
	w.get("channels" + of)
	w.ask("GET", "policy/"+id+"b?synthetic=false", nil, 404, "not_found")
}

// A route is either about one study, which its answer is searched for, or somebody
// thought about what its answer may quote.
func TestEveryAnswerIsSearched(t *testing.T) {
	others := map[string]string{
		"POST anchors/resolve": "the text of a record", "POST discussions": "its study",
		"POST library/uploads/*/chunks": "no text", "POST library/uploads/*/finish": "no text",
		"GET history": "the study of its object",
		"GET starts":  "each study", "GET ideas": "each study",
		"GET tasks": "each task", "POST tasks": "its study", "POST delegations": "its study", "POST channels/*/ideas": "no text",
		"GET jobs": "each job", "GET jobs/*": "each job", "POST jobs/*/stop": "each job", "POST jobs/*/pause": "each job", "POST jobs/*/resume": "each job",
		"POST jobs/*/review": "each job", "POST jobs/*/resolve": "each job", "POST budget/confirm": "each job",
		"GET policy/*": "no text", "POST policy/*": "no text", "GET grant-objects/*": "no text", "GET budget": "no text", "POST budget": "no text",
		"GET channels": "no text", "POST channels/*/probe": "no text", "POST channels/*/capability": "no text", "GET code-grants/*": "no text", "GET acceptance": "no text",
		"GET code-changes/*": "any study", "GET drafts": "each draft", "GET drafts/*": "its task", "POST drafts": "its task", "GET egress/*": "its study",
	}
	work, e := os.OpenRoot(t.TempDir())
	must(t, e)
	defer work.Close()
	// These ask for the study.
	studies := slices.Concat(libraryRoutes, modelRoutes, decisionRoutes, newsRoutes, []route{{"GET", "notes", nil}, {"POST", "notes", nil}, {"GET", "discussions", nil}})
	known := map[string]bool{}
	for _, x := range routes {
		name := x.method + " " + x.path
		known[name] = true
		target, body := "/v1/"+x.path, ""
		if slices.ContainsFunc(studies, func(y route) bool { return y.path == x.path && y.method == x.method }) {
			if x.method == "GET" {
				target += ofV86
			} else {
				body = `{"study":{"id":"v86","synthetic":true}}`
			}
		}
		_, one := (&visit{desk: &desk{work: work}, r: httptest.NewRequest(x.method, target, nil), path: x.path, id: "none", body: []byte(body)}).about()
		if others[name] == "" && !one {
			t.Errorf("nobody said what %s may quote", name)
		}
	}
	for name := range others {
		if !known[name] {
			t.Errorf("there is no %s", name)
		}
	}
}

// Only the window of the researcher gets anywhere. Another caller, such as an
// assistant, is stopped before the route is looked up, and nothing changes.
func TestBenchRoutesNeedTheWindow(t *testing.T) {
	w := newWindow(t, t.TempDir())
	before := snapshot(t, w.work)
	for _, x := range slices.Concat(libraryRoutes, modelRoutes) {
		path := "/v1/" + strings.ReplaceAll(x.path, "*", "a")
		for _, auth := range []string{"", "Bearer wrong"} {
			q := httptest.NewRequest(x.method, path, strings.NewReader(`{}`))
			q.Host = host
			if auth != "" {
				q.Header.Set("Authorization", auth)
			}
			got := httptest.NewRecorder()
			w.a.ServeHTTP(got, q)
			if got.Code != 401 {
				t.Errorf("%s %s with %q: %d", x.method, path, auth, got.Code)
			}
		}
		// With the token it is there.
		if got := call(w.a, x.method, path, nil); got.Code == 401 || strings.Contains(got.Body.String(), "internal") {
			t.Errorf("%s %s: %d %s", x.method, path, got.Code, got.Body.String())
		}
	}
	if !maps.Equal(before, snapshot(t, w.work)) {
		t.Fatal("a refused request changed the workspace")
	}
}

// Every code that a researcher may be shown has words.
func TestEveryRefusalHasWords(t *testing.T) {
	code := regexp.MustCompile(`refuse\("([a-z_]+)"|refs\.Refusal\{Reason: "([a-z_]+)"`)
	for _, dir := range []string{"library", "causal", "suggest", "branch"} {
		files, e := filepath.Glob("../" + dir + "/*.go")
		must(t, e)
		for _, file := range files {
			if strings.HasSuffix(file, "_test.go") {
				continue
			}
			text, e := os.ReadFile(file)
			must(t, e)
			for _, m := range code.FindAllSubmatch(text, -1) {
				name := string(m[1]) + string(m[2])
				if reasons[name] == "" && reasons[name+"corrected"] == "" {
					t.Errorf("%s: %s", file, name)
				}
			}
		}
	}
	if text, more := detail(&library.Refused{Reasons: []string{"withheld_text:a:1:2"}}); !strings.Contains(text, "a:1:2") || more["reasons"] == nil {
		t.Error(text, more)
	}
}

// Whoever names a version gets that one, with what the core says about it, and
// nobody gets another one instead.
func TestVersionsRead(t *testing.T) {
	w := newWindow(t, t.TempDir())
	first := func(path, member string) object {
		w.Helper()
		got := list(t, w.get(path), member)
		if len(got) != 1 {
			t.Fatal(path, got)
		}
		return got[0].(object)
	}
	version := func(x object) any { return x["ref"].(object)["version"] }

	// Sources, their pages and their differences.
	ref := object{}
	for i, text := range []string{"第一段旧文。\n第二段。", "第一段新文。\n第二段。\n第三段。"} {
		id := w.send("library/uploads", object{"name": "a.txt", "size": len(text), "sha256": hashed([]byte(text))})["upload_id"].(string)
		w.ask("POST", "library/uploads/"+id+"/chunks", object{"index": 0, "data": []byte(text)}, 200, "")
		w.ask("POST", "library/uploads/"+id+"/finish", nil, 200, "")
		ref = w.send("library/sources", object{"id": "a", "base_version": i, "title": fmt.Sprint("第", i+1, "版"), "edition": "published", "file": object{"sha256": hashed([]byte(text)), "kind": "text"}})["ref"].(object)
	}
	for v, want := range map[string]object{"": {"v": 2.0, "title": "第2版", "paragraphs": 3}, "&version=1": {"v": 1.0, "title": "第1版", "paragraphs": 2}, "&version=2": {"v": 2.0, "title": "第2版", "paragraphs": 3}} {
		if got := first("library/sources"+ofV86+"&id=a"+v, "sources"); version(got) != want["v"] || got["content"].(object)["title"] != want["title"] {
			t.Error(v, got)
		}
		if got := w.get("library/sources/a/pages/1" + ofV86 + "&part=text" + v)["page"].(object); len(list(t, got, "paragraphs")) != want["paragraphs"] {
			t.Error(v, got)
		}
	}
	if got := w.get("library/sources/a/changes" + ofV86 + "&from=a&from_version=1"); len(list(t, got, "paragraphs")) == 0 {
		t.Error("two versions without a difference:", got)
	}
	for _, same := range []string{"&from=a", "&from=a&from_version=1&version=1"} {
		if got := w.get("library/sources/a/changes" + ofV86 + same); len(list(t, got, "paragraphs")) != 0 {
			t.Error(same, got)
		}
	}
	for _, none := range []string{"library/sources" + ofV86 + "&id=a&version=3", "library/sources/a/pages/1" + ofV86 + "&part=text&version=3", "library/sources/a/changes" + ofV86 + "&from=a&from_version=3", "library/sources/a/changes" + ofV86 + "&from=a&version=3"} {
		w.ask("GET", none, nil, 404, "not_found")
	}

	// A construct with the measures of each version.
	node := object{}
	for i, name := range []string{"旧名", "新名"} {
		node = w.send("dictionary/constructs", object{"id": "speed", "name": name, "base_version": i, "definition": object{"text": name + "的定义"}})["ref"].(object)
		w.send("dictionary/measures", object{"id": fmt.Sprint("scale-", i+1), "construct": node, "kind": "scale", "scale": object{"name": fmt.Sprint("量表", i+1), "items": []string{"题项"}}})
	}
	for v, want := range map[string]object{"": {"v": 2.0, "name": "新名", "n": 1}, "&version=1": {"v": 1.0, "name": "旧名", "n": 1}, "&version=2": {"v": 2.0, "name": "新名", "n": 1}} {
		got := first("dictionary/constructs"+ofV86+"&id=speed"+v, "constructs")
		if version(got) != want["v"] || got["construct"].(object)["name"] != want["name"] || len(list(t, got, "measures")) != want["n"] {
			t.Error(v, got)
		}
	}
	w.ask("GET", "dictionary/constructs"+ofV86+"&id=speed&version=3", nil, 404, "not_found")

	// Only the old definition has a measure. The new one lacks its own, however it
	// is asked for.
	defined := w.send("dictionary/constructs", object{"id": "trust", "name": "信任", "definition": object{"text": "旧定义"}})["ref"].(object)
	w.send("dictionary/measures", object{"id": "trust-scale", "construct": defined, "kind": "scale", "scale": object{"name": "旧量表", "items": []string{"题项"}}})
	w.send("dictionary/constructs", object{"id": "trust", "name": "信任", "base_version": 1, "definition": object{"text": "新定义"}})
	read := func(path string) object {
		w.Helper()
		for _, x := range list(t, w.get("dictionary/constructs"+ofV86+path), "constructs") {
			if x.(object)["ref"].(object)["id"] == "trust" {
				return x.(object)
			}
		}
		t.Fatal("not there:", path)
		return nil
	}
	lacks := func(x object) bool { return slices.Contains(list(t, x, "gaps"), any("no_measure")) }
	for _, path := range []string{"", "&id=trust", "&id=trust&version=2"} {
		if got := read(path); version(got) != 2.0 || len(list(t, got, "measures")) != 0 || !lacks(got) {
			t.Error(path, got)
		}
	}
	if got := read("&id=trust&version=1"); len(list(t, got, "measures")) != 1 || lacks(got) {
		t.Error(got)
	}
	w.ask("GET", "dictionary/constructs"+ofV86+"&id=none", nil, 404, "not_found")

	// Forks with their judgments, and drafts with what they lack.
	nodes := []object{{"id": "speed", "construct": node}}
	for _, name := range []string{"warm", "worth", "own"} {
		nodes = append(nodes, object{"id": name, "construct": w.send("dictionary/constructs", object{"id": name, "name": name})["ref"]})
	}
	model := w.send("models", object{"id": "m", "nodes": []object{nodes[0], nodes[3]}, "edges": []object{{"id": "speed-own", "from": "speed", "to": "own", "expected": "+"}}})["ref"]
	op := object{"kind": "fork_order", "edge": "speed-own", "mediators": nodes[1:3], "keep_direct": true}
	shown := w.ask("POST", "models/m/preview", object{"study": v86, "base_version": 1, "op": op}, 200, "")
	w.send("models/m/apply", object{"base_version": 1, "op": op, "preview_sha256": shown["preview_sha256"], "reason": "次序未定"})
	passage := w.send("library/passages", object{"id": "p", "source": ref, "loc": object{"page": 1, "paragraph": 1}, "quote": "第一段新文", "span": []int{0, 5}})["ref"]
	fork := unpack[refs.Object](t, raw(t, first("forks"+ofV86, "forks")))
	content, e := refs.Read[causal.Fork](fork)
	must(t, e)
	id := "&id=" + url.QueryEscape(fork.Ref.ID)
	w.send("forks", object{"id": fork.Ref.ID, "base_version": 1, "branch": content.Branches[1].ID, "order_basis": "timed_measurement", "passage": passage, "judgment": "sufficient", "predictions": []string{"先变的是温度"}, "limits": "", "reason": "测了三次"})
	for v, want := range map[string][2]any{"": {2.0, "supported"}, "&version=1": {1.0, "undetermined"}, "&version=2": {2.0, "supported"}} {
		got := first("forks"+ofV86+id+v, "forks")
		if at := list(t, got, "judgments")[1].(object); version(got) != want[0] || at["order"] != want[1] {
			t.Error(v, version(got), at["order"])
		}
	}
	w.ask("GET", "forks"+ofV86+id+"&version=3", nil, 404, "not_found")
	draft := object{"id": "x", "model": model, "edges": []string{"speed-own"}, "judgment_rule": object{"text": "先查时序", "test": "比较"}}
	w.send("experiments", draft)
	w.send("experiments", with(draft, object{"base_version": 1, "judgment_rule": object{"text": "改过的规则", "test": "比较"}, "planned_contrasts": []object{{"id": "main", "elements": []string{"speed-own"}, "failure": "没有差异", "weights": object{}}}}))
	for v, want := range map[string]object{"": {"v": 2.0, "rule": "改过的规则"}, "&version=1": {"v": 1.0, "rule": "先查时序"}, "&version=2": {"v": 2.0, "rule": "改过的规则"}} {
		got := first("experiments"+ofV86+"&id=x"+v, "experiments")
		lacks := strings.Contains(string(raw(t, got["incomplete"])), "no_contrast")
		if version(got) != want["v"] || got["experiment"].(object)["judgment_rule"].(object)["text"] != want["rule"] || lacks != (want["v"] == 1.0) {
			t.Error(v, got)
		}
	}
	w.ask("GET", "experiments"+ofV86+"&id=x&version=3", nil, 404, "not_found")

	// What has no versions, or is no single object, does not pretend to.
	for _, path := range []string{"library/reviews", "research-decisions", "suggestions", "models/m/links"} {
		w.get(path + ofV86)
		w.ask("GET", path+ofV86+"&id=x&version=1", nil, 400, "bad_request")
	}
	for _, path := range []string{"library/searches", "library/sources", "library/claims", "dictionary/constructs", "dictionary/measures", "models", "forks", "experiments", "directions", "library/alignments"} {
		w.ask("GET", path+ofV86+"&version=1", nil, 400, "bad_request")
	}
	w.ask("GET", "library/searches"+ofV86+"&id=none", nil, 404, "not_found")
}

// A synthetic study and a real one may have the same name. A request that does
// not say which one it means changes neither.
func TestStudyIsNamedInFull(t *testing.T) {
	w := newWindow(t, t.TempDir())
	real := object{"id": "v86", "synthetic": false}
	begin := object{"kind": "question", "original": "合成问题"}
	start := w.send("starts", begin)["ref"].(object)
	w.ask("POST", "starts", with(begin, object{"study": real, "request_id": "real"}), 200, "")
	before := snapshot(t, w.work)
	unclear := []any{nil, object{"id": "v86"}, object{"id": "v86", "synthetic": nil}, object{"id": "v86", "synthetic": "false"}, object{"synthetic": true}, object{"id": "", "synthetic": true}, "v86"}
	for _, x := range libraryRoutes {
		if x.method != "POST" || strings.HasPrefix(x.path, "library/uploads/") {
			continue
		}
		for _, study := range unclear {
			w.ask("POST", strings.Replace(x.path, "*", "v86", 1), with(begin, object{"study": study, "request_id": "unclear"}), 400, "bad_request")
		}
	}
	for _, x := range modelRoutes {
		if x.method == "POST" {
			for _, study := range unclear {
				w.ask("POST", strings.Replace(x.path, "*", "v86", 1), object{"study": study, "request_id": "unclear"}, 400, "bad_request")
			}
		}
	}
	// So does one that it only refers to.
	anchor := func(study any) object {
		return object{"study": real, "request_id": "idea", "text": "想到的一句", "anchor": with(start, object{"study": study}), "node": "", "kind": ""}
	}
	for _, study := range []any{object{"id": "v86"}, object{"id": "v86", "synthetic": nil}} {
		w.ask("POST", "ideas", anchor(study), 400, "bad_request")
	}
	grant := object{"study": "v86", "grants": []object{{"id": "g", "object": object{"study": "v86", "runless": object{"study": object{"id": "v86"}, "run": nil, "libraries": []any{}}}}}}
	w.ask("POST", "policy/v86", object{"request_id": "grant", "body": object{"base_version": 0, "confirm": confirmPolicy, "policy": grant}}, 400, "bad_request")
	if after := snapshot(t, w.work); !reflect.DeepEqual(before, after) {
		t.Fatal("something was written")
	}
	w.ask("POST", "ideas", with(anchor(v86), object{"study": v86}), 200, "")
}

// A passage that does not stand where it says is damage, and nobody is offered the
// numbers of another place, or none. Of a quote that never matched there are none.
func TestPassageThatIsNotThere(t *testing.T) {
	w := newWindow(t, t.TempDir())
	source, _, _ := w.brought()
	w.send("library/passages", object{"id": "q", "source": source, "loc": object{"page": 1, "paragraph": 1}, "quote": "没有这句 1", "span": []int{0, 6}})
	if got := w.get("library/passages/q/numbers" + ofV86); len(list(t, got, "numbers")) != 0 || len(list(t, got, "intervals")) != 0 {
		t.Error(got)
	}
	file := filepath.Join(w.work, "library", v86.Dir(), "passages", "p", "v1.json")
	good, e := os.ReadFile(file)
	must(t, e)
	whole := unpack[object](t, good)
	loc, place := whole["loc"].(object), whole["place"].(object)
	pageless := maps.Clone(loc)
	delete(pageless, "page")
	w.forget()
	for name, x := range map[string]object{
		"no page": {"loc": pageless}, "page zero": {"loc": with(loc, object{"page": 0})}, "page 9": {"loc": with(loc, object{"page": 9})}, "paragraph 9": {"loc": with(loc, object{"paragraph": 9})},
		"another paragraph": {"loc": with(loc, object{"paragraph": 1})}, "a negative start": {"span": []int{-1, 7}}, "a span that is too long": {"span": []int{0, 5000}}, "a span beyond the end": {"span": []int{4990, 4998}},
		"a span that ends first": {"span": []int{8, 0}}, "another quote": {"quote": "系数 -9.42"}, "another place": {"place": with(place, object{"paragraph": 1})}, "no place": {"place": nil},
		"other words around it": {"context": object{"before": "别的", "after": ""}}, "a match that was none": {"check": "quote_mismatch"}, "a table that nobody checked": {"table_check": "confirmed_by_researcher"},
	} {
		must(t, os.WriteFile(file, raw(t, with(whole, x)), 0600))
		w.ask("GET", "library/passages/p/numbers"+ofV86, nil, 409, "damaged")
		for path, id := range map[string]string{"passages": "p", "claims": "c"} {
			got := w.get("library/" + path + ofV86)
			if left := list(t, got, "unread"); len(left) != 1 || left[0].(object)["id"] != id {
				t.Errorf("%s: %s: %v", name, path, got)
			}
		}
	}
	must(t, os.WriteFile(file, good, 0600))
	if got := w.get("library/passages/p/numbers" + ofV86); len(list(t, got, "numbers")) != 1 {
		t.Error(got)
	}
}

// Whoever settles a review is the researcher, and what is kept is in the claim. By a
// line that says otherwise nothing is judged and nothing is settled.
func TestSettledByNobody(t *testing.T) {
	w := newWindow(t, t.TempDir())
	source, passage, _ := w.brought()
	other := w.send("library/passages", object{"id": "q", "source": source, "loc": object{"page": 1, "paragraph": 1}, "quote": "说明样本", "span": []int{3, 7}})["ref"].(object)
	w.send("library/claims", object{"id": "d", "text": "两处依据", "relation": "association", "scope": object{"design": "survey"}, "strength": "weak", "measurable": "pending", "passages": []object{{"ref": passage, "role": "support"}, {"ref": other, "role": "support"}}})
	w.send("library/claims/d/adopt", object{"base_version": 1, "reason": "看过原文"})
	w.send("library/sources/a/status", object{"status": "corrected", "reason": "系数更正", "affected": object{"passages": []object{passage}}})
	target := list(t, w.get("library/reviews"+ofV86), "reviews")[0].(object)["target"]
	w.send("library/reviews", object{"target": target, "base_seq": 1, "settles": []int{1}, "state": "kept", "keep": object{"passages": []int{1}, "statistics": []int{}}, "reason": "另一处仍成立"})
	log := filepath.Join(w.work, "library", v86.Dir(), "reviews.jsonl")
	good, e := os.ReadFile(log)
	must(t, e)
	lines := strings.SplitAfter(string(good), "\n")
	settled := unpack[object](t, []byte(lines[1]))
	for name, x := range map[string]object{"an assistant": {"by": object{"job": "job-1", "seat": "seat-1"}}, "at no time": {"at": "0001-01-01T00:00:00Z"}, "a part twice": {"keep": object{"passages": []int{1, 1}, "statistics": []int{}}},
		"a part that is not there": {"keep": object{"passages": []int{1, 2}, "statistics": []int{}}}, "a number that is not there": {"keep": object{"passages": []int{1}, "statistics": []int{0}}}, "a correction of null": {"correction": nil}} {
		must(t, os.WriteFile(log, []byte(lines[0]+string(raw(t, with(settled, x)))+"\n"), 0600))
		got := w.get("library/reviews" + ofV86)
		if left := list(t, got, "unread"); len(left) != 1 || left[0].(object)["id"] != "2" || got["due"] != nil {
			t.Errorf("%s: %v", name, got)
		}
		w.refuse("library/reviews", object{"target": target, "base_seq": 2, "settles": []int{1}, "state": "revised", "keep": object{}, "reason": "要改写"}, 409, "damaged")
		w.ask("GET", "library/claims"+ofV86+"&id=d", nil, 409, "damaged")
	}
	must(t, os.WriteFile(log, good, 0600))
	if got := w.get("library/reviews" + ofV86); len(list(t, got, "unread")) != 0 || len(list(t, got, "due")) != 0 {
		t.Error(got)
	}
}

// A correction that arrives after another version was added is not about that one, and
// one that had arrived before gets the answer of then.
func TestCorrectionNamesItsVersion(t *testing.T) {
	w := newWindow(t, t.TempDir())
	source, _, _ := w.brought()
	words := object{"study": v86, "status": "retracted", "reason": "合成撤稿理由", "target": source, "affected": "all"}
	first := w.ask("POST", "library/sources/a/status", with(words, object{"request_id": "arrived"}), 200, "")
	next := w.send("library/sources", object{"id": "a", "base_version": 1, "title": "第二版", "edition": "published", "file": object{"sha256": hashed([]byte(articleText)), "kind": "text"}})["ref"].(object)
	if again := w.ask("POST", "library/sources/a/status", with(words, object{"request_id": "arrived"}), 200, ""); string(raw(t, again)) != string(raw(t, first)) {
		t.Error(again)
	}
	late := w.ask("POST", "library/sources/a/status", with(words, object{"request_id": "late"}), 409, "stale")
	if latest, _ := late["latest"].(object); fmt.Sprint(latest["ref"]) != fmt.Sprint(next) {
		t.Error(late)
	}
	for _, x := range []any{nil, object{}, with(source, object{"id": "b"}), with(source, object{"version": 9})} {
		if got := call(w.a, "POST", "/v1/library/sources/a/status", raw(t, with(words, object{"request_id": "odd", "target": x}))); got.Code == 200 {
			t.Errorf("%v: %s", x, got.Body)
		}
	}
	if got := list(t, w.get("library/sources"+ofV86), "sources")[0].(object); len(got["status"].([]any)) != 1 {
		t.Error(got)
	}
}

// A page that lost its tables is no page without any.
func TestPageWithoutItsTables(t *testing.T) {
	w := newWindow(t, t.TempDir())
	text := []byte("<p>合成的一段</p><table><tr><th></th><th>甲</th></tr><tr><th>乙</th><td>0.4</td></tr></table>")
	id := w.send("library/uploads", object{"name": "a.html", "size": len(text), "sha256": hashed(text)})["upload_id"].(string)
	w.ask("POST", "library/uploads/"+id+"/chunks", object{"index": 0, "data": text}, 200, "")
	w.ask("POST", "library/uploads/"+id+"/finish", nil, 200, "")
	w.send("library/sources", object{"id": "h", "title": "合成表格", "edition": "published", "file": object{"sha256": hashed(text), "kind": "html"}})
	page := "library/sources/h/pages/1" + ofV86 + "&part=text"
	if got := w.get(page); len(list(t, got, "cells")) != 1 {
		t.Fatal(got)
	}
	names, e := filepath.Glob(filepath.Join(w.work, "library", v86.Dir(), "text", "*.json"))
	must(t, e)
	if len(names) != 1 {
		t.Fatal(names)
	}
	good, e := os.ReadFile(names[0])
	must(t, e)
	for _, x := range []object{{"cells": nil}, {"pages": nil}, {"pages": []any{nil}}} {
		must(t, os.WriteFile(names[0], raw(t, with(unpack[object](t, good), x)), 0600))
		w.ask("GET", page, nil, 409, "damaged")
	}
	without := unpack[object](t, good)
	delete(without, "cells")
	must(t, os.WriteFile(names[0], raw(t, without), 0600))
	w.ask("GET", page, nil, 409, "damaged")
}
