package serve

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/baseline"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/bounds"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/branch"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/contrast"
)

const confirmation = "我授权运行这些提案"

type object = map[string]any

func raw(t *testing.T, v any) []byte { t.Helper(); b, e := json.Marshal(v); must(t, e); return b }
func unpack[T any](t *testing.T, b []byte) T {
	t.Helper()
	var v T
	must(t, json.Unmarshal(b, &v))
	return v
}
func contents(t *testing.T, p string) []byte {
	t.Helper()
	b, e := os.ReadFile(p)
	must(t, e)
	return b
}

type experiment struct{ runs, work, base, bin string }

func newExperiment(t *testing.T, edit func(string)) *experiment {
	t.Helper()
	for _, tool := range []string{"/usr/bin/python3", "Rscript"} {
		if _, e := exec.LookPath(tool); e != nil {
			t.Fatalf("need %s: %v", tool, e)
		}
	}
	src := filepath.Join(t.TempDir(), "src")
	must(t, os.CopyFS(src, os.DirFS("../../examples/p02-three-maps/t01")))
	if edit != nil {
		edit(src)
	}
	f := &experiment{runs: t.TempDir(), work: t.TempDir()}
	line, code, e := baseline.Run(filepath.Join(src, "base.manifest.json"), f.runs)
	must(t, e)
	if code != 0 {
		t.Fatal(line, code)
	}
	f.base = strings.Fields(line)[1]
	return f
}

var buildOnce sync.Once
var commandDir, commandPath string

func TestMain(m *testing.M) {
	code := m.Run()
	if commandDir != "" {
		if e := os.RemoveAll(commandDir); e != nil {
			panic(e)
		}
	}
	os.Exit(code)
}
func (f *experiment) build(t *testing.T) {
	t.Helper()
	buildOnce.Do(func() { commandPath = buildCLI(t) })
	if commandPath == "" {
		t.Fatal("command build failed")
	}
	f.bin = commandPath
}
func buildCLI(t *testing.T) string {
	exe, e := os.Executable()
	must(t, e)
	dir, e := os.MkdirTemp(filepath.Dir(exe), "serve-cli-")
	must(t, e)
	commandDir = dir
	bin := filepath.Join(dir, "ariadne")
	c := exec.Command("go", "build", "-o", bin, "../../cmd/ariadne")
	c.Env = append(os.Environ(), "GOTMPDIR="+dir)
	if out, e := c.CombinedOutput(); e != nil {
		t.Fatal(e, string(out))
	}
	return bin
}
func (f *experiment) batch() branch.Input {
	return branch.Input{RequestID: "batch", Base: branch.Base{Run: f.base}, Scope: "batch", Changes: []branch.Change{{Lever: "dedupe", Old: "text", New: "all"}}, Reason: "逐条", Label: "合成", Purpose: "核对", CreatedBy: "tester"}
}
func (f *experiment) count(t *testing.T, pattern string) int {
	t.Helper()
	files, e := filepath.Glob(filepath.Join(f.work, pattern))
	must(t, e)
	return len(files)
}

type endpoint struct{ URL, Token string }

var localClient = &http.Client{Transport: &http.Transport{DisableKeepAlives: true, ExpectContinueTimeout: time.Second}, Timeout: 15 * time.Minute}

func (s endpoint) send(path string, data []byte, chunked bool) (*http.Response, error) {
	method := "GET"
	var body io.Reader
	if data != nil {
		method = "POST"
		body = bytes.NewReader(data)
		if chunked {
			body = io.NopCloser(body)
		}
	}
	req, e := http.NewRequest(method, s.URL+"/v1/"+path, body)
	if e != nil {
		return nil, e
	}
	req.Header.Set("Authorization", "Bearer "+s.Token)
	req.Header.Set("Content-Type", "application/json")
	// For large fixed-length uploads, let the server reject headers before
	// the transport starts writing a body to a closing connection.
	if req.ContentLength >= 8<<20-1 {
		req.Header.Set("Expect", "100-continue")
	}
	return localClient.Do(req)
}
func (s endpoint) check(t *testing.T, path string, input any, code int) []byte {
	t.Helper()
	var data []byte
	if input != nil {
		if b, ok := input.([]byte); ok {
			data = b
		} else {
			data = raw(t, input)
		}
	}
	r, e := s.send(path, data, false)
	must(t, e)
	defer r.Body.Close()
	b, e := io.ReadAll(r.Body)
	must(t, e)
	if r.StatusCode != code || !json.Valid(b) || r.Header.Get("Content-Type") != "application/json; charset=utf-8" {
		t.Fatalf("%s want %d got %d %.300s", path, code, r.StatusCode, b)
	}
	if code >= 400 && unpack[struct{ Error problem }](t, b).Error.Code == "" {
		t.Fatal(string(b))
	}
	return b
}

