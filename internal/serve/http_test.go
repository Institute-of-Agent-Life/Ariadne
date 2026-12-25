package serve

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"io/fs"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/baseline"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/lineage"
)

const host = "127.0.0.1:8493"
const token = "testtoken"
const selections = "/v1/selections"

func snapshot(t *testing.T, root string) map[string]string {
	t.Helper()
	m := map[string]string{}
	must(t, filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		m[path] = info.ModTime().String()
		if info.Mode().IsRegular() {
			b, err := os.ReadFile(path)
			if err != nil {
				return err
			}
			m[path] += string(b)
		}
		return nil
	}))
	return m
}

func setup(t *testing.T, runs, workspace string) *api {
	t.Helper()
	a, err := newAPI(runs, workspace, host, token)
	must(t, err)
	t.Cleanup(a.close)
	return a
}

func TestAccess(t *testing.T) {
	a := setup(t, t.TempDir(), t.TempDir())
	for _, tc := range []struct {
		name, host, auth string
		origin           bool
		code             int
	}{
		{"none", host, "", false, 401}, {"wrong", host, "Bearer bad", false, 401}, {"badhost", "localhost:8493", "Bearer " + token, false, 403},
		{"wrongport", "127.0.0.1:1", "Bearer " + token, false, 403}, {"origin", host, "Bearer " + token, true, 403},
		{"valid", host, "Bearer " + token, false, 200}, {"duplicate", host, "Bearer " + token, false, 401},
	} {
		t.Run(tc.name, func(t *testing.T) {
			req := httptest.NewRequest("GET", "/v1/tree", nil)
			req.Host = tc.host
			if tc.auth != "" {
				req.Header.Set("Authorization", tc.auth)
			}
			if tc.origin {
				req.Header.Set("Origin", "")
			}
			if tc.name == "duplicate" {
				req.Header.Add("Authorization", "Bearer "+token)
			}
			w := httptest.NewRecorder()
			a.ServeHTTP(w, req)
			if w.Code != tc.code || w.Header().Get("Content-Type") != "application/json; charset=utf-8" || !json.Valid(w.Body.Bytes()) {
				t.Fatal(w.Code, w.Body.String())
			}
		})
	}
}

func call(a *api, method, path string, b []byte) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, path, bytes.NewReader(b))
	req.Host = host
	req.Header.Set("Authorization", "Bearer "+token)
	w := httptest.NewRecorder()
	a.ServeHTTP(w, req)
	return w
}

func request(t *testing.T, a *api, path string, body any, want int) []byte {
	t.Helper()
	var data []byte
	method := "GET"
	if body != nil {
		method = "POST"
		var err error
		data, err = json.Marshal(body)
		must(t, err)
	}
	w := call(a, method, path, data)
	if w.Code != want || w.Header().Get("Content-Type") != "application/json; charset=utf-8" || !json.Valid(w.Body.Bytes()) {
		t.Fatalf("%s: want %d got %d %.500s", path, want, w.Code, w.Body.String())
	}
	if want >= 400 {
		var e struct {
			Error struct {
				Code, Message string
				Run           *lineage.Eligibility
			}
		}
		must(t, json.Unmarshal(w.Body.Bytes(), &e))
		code := map[int]string{400: "bad_request", 404: "not_found", 409: "conflict", 500: "internal"}[want]
		if want == 409 && path != selections {
			code = "ineligible"
			if e.Error.Run == nil || e.Error.Run.OK() {
				t.Fatal(w.Body.String())
			}
		}
		if e.Error.Message == "" || e.Error.Code != code {
			t.Fatal(w.Body.String())
		}
	}
	return w.Body.Bytes()
}

