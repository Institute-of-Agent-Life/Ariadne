package session

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/baseline"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/branch"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/lineage"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/serve"
	fs "github.com/Institute-of-Agent-Life/Ariadne/internal/session/versionfs"
)

const samples = "../../examples/p05-resume"

type row map[string]json.RawMessage

func take[T any](t *testing.T, r row, k string) T {
	t.Helper()
	var v T
	b, ok := r[k]
	if !ok {
		t.Fatalf("missing %s", k)
	}
	delete(r, k)
	if fs.Decode(b, &v) != nil {
		t.Fatalf("invalid %s", k)
	}
	return v
}
func optional[T any](t *testing.T, r row, k string, fallback T) T {
	t.Helper()
	if _, ok := r[k]; ok {
		return take[T](t, r, k)
	}
	return fallback
}
func exhausted(t *testing.T, r row) {
	t.Helper()
	for k := range r {
		t.Fatalf("unsupported field %s", k)
	}
}

type scenario struct {
	ID          string   `json:"id"`
	Rules       []string `json:"rules"`
	Breakpoints []struct {
		ID      string `json:"id"`
		Kind    string `json:"kind"`
		Place   string `json:"place"`
		Surface string `json:"surface"`
	} `json:"breakpoints"`
	Steps  []row `json:"steps"`
	Expect []row `json:"expect"`
}
type suite struct {
	Schema string `json:"schema"`
	Setup  []row  `json:"setup"`
	Places map[string]struct {
		Run    string         `json:"run"`
		Map    string         `json:"map"`
		Branch string         `json:"branch"`
		Object lineage.Object `json:"object"`
	} `json:"places"`
	Scenarios []scenario `json:"scenarios"`
}
type fixtures struct {
	source        string
	runs          string
	places        map[string]Place
	selection     Selection
	selectionFile string
}