type service struct {
	endpoint
	cmd   *exec.Cmd
	stdin io.WriteCloser
}

func (f *experiment) start(t *testing.T) *service {
	t.Helper()
	c := exec.Command(f.bin, "serve", "-runs", f.runs, "-workspace", f.work)
	in, e := c.StdinPipe()
	must(t, e)
	out, e := c.StdoutPipe()
	must(t, e)
	c.Stderr = os.Stderr
	must(t, c.Start())
	s := &service{cmd: c, stdin: in}
	t.Cleanup(func() {
		if c.ProcessState == nil {
			in.Close()
			must(t, c.Wait())
		}
	})
	must(t, json.NewDecoder(out).Decode(&s.endpoint))
	s.check(t, "selections", nil, 200)
	return s
}

// Lose the reply, kill the entire server, and resolve the original request
// in another process. Compare with the only persisted object before retry.
func (f *experiment) restart(t *testing.T, s *service, path string, in object, pattern, field string) (*service, []byte) {
	t.Helper()
	r, e := s.send(path, raw(t, in), false)
	must(t, e)
	r.Body.Close()
	if r.StatusCode != 200 {
		t.Fatalf("%s %d", path, r.StatusCode)
	}
	must(t, s.cmd.Process.Kill())
	if s.cmd.Wait() == nil {
		t.Fatal("expected SIGKILL")
	}
	s.stdin.Close()
	files, e := filepath.Glob(filepath.Join(f.work, pattern))
	must(t, e)
	if len(files) != 1 {
		t.Fatal(files)
	}
	before := contents(t, files[0])
	s = f.start(t)
	b := s.check(t, path, in, 200)
	if unpack[object](t, b)[field] == nil || unpack[object](t, b)[field] != unpack[object](t, before)[field] || f.count(t, pattern) != 1 || !bytes.Equal(contents(t, files[0]), before) {
		t.Fatalf("retry changed %s", path)
	}
	return s, b
}

func TestBodyLimit(t *testing.T) {
	t.Parallel()
	f := newExperiment(t, nil)
	a := setup(t, f.runs, f.work)
	srv := httptest.NewUnstartedServer(a)
	a.host = srv.Listener.Addr().String()
	srv.Start()
	defer srv.Close()
	s := endpoint{srv.URL, token}
	const limit = 8388608
	for _, chunked := range []bool{false, true} {
		for _, size := range []int{limit - 1, limit, limit + 1} {
			t.Run(fmt.Sprintf("chunked=%t/size=%d", chunked, size), func(t *testing.T) {
				in := f.batch()
				in.RequestID = fmt.Sprintf("size-%t-%d", chunked, size)
				b := raw(t, in)
				b = append(b, bytes.Repeat([]byte(" "), size-len(b))...)
				before, archive := snapshot(t, f.work), snapshot(t, f.runs)
				r, e := s.send("proposals", b, chunked)
				must(t, e)
				defer r.Body.Close()
				data, e := io.ReadAll(r.Body)
				must(t, e)
				if size > limit {
					if r.StatusCode != 413 || unpack[struct{ Error problem }](t, data).Error.Code == "" || !reflect.DeepEqual(before, snapshot(t, f.work)) || !reflect.DeepEqual(archive, snapshot(t, f.runs)) {
						t.Fatalf("oversize: %d %.128s", r.StatusCode, data)
					}
				} else if r.StatusCode != 200 || unpack[branch.Proposal](t, data).RequestID != in.RequestID {
					t.Fatalf("valid %d %.128s", r.StatusCode, data)
				}
			})
		}
	}
	legacy := setup(t, f.runs, f.work)
	for _, path := range []string{"locate", "selections", "contrast/verify", "bounds"} {
		if w := call(legacy, "POST", "/v1/"+path, make([]byte, limit+1)); w.Code != 413 {
			t.Errorf("%s: %d", path, w.Code)
		}
	}
}