func fixture(t *testing.T) (string, string) {
	t.Helper()
	src := filepath.Join(t.TempDir(), "v86")
	must(t, os.CopyFS(src, os.DirFS("../../examples/p02-three-maps/v86")))
	runs := filepath.Join(t.TempDir(), "runs")
	line, code, err := baseline.Run(filepath.Join(src, "merge.manifest.json"), runs)
	must(t, err)
	if code != 0 {
		t.Fatalf("run %d: %s", code, line)
	}
	return runs, strings.Fields(line)[1]
}
func contextFor(id string) lineage.Context {
	return lineage.Context{Run: id, Study: "v86", Branch: "merge", Map: "tree", Object: lineage.Object{Kind: "coefficient", ID: "x"}, Anchor: &lineage.Anchor{Term: "x"}, Sample: []string{"01-2025-03"}, Time: &lineage.TimeRange{From: "2025-03", To: "2025-03"}}
}
func createFor(id string) createRequest {
	return createRequest{RequestID: strings.Repeat("b", 32), Context: contextFor(id), Items: []pick{{id, "c00001", 2, 4}, {id, "c00002", 0, 3}}, Note: "研究者原话"}
}

func TestHTTP(t *testing.T) {
	runs, id := fixture(t)
	workspace := t.TempDir()
	a := setup(t, runs, workspace)
	before := snapshot(t, runs)
	p := "/v1/runs/" + id
	ctx := contextFor(id)
	t.Run("paths", func(t *testing.T) {
		for path, want := range map[string]string{
			"/v1/tree": id, p + "/maps": "f-est", p + "/coefficient": "01-2025-03",
			p + "/units/01-2025-03": "c00001", p + "/records/c00002": "未参与估计",
			p + "/trace?from=coefficient&direction=down": "c00002",
			p + "/trace?from=record:c00001&direction=up": "coefficient",
		} {
			if b := request(t, a, path, nil, 200); !strings.Contains(string(b), want) {
				t.Fatalf("%s missing %s", path, want)
			}
		}
		var loc lineage.Location
		must(t, json.Unmarshal(request(t, a, "/v1/locate", map[string]any{"context": ctx, "to": "flow"}, 200), &loc))
		if !reflect.DeepEqual(loc.Back, ctx) || loc.Context.Object.ID != "f-est" {
			t.Fatal(loc)
		}
	})
	t.Run("errors", func(t *testing.T) {
		for _, path := range []string{"/v1/absent", p + "/records/absent", p + "/units/absent", "/v1/runs/absent/maps", selections + "/sel-" + strings.Repeat("a", 32)} {
			request(t, a, path, nil, 404)
		}
		request(t, a, p+"/trace?from=no&direction=up", nil, 400)
		request(t, a, "/v1/locate", map[string]any{"context": ctx, "to": "no"}, 400)
		valid, err := json.Marshal(createFor(id))
		must(t, err)
		duplicate := strings.Replace(string(valid), `"run":`, `"run":"other","run":`, 1)
		missingStart := strings.Replace(string(valid), `"start":0,`, "", 1)
		for _, bad := range []string{"{", "{}{}", "null", duplicate, missingStart} {
			if w := call(a, "POST", selections, []byte(bad)); w.Code != 400 {
				t.Fatal(w.Code)
			}
		}
		for _, path := range []string{"/v1/runs/..%2fother/maps", "/v1/runs/%2e%2e/maps", selections + "/..%2fitem"} {
			if w := call(a, "GET", path, nil); w.Code != 400 && w.Code != 404 {
				t.Fatal(w.Code)
			}
		}
	})
	t.Run("invalidSelections", func(t *testing.T) {
		for name, edit := range map[string]func(*createRequest){
			"mixed":    func(s *createRequest) { s.Items[1].Run = "other" },
			"study":    func(s *createRequest) { s.Context.Study = "wrong" },
			"branch":   func(s *createRequest) { s.Context.Branch = "wrong" },
			"record":   func(s *createRequest) { s.Items[1].Record = "unknown" },
			"negative": func(s *createRequest) { s.Items[0].Start = -1 },
			"empty":    func(s *createRequest) { s.Items[0].Start = 4 },
			"tooLong":  func(s *createRequest) { s.Items[0].End = 21 },
			"noItems":  func(s *createRequest) { s.Items = nil },
			"many": func(s *createRequest) {
				for len(s.Items) < 21 {
					s.Items = append(s.Items, s.Items[0])
				}
			},
			"requestID": func(s *createRequest) { s.RequestID = "not-hex" },
		} {
			t.Run(name, func(t *testing.T) { s := createFor(id); edit(&s); request(t, a, selections, s, 400) })
		}
		d, err := os.ReadDir(filepath.Join(workspace, "selections"))
		must(t, err)
		for _, e := range d {
			if e.IsDir() {
				t.Fatal(e.Name())
			}
		}
	})
	s := createFor(id)
	var saved selection
	must(t, json.Unmarshal(request(t, a, selections, s, 201), &saved))
	want := fmt.Sprintf("sel-%x", sha256.Sum256([]byte(id+"\n"+s.RequestID)))[:36]
	if saved.ID != want || saved.Status != "ok" || saved.Question == "" || !*saved.Synthetic || saved.Note != s.Note || len(saved.Items) != 2 || saved.Items[0].Text != "保存" || saved.Items[1].Text != "自动保" || saved.Items[0].RecordSHA256 != fmt.Sprintf("%x", sha256.Sum256([]byte("自动保存覆盖了草稿，我只好重写。"))) {
		t.Fatal(saved)
	}
	path := selections + "/" + saved.ID
	t.Run("selection", func(t *testing.T) {
		var got selection
		must(t, json.Unmarshal(request(t, a, path, nil, 200), &got))
		if !reflect.DeepEqual(saved, got) {
			t.Fatal(got)
		}
		if !bytes.Contains(request(t, a, selections, nil, 200), []byte(saved.ID)) {
			t.Fatal("selection not listed")
		}
		selected := ctx
		selected.Object = lineage.Object{Kind: "selection", ID: saved.ID}
		var loc lineage.Location
		must(t, json.Unmarshal(request(t, a, "/v1/locate", map[string]any{"context": selected, "to": "tree"}, 200), &loc))
		if loc.Context.Object.Kind != "coefficient" {
			t.Fatal(loc)
		}
	})
	t.Run("replay", func(t *testing.T) {
		stable := snapshot(t, workspace)
		var got selection
		must(t, json.Unmarshal(request(t, a, selections, s, 200), &got))
		if !reflect.DeepEqual(saved, got) {
			t.Fatal(got)
		}
		changed := s
		changed.Note += "变"
		request(t, a, selections, changed, 409)
		if !reflect.DeepEqual(stable, snapshot(t, workspace)) {
			t.Fatal("retry modified selection")
		}
	})
	t.Run("damagedExcerpt", func(t *testing.T) {
		file := filepath.Join(workspace, "selections", saved.ID, selectionFile)
		original, err := os.ReadFile(file)
		must(t, err)
		selected := ctx
		selected.Object = lineage.Object{Kind: "selection", ID: saved.ID}
		locate, err := json.Marshal(map[string]any{"context": selected, "to": "tree"})
		must(t, err)
		payload, err := json.Marshal(s)
		must(t, err)
		for _, mode := range []string{"text", "offset"} {
			t.Run(mode, func(t *testing.T) {
				var changed selection
				must(t, json.Unmarshal(original, &changed))
				if mode == "text" {
					changed.Items[0].Text = "删除"
				} else {
					changed.Items[0].Start, changed.Items[0].End = 80, 82
				}
				raw, err := json.Marshal(changed)
				must(t, err)
				must(t, os.WriteFile(file, raw, 0600))
				t.Cleanup(func() { must(t, os.WriteFile(file, original, 0600)) })
				stable := snapshot(t, workspace)
				var list struct {
					Selections []selection
					Damaged    []damaged
				}
				must(t, json.Unmarshal(request(t, a, selections, nil, 200), &list))
				get := call(a, "GET", path, nil)
				loc := call(a, "POST", "/v1/locate", locate)
				retry := call(a, "POST", selections, payload)
				if len(list.Selections) != 0 || len(list.Damaged) != 1 || list.Damaged[0].Name != saved.ID || list.Damaged[0].Reason == "" ||
					get.Code != 500 || loc.Code != 500 || retry.Code != 409 || !bytes.Contains(retry.Body.Bytes(), []byte(`"code":"conflict"`)) {
					t.Errorf("valid=%d damaged=%d GET=%d locate=%d retry=%d, want 0 1 500 500 409", len(list.Selections), len(list.Damaged), get.Code, loc.Code, retry.Code)
				}
				if !reflect.DeepEqual(stable, snapshot(t, workspace)) {
					t.Fatal("damaged selection changed")
				}
			})
		}
		request(t, a, path, nil, 200)
		request(t, a, selections, s, 200)
	})
	t.Run("evidence", func(t *testing.T) {
		defer func() { a.reader = nil }()
		checkBlocked := func(count int) {
			t.Helper()
			selected := ctx
			selected.Object = lineage.Object{Kind: "selection", ID: saved.ID}
			var loc lineage.Location
			must(t, json.Unmarshal(request(t, a, "/v1/locate", map[string]any{"context": selected, "to": "tree"}, 200), &loc))
			if loc.Context.Object.Kind != "run" || len(loc.Missing) != count {
				t.Errorf("unverified selection returned %s with %d missing, want run with %d", loc.Context.Object.Kind, len(loc.Missing), count)
			}
		}
		a.reader = func(r *lineage.Run) evidence { return substitute{r, "both"} }
		checkBlocked(2)
		var got selection
		must(t, json.Unmarshal(request(t, a, path, nil, 200), &got))
		if got.Status != "source_missing" || got.Items[0].State != "text_changed" || got.Items[1].State != "source_missing" || got.Items[0].Text != "保存" {
			t.Fatal(got)
		}
		for _, mode := range []string{"text_changed", "path_blocked"} {
			a.reader = func(r *lineage.Run) evidence { return substitute{r, mode} }
			checkBlocked(1)
			must(t, json.Unmarshal(request(t, a, path, nil, 200), &got))
			if got.Status != mode || got.Items[0].State != mode || got.Items[0].Text != "保存" || mode == "path_blocked" && got.Items[0].Stop == nil {
				t.Fatal(got)
			}
		}
	})
	if !reflect.DeepEqual(before, snapshot(t, runs)) {
		t.Fatal("server modified runs")
	}
	t.Run("archive", func(t *testing.T) {
		file := filepath.Join(runs, id, "outputs/out/sample.csv")
		raw, err := os.ReadFile(file)
		must(t, err)
		must(t, os.WriteFile(file, []byte("edit"), 0600))
		changed := snapshot(t, runs)
		for _, suffix := range []string{"/maps", "/records/c00001", "/units/01-2025-03", "/coefficient", "/trace?from=coefficient&direction=down"} {
			b := request(t, a, p+suffix, nil, 409)
			for _, k := range []string{"archive", "run", "extract", "lineage"} {
				if !strings.Contains(string(b), k) {
					t.Fatal(string(b))
				}
			}
		}
		request(t, a, "/v1/locate", map[string]any{"context": ctx, "to": "tree"}, 409)
		request(t, a, selections, s, 400)
		if !bytes.Contains(request(t, a, "/v1/tree", nil, 200), []byte(id)) {
			t.Fatal("missing ineligible run")
		}
		verify := func(state string) {
			var got selection
			must(t, json.Unmarshal(request(t, a, path, nil, 200), &got))
			item := got.Items[0]
			if got.Status != state || item.Text != "保存" || got.Note != s.Note || got.Question != saved.Question || item.Verified == nil || *item.Verified || len(item.PathUp) != 0 || !reflect.DeepEqual(item.SavedPathUp, saved.Items[0].PathUp) {
				t.Fatal(got)
			}
		}
		verify("run_unverifiable")
		if !reflect.DeepEqual(changed, snapshot(t, runs)) {
			t.Fatal("changed damaged runs")
		}
		must(t, os.WriteFile(file, raw, 0600))
		moved := filepath.Join(t.TempDir(), "moved")
		must(t, os.Rename(filepath.Join(runs, id), moved))
		verify("run_missing")
		must(t, os.Rename(moved, filepath.Join(runs, id)))
		var got selection
		must(t, json.Unmarshal(request(t, a, path, nil, 200), &got))
		if !reflect.DeepEqual(saved, got) {
			t.Fatal("recovery changed selection")
		}
	})
}