// Each subtest only opens its own copies. The CLI products remain templates.
func (f fixtures) local(t *testing.T) fixtures {
	t.Helper()
	f.source = f.runs
	f.runs = t.TempDir()
	const ledger = "RECEIPTS.jsonl"
	must(t, os.WriteFile(filepath.Join(f.runs, ledger), data(t, filepath.Join(f.source, ledger)), 0600))
	if f.selectionFile != "" {
		path := filepath.Join(t.TempDir(), "selection.json")
		must(t, os.WriteFile(path, data(t, f.selectionFile), 0600))
		f.selectionFile = path
	}
	return f
}
func (f fixtures) archive(t *testing.T, id string) string {
	t.Helper()
	if f.source == "" || !fs.ID(id) {
		t.Fatal("missing template")
	}
	dest := filepath.Join(f.runs, id)
	if _, err := os.Lstat(dest); os.IsNotExist(err) {
		must(t, os.CopyFS(dest, os.DirFS(filepath.Join(f.source, id))))
	} else {
		must(t, err)
	}
	return dest
}
func data(t *testing.T, p string) []byte { t.Helper(); b, e := os.ReadFile(p); must(t, e); return b }
func marshal(t *testing.T, v any) []byte { t.Helper(); b, e := json.Marshal(v); must(t, e); return b }
func prepare(t *testing.T, doc suite) fixtures {
	t.Helper()
	bin := os.Getenv("P05_ARIADNE")
	if bin == "" {
		bin = filepath.Join(t.TempDir(), "ariadne")
		cmd := exec.Command("go", "build", "-o", bin, "../../cmd/ariadne")
		must(t, cmd.Run())
	}
	work, runs := t.TempDir(), t.TempDir()
	const author = "synthetic-p05"
	type result struct {
		ID, Run, Proposal, Status string
		Version                   int
		InScope                   bool   `json:"in_scope"`
		Digest                    string `json:"run_sha256"`
	}
	products := map[string]result{}
	archives := map[string]*lineage.Run{}
	for _, r := range doc.Setup {
		op, name := take[string](t, r, "op"), take[string](t, r, "name")
		if _, ok := products[name]; ok || !fs.ID(name) {
			t.Fatal("setup name")
		}
		args := []string{"branch", op, "-runs", runs, "-workspace", work}
		var derived string
		switch op {
		case "baseline":
			m := take[string](t, r, "manifest")
			var src string
			switch m {
			case "t01/base", "t01/user":
				src = "../../examples/p02-three-maps/"
			case "anchors/base", "anchors/across", "anchors/split", "anchors/rewritten", "anchors/ambiguous":
				src = samples + "/"
			default:
				t.Fatal("unknown synthetic manifest")
			}
			src += m + ".manifest.json"
			var manifest struct{ Synthetic bool }
			must(t, json.Unmarshal(data(t, src), &manifest))
			if !manifest.Synthetic {
				t.Fatal("synthetic only")
			}
			args = []string{"baseline", "run", "-manifest", src, "-runs", runs}
		case "proposal":
			base := take[string](t, r, "base")
			in := branch.Input{RequestID: name, Base: branch.Base{Run: products[base].Run}, Scope: take[string](t, r, "scope"), Changes: take[[]branch.Change](t, r, "changes"), Reason: take[string](t, r, "reason"), Label: name, Purpose: "合成位置核对", CreatedBy: author}
			if archives[base] == nil || archives[base].Declaration.Branch.ID != "base" || in.Scope != "batch" || !reflect.DeepEqual(in.Changes, []branch.Change{{Lever: "dedupe", Old: "text", New: "all"}}) {
				t.Fatal("not synthetic T01 proposal")
			}
			p := filepath.Join(work, "synthetic-input.json")
			must(t, os.WriteFile(p, marshal(t, in), 0600))
			args[1] = "propose"
			args = append(args, "-in", p)
		case "preview":
			args = append(args, "-proposal", products[take[string](t, r, "proposal")].ID)
		case "authorize":
			prev := products[take[string](t, r, "preview")]
			if prev.Status != "succeeded" || !prev.InScope || prev.Proposal == "" {
				t.Fatal("preview not eligible")
			}
			args = append(args, "-proposal", prev.Proposal, "-preview", strconv.Itoa(prev.Version), "-by", author, "-limit", "1")
		case "run":
			derived = products[take[string](t, r, "proposal")].ID
			args = append(args, "-proposal", derived, "-authorization", products[take[string](t, r, "authorization")].ID, "-request-id", name, "-by", author)
		default:
			t.Fatal("unknown setup op", op)
		}
		exhausted(t, r)
		cmd := exec.Command(bin, args...)
		if op == "authorize" {
			// The CLI requires a terminal. Only the reviewed synthetic preview
			// above gets a single-use confirmation in this isolated workspace.
			const terminal = `import os,pty,sys,subprocess
m,s=pty.openpty()
os.write(m,"我授权运行这些提案\n".encode())
sys.exit(subprocess.call(sys.argv[1:],stdin=s))`
			cmd = exec.Command("/usr/bin/python3", append([]string{"-I", "-c", terminal, bin}, args...)...)
		}
		out, err := cmd.Output()
		if err != nil {
			t.Fatalf("setup %s %s: %v", op, name, err)
		}
		var res result
		if op == "baseline" {
			lines := strings.Split(strings.TrimSpace(string(out)), "\n")
			_, err = fmt.Sscanf(lines[len(lines)-1], "run %s sha256 %s", &res.Run, &res.Digest)
			must(t, err)
		} else {
			must(t, json.Unmarshal(out, &res))
		}
		products[name] = res
		if op == "baseline" || op == "run" {
			dir := filepath.Join(runs, res.Run)
			v, e := baseline.OpenVerified(dir)
			must(t, e)
			if v.Record.Status != "succeeded" || v.RunSHA256() != res.Digest || !v.Manifest.Synthetic {
				v.Close()
				t.Fatal("unverified run", name)
			}
			v.Close()
			a := lineage.Open(dir)
			if !a.Eligibility.OK() || !a.Declaration.Synthetic || a.Declaration.Study.ID != "t01" || op == "run" && a.Declaration.Branch.ID != derived {
				t.Fatal("lineage", name)
			}
			archives[name] = a
		}
		t.Log("setup", op, name, "OK")
	}
	f := fixtures{runs: runs, places: map[string]Place{}}
	for name, p := range doc.Places {
		a := archives[p.Run]
		if a == nil {
			t.Fatal("unknown archive", name)
		}
		branchID := a.Declaration.Branch.ID
		if p.Branch != "" && p.Branch != branchID && products[p.Branch].ID != branchID {
			t.Fatal("wrong branch", name)
		}
		ctx := lineage.Context{Study: "t01", Branch: branchID, Run: a.ID, Map: p.Map, Object: p.Object, Sample: []string{}}
		if p.Object.Kind == "run" && p.Object.ID == p.Run {
			ctx.Object.ID = a.ID
		}
		var keys []string
		if p.Object.Kind == "selection" {
			if p.Object.ID != "same-text" {
				t.Fatal("unknown selection")
			}
			keys = []string{"c00638", "c00650"}
			f.selection, f.selectionFile = selectPair(t, runs, work, ctx, keys)
			ctx.Object.ID = f.selection.ID
		}
		loc, e := a.Locate(ctx, p.Map, keys)
		must(t, e)
		if !reflect.DeepEqual(loc.Back, ctx) || len(loc.Highlight) == 0 || len(loc.Missing) > 0 {
			t.Fatal("location", name)
		}
		digest := products[p.Run].Digest
		f.places[name] = Place{branchID, a.ID, digest, p.Map, Object{ctx.Object.Kind, ctx.Object.ID, digest}, ctx}
	}
	return f
}