func TestBranchHTTP(t *testing.T) {
	t.Parallel()
	f := newExperiment(t, nil)
	f.build(t)
	s := f.start(t)
	c := createFor(f.base)
	c.Context.Study = "t01"
	c.Context.Branch = "base"
	c.Context.Sample = []string{"08-2025-05"}
	c.Context.Time = nil
	c.Items = []pick{{f.base, "c00650", 0, 1}, {f.base, "c00638", 0, 1}}
	sel := unpack[selection](t, s.check(t, "selections", c, 201))
	answers := object{}
	for _, k := range strings.Fields("duplicate_capture same_account same_event same_phenomenon original_speaker text_source") {
		answers[k] = branch.Answer{Value: "undetermined", Basis: "缺记录"}
	}
	judge := object{"request_id": "judge", "selection": sel.ID, "answers": answers, "fields": []string{"text", "account"}, "missing_evidence": []string{"独立来源"}}
	j := unpack[branch.Judgment](t, s.check(t, "judgments", judge, 200))
	if j.Version != 1 || len(j.MatchingFields) == 0 {
		t.Fatal(j)
	}
	if !reflect.DeepEqual(j, unpack[branch.Judgment](t, s.check(t, "judgments", judge, 200))) {
		t.Fatal("judgment retry")
	}
	judge["missing_evidence"] = []string{"新线索"}
	s.check(t, "judgments", judge, 409)
	if v := unpack[struct{ Judgments []branch.Judgment }](t, s.check(t, "judgments?selection="+sel.ID, nil, 200)); len(v.Judgments) != 1 || v.Judgments[0].ID != j.ID {
		t.Fatal(v)
	}
	input := f.batch()
	input.RequestID = "bad"
	input.Scope = "group"
	input.Selection = &branch.Reference{ID: sel.ID}
	s.check(t, "proposals", input, 400)
	if v := unpack[struct{ Refusals []branch.Refusal }](t, s.check(t, "refusals", nil, 200)); len(v.Refusals) != 1 || v.Refusals[0].RequestID != "bad" {
		t.Fatal(v)
	}
	input.RequestID = "group"
	input.Changes = []branch.Change{{Lever: "restore", Add: []string{"08-2025-05"}}}
	group := unpack[branch.Proposal](t, s.check(t, "proposals", input, 200))
	if !reflect.DeepEqual(group, unpack[branch.Proposal](t, s.check(t, "proposals", input, 200))) {
		t.Fatal("changed proposal")
	}
	input.Label = "改"
	s.check(t, "proposals", input, 409)
	all := unpack[branch.Proposal](t, s.check(t, "proposals", f.batch(), 200))
	gp, ap := "proposals/"+group.ID, "proposals/"+all.ID
	s.check(t, gp+"/previews", object{}, 400)
	s, b := f.restart(t, s, gp+"/previews", object{"request_id": "prev"}, "proposals/*/previews/*/preview.json", "version")
	s.check(t, ap+"/previews", object{"request_id": "prev"}, 409)
	if f.count(t, "proposals/*/previews/*/preview.json") != 1 {
		t.Fatal("preview conflict wrote")
	}
	preview := unpack[branch.Preview](t, b)
	if !preview.InScope || !reflect.DeepEqual(preview, unpack[branch.Preview](t, s.check(t, gp+"/previews/1", nil, 200))) {
		t.Fatal("preview")
	}
	s.check(t, ap+"/previews", object{"request_id": "batch-preview"}, 200)
	auth := object{"request_id": "authorize", "items": []branch.Item{{Proposal: group.ID, Version: 1}, {Proposal: all.ID, Version: 1}}, "note": "一次", "limit": 1}
	s.check(t, "authorizations", auth, 400)
	auth["confirm"] = "我授权"
	s.check(t, "authorizations", auth, 400)
	if f.count(t, "authorizations/auth-*/authorization.json") != 0 {
		t.Fatal("implicit grant")
	}
	auth["confirm"] = confirmation
	s, b = f.restart(t, s, "authorizations", auth, "authorizations/*/authorization.json", "id")
	a := unpack[branch.Authorization](t, b)
	auth["note"] = "changed"
	s.check(t, "authorizations", auth, 409)
	if f.count(t, "authorizations/auth-*/authorization.json") != 1 {
		t.Fatal("grant conflict wrote")
	}
	s.check(t, gp+"/runs", object{"request_id": "nogrant"}, 403)
	stale := object{"request_id": "stale", "items": []branch.Item{{Proposal: group.ID, Version: 2}}, "confirm": confirmation}
	if v := unpack[struct{ Error problem }](t, s.check(t, "authorizations", stale, 409)); v.Error.Code != "stale" {
		t.Fatal(v)
	}
	execute := func(p, id string) string {
		v := unpack[branch.Result](t, s.check(t, p+"/runs", object{"request_id": id, "authorization": a.ID}, 200))
		if v.Status != "succeeded" {
			t.Fatal(v)
		}
		return v.Run
	}
	g := execute(gp, "run1")
	s.check(t, gp+"/runs", object{"request_id": "run2", "authorization": a.ID}, 403)
	x := execute(ap, "run3")
	adopt := object{"request_id": "adopt", "proposal": group.ID, "run": g, "by": "tester"}
	s, b = f.restart(t, s, "adoptions", adopt, "adoptions/adopt-*.json", "id")
	if v := unpack[branch.Adoption](t, b); v.Status != "adopted" || v.Batch != "pass" || v.Outside != "pass" || v.Global != "pass" {
		t.Fatal(v)
	}
	adopt["by"] = "different"
	s.check(t, "adoptions", adopt, 409)
	if v := unpack[struct{ Adoptions []branch.Adoption }](t, s.check(t, "adoptions", nil, 200)); len(v.Adoptions) != 1 || v.Adoptions[0].ID != unpack[branch.Adoption](t, b).ID {
		t.Fatal(v)
	}
	scan := object{"request_id": "sweep", "base": f.base, "lever": "restore", "each": "unit"}
	s, b = f.restart(t, s, "sweeps", scan, "sweeps/*/sweep.json", "id")
	sw := unpack[branch.Sweep](t, b)
	scan["each"] = "record"
	s.check(t, "sweeps", scan, 409)
	if len(sw.Entries) != 48 || f.count(t, "sweeps/sweep-*/sweep.json") != 1 {
		t.Fatal("sweep identity")
	}
	grant := raw(t, object{"request_id": "grant-sweep", "confirm": confirmation, "items": []branch.Item{{Sweep: sw.ID}}})
	type response struct {
		body []byte
		code int
		err  error
	}
	replies := make(chan response, 2)
	start := make(chan struct{})
	for range 2 {
		go func() {
			<-start
			r, e := s.send("authorizations", grant, false)
			if e != nil {
				replies <- response{err: e}
				return
			}
			defer r.Body.Close()
			data, e := io.ReadAll(r.Body)
			replies <- response{data, r.StatusCode, e}
		}()
	}
	close(start)
	first, second := <-replies, <-replies
	if first.err != nil || second.err != nil || first.code != 200 || second.code != 200 || !bytes.Equal(first.body, second.body) || f.count(t, "authorizations/*/authorization.json") != 2 {
		t.Fatalf("concurrent grants %d %d %v %v", first.code, second.code, first.err, second.err)
	}
	authID := unpack[branch.Authorization](t, first.body).ID
	runScan := object{"request_id": "go-scan", "authorization": authID}
	summary := unpack[branch.Summary](t, s.check(t, "sweeps/"+sw.ID+"/runs", runScan, 200))
	if summary.Status != "complete" || len(summary.Rows) != 48 || !reflect.DeepEqual(summary, unpack[branch.Summary](t, s.check(t, "sweeps/"+sw.ID+"/runs", runScan, 200))) {
		t.Fatal("sweep replay")
	}
	table := s.check(t, "contrast", contrast.Request{Base: f.base, Against: []string{g, x}, Focus: "08-2025-05", Sweep: fmt.Sprintf("%s:%d", sw.ID, summary.Version)}, 200)
	v := unpack[contrast.Table](t, table)
	if len(v.Rows) != 3 {
		t.Fatal(len(v.Rows))
	}
	for i, r := range v.Rows {
		if *r.Participants != []int{576, 592, 980}[i] || *r.Estimate != []string{"-0.345329896000", "-0.293375927104", "0.563640801644"}[i] || *r.SE != []string{"0.036066011161", "0.040590998729", "0.089256230703"}[i] || r.Focus.Numerator+"/"+r.Focus.Denominator != []string{"1/12", "17/28", "17/28"}[i] {
			t.Fatal(i, *r.Participants, *r.Estimate, *r.SE, r.Focus)
		}
	}
	if *v.Rows[1].Delta != "0.051953968896" || !strings.Contains(v.Rows[2].Attribution, "單組恢復 48 支中變號 0 支") {
		t.Fatal(v.Rows[2].Attribution)
	}
	t.Logf("48-key contrast POST bytes=%d", len(table))
	if !unpack[struct{ Verified bool }](t, s.check(t, "contrast/verify", table, 200)).Verified {
		t.Fatal("verify")
	}
	v.Notice = "改"
	if unpack[struct{ Verified bool }](t, s.check(t, "contrast/verify", v, 200)).Verified {
		t.Fatal("changed table accepted")
	}
	spec := contents(t, "../../examples/p03-bounds/t03.json")
	if cases := unpack[bounds.Result](t, s.check(t, "bounds", spec, 200)).Cases; len(cases) != 5 {
		t.Fatal(len(cases))
	}
}
func TestBranchGuards(t *testing.T) {
	t.Parallel()
	f := newExperiment(t, func(src string) {
		name := filepath.Join(src, "base.manifest.json")
		m := unpack[object](t, contents(t, name))
		files := m["files"].([]any)
		if files[len(files)-1].(object)["path"] != "levers.json" {
			t.Fatal("unexpected fixture")
		}
		m["files"] = files[:len(files)-1]
		delete(m["reference"].(object)["file_sha256"].(object), "levers.json")
		must(t, os.WriteFile(name, raw(t, m), 0600))
	})
	a := setup(t, f.runs, f.work)
	before, archive := snapshot(t, f.work), snapshot(t, f.runs)
	for _, p := range []string{"proposals", "judgments", "proposals/prop/previews", "proposals/prop/runs", "sweeps", "sweeps/sweep/runs", "authorizations", "adoptions"} {
		w := call(a, "POST", "/v1/"+p, raw(t, object{}))
		if w.Code != 400 {
			t.Errorf("no request_id %s %d", p, w.Code)
		}
	}
	for _, b := range []string{
		`{"request_id":"grant","confirm":"不确认","confirm":"我授权运行这些提案"}`,
		`{"request_id":"grant","CONFIRM":"我授权运行这些提案"}`,
		`{"request_id":"grant","confirm":"我授权运行这些提案","items":[{"proposal":"x","proposal":"y"}]}`,
	} {
		if w := call(a, "POST", "/v1/authorizations", []byte(b)); w.Code != 400 {
			t.Fatal(w.Code, w.Body.String())
		}
	}
	for _, path := range []string{"runs/" + f.base + "/levers", "runs/missing/levers", "proposals/absent", "proposals/absent/previews/1", "sweeps/absent"} {
		w := call(a, "GET", "/v1/"+path, nil)
		if w.Code != 404 || strings.Contains(w.Body.String(), f.runs) || strings.Contains(w.Body.String(), f.work) || strings.Contains(path, f.base) && !strings.Contains(w.Body.String(), "levers.json") {
			t.Errorf("GET %s: %d %s", path, w.Code, w.Body)
		}
	}
	if !reflect.DeepEqual(before, snapshot(t, f.work)) || !reflect.DeepEqual(archive, snapshot(t, f.runs)) {
		t.Fatal("invalid input wrote data")
	}
	for _, tc := range []struct {
		token, host, origin string
		want                int
	}{{"bad", host, "", 401}, {token, "bad", "", 403}, {token, host, "https://example.invalid", 403}} {
		req := httptest.NewRequest("POST", "/v1/proposals", bytes.NewReader(raw(t, f.batch())))
		req.Host = tc.host
		req.Header.Set("Authorization", "Bearer "+tc.token)
		if tc.origin != "" {
			req.Header.Set("Origin", tc.origin)
		}
		w := httptest.NewRecorder()
		a.ServeHTTP(w, req)
		if w.Code != tc.want || !reflect.DeepEqual(before, snapshot(t, f.work)) {
			t.Fatal(w.Code, w.Body)
		}
	}
}