type substitute struct {
	*lineage.Run
	mode string
}

func (s substitute) Record(key string) (*lineage.Record, error) {
	if s.mode == "both" && key == "c00002" {
		return nil, lineage.ErrNotFound
	}
	r, err := s.Run.Record(key)
	if err != nil || key != "c00001" {
		return r, err
	}
	if s.mode == "path_blocked" {
		r.PathUp = r.PathUp[:2]
		r.Stop = &lineage.Stop{Reason: "conflict", Level: "unit", At: lineage.At{Level: "membership", ID: key}, Keys: []string{key}, Detail: "冲突"}
	} else {
		*r.Text += "改"
	}
	return r, nil
}

func TestPartialSelection(t *testing.T) {
	src := filepath.Join(t.TempDir(), "t01")
	must(t, os.CopyFS(src, os.DirFS("../../examples/p02-three-maps/t01")))
	runs := t.TempDir()
	line, code, err := baseline.Run(filepath.Join(src, "missing-key.manifest.json"), runs)
	must(t, err)
	if code != 0 {
		t.Fatal(code, line)
	}
	id := strings.Fields(line)[1]
	a := setup(t, runs, t.TempDir())
	before := snapshot(t, runs)
	var unit lineage.Unit
	p := "/v1/runs/" + id
	must(t, json.Unmarshal(request(t, a, p+"/units/08-2025-05", nil, 200), &unit))
	if unit.Status != "stopped" || unit.Counts == nil || unit.Counts.Complete || unit.MissingTotal != 1 || unit.MissingKeys[0] != "c00650" {
		t.Fatal(unit.Status, unit.MissingKeys)
	}
	var missing lineage.Record
	must(t, json.Unmarshal(request(t, a, p+"/records/c00650", nil, 200), &missing))
	if missing.Text != nil || missing.Stop == nil || missing.Stop.Reason != "unresolved_key" {
		t.Fatal(missing)
	}
	c := createFor(id)
	c.Context.Study = "t01"
	c.Context.Branch = "missing-key"
	c.Items = []pick{{id, "c00639", 0, 2}, {id, "c00650", 0, 2}}
	request(t, a, selections, c, 400)
	c.Items[1].Record = "c00638"
	var s selection
	must(t, json.Unmarshal(request(t, a, selections, c, 201), &s))
	if s.Status != "path_blocked" || s.Items[0].State != "ok" || s.Items[1].Text != "没问" || s.Items[1].Stop == nil || s.Items[1].State != "path_blocked" {
		t.Fatal(s)
	}
	var got selection
	must(t, json.Unmarshal(request(t, a, selections+"/"+s.ID, nil, 200), &got))
	if !reflect.DeepEqual(got, s) {
		t.Fatal(got)
	}
	c.Context.Object = lineage.Object{Kind: "selection", ID: s.ID}
	var loc lineage.Location
	must(t, json.Unmarshal(request(t, a, "/v1/locate", map[string]any{"context": c.Context, "to": "tree"}, 200), &loc))
	if loc.Context.Object.Kind != "run" || len(loc.Missing) != 1 || !strings.Contains(loc.Missing[0].Detail, "c00638") {
		t.Fatal(loc)
	}
	if !reflect.DeepEqual(before, snapshot(t, runs)) {
		t.Fatal("archive changed")
	}
}