// Exercise the existing P02 owner on a private loopback listener only.
// No proxy, redirect or remote service is used.
func selectPair(t *testing.T, runs, work string, c lineage.Context, keys []string) (Selection, string) {
	in, closeIn := io.Pipe()
	out, writer := io.Pipe()
	done := make(chan error, 1)
	go func() {
		e := serve.Run(context.Background(), runs, work, "127.0.0.1:0", in, writer)
		writer.CloseWithError(e)
		done <- e
	}()
	defer func() { closeIn.Close(); must(t, <-done) }()
	var info struct{ URL, Token string }
	must(t, json.NewDecoder(out).Decode(&info))
	if !strings.HasPrefix(info.URL, "http://127.0.0.1:") {
		t.Fatal("local endpoint required")
	}
	c.Object = lineage.Object{Kind: "record", ID: keys[1]}
	body := marshal(t, map[string]any{"request_id": fs.Hash([]byte(c.Run + "/same-text"))[:32], "context": c, "items": []Piece{{c.Run, keys[0], 0, 8}, {c.Run, keys[1], 0, 8}}, "note": "合成同文选区"})
	req, e := http.NewRequest("POST", info.URL+"/v1/selections", bytes.NewReader(body))
	must(t, e)
	req.Header.Set("Authorization", "Bearer "+info.Token)
	req.Header.Set("Content-Type", "application/json")
	client := http.Client{Transport: &http.Transport{DisableKeepAlives: true}, Timeout: 30 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	resp, e := client.Do(req)
	if e != nil {
		t.Fatal("local selection failed")
	}
	defer resp.Body.Close()
	var sel struct{ ID, Status string }
	must(t, json.NewDecoder(resp.Body).Decode(&sel))
	if resp.StatusCode/100 != 2 || sel.Status != "ok" || !fs.ID(sel.ID) {
		t.Fatal("selection unavailable", resp.StatusCode)
	}
	p := filepath.Join(work, "selections", sel.ID, "selection.json")
	return Selection{ID: sel.ID, SHA256: fs.Hash(data(t, p))}, p
}

func TestP05(t *testing.T) {
	t.Parallel()
	var doc suite
	must(t, fs.Decode(data(t, samples+"/scenarios.json"), &doc))
	if doc.Schema != "ariadne.p05-scenarios/v1" {
		t.Fatal("schema")
	}
	f := prepare(t, doc)
	t.Log("resolved places", len(f.places))
	replaySuite(t, f, doc.Scenarios)
	t.Run("anchors", func(t *testing.T) { anchorCases(t, f) })
}
