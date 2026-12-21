package branch

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestStageOrder(t *testing.T) {
	t.Parallel()
	f := setup(t, "v86", "merge", nil)
	for _, point := range []string{"registered", "reserved-sync", "reserved-durable", "reserved", "issued", "intent", "started"} {
		t.Run(point, func(t *testing.T) {
			req := f.independent(t, point)
			receipts := filepath.Join(f.runs, "RECEIPTS.jsonl")
			before := read(t, receipts)
			f.interrupt = stopAt(point)
			_, err := f.Run(req)
			f.interrupt = nil
			if !errors.Is(err, errStopped) {
				t.Errorf("did not stop at %s: %v", point, err)
			}
			slot := filepath.Join(f.work, Binding{Authorization: req.Authorization, RequestID: req.RequestID}.use())
			if _, e := os.Stat(slot); os.IsNotExist(e) != (point == "registered" || point == "reserved-sync" || point == "reserved-durable") {
				t.Errorf("reservation already exists at %s", point)
			}
			if !bytes.Equal(before, read(t, receipts)) {
				t.Errorf("program started at %s", point)
			}
			data := read(t, filepath.Join(f.work, "ledger", req.RequestID+".jsonl"))
			if !bytes.HasSuffix(data, []byte("\n")) {
				t.Fatal("incomplete stage")
			}
			var stages []string
			for _, line := range bytes.Split(bytes.TrimSuffix(data, []byte("\n")), []byte("\n")) {
				var v struct {
					Stage     string `json:"stage"`
					RequestID string `json:"request_id"`
				}
				must(t, json.Unmarshal(line, &v))
				if v.RequestID != req.RequestID {
					t.Fatal(v)
				}
				stages = append(stages, v.Stage)
			}
			want := []string{"registered", "reserved"}
			if point == "registered" {
				want = want[:1]
			}
			if point == "started" {
				want = append(want, "started")
			}
			if !slices.Equal(stages, want) {
				t.Fatal(stages)
			}
			f.reopen(t)
			orig := req.RequestID
			req.RequestID += "-fresh"
			result, err := f.Run(req)
			if point == "started" {
				if err == nil || !bytes.Equal(before, read(t, receipts)) {
					t.Fatal("reopened spent quota")
				}
				assertJob(t, f, orig, "unverified", 0)
				return
			}
			must(t, err)
			if result.Status != "succeeded" {
				t.Fatal(result)
			}
			assertJob(t, f, orig, "abandoned", 0)
			retry := req
			retry.RequestID = orig
			if r, e := f.Run(retry); e != nil || r.Status != "abandoned" {
				t.Errorf("abandoned replay: %v %v", r, e)
			}
			req.RequestID += "-again"
			_, err = f.Run(req)
			denied(t, err)
		})
	}
}

// Keep two real sweep keys so a resumed dispatch can exercise the next key.
func TestSweepSpent(t *testing.T) {
	t.Parallel()
	f := setup(t, "t01", "base", func(src string) {
		units := strings.Fields(string(read(t, filepath.Join(src, "t01/reference/base/sample.csv"))))
		args := []string{}
		for _, u := range units[3:] {
			args = append(args, "--restore", u)
		}
		addArgs(t, src, args...)
	})
	s, e := f.CreateSweep(f.base, "restore", "unit")
	must(t, e)
	if len(s.Expected) != 2 {
		t.Fatal(s.Expected)
	}
	for _, mode := range []string{"noSummary", "partial", "summaryOnly", "registered", "onlyStage", "reserved", "issued", "intent"} {
		t.Run(mode, func(t *testing.T) {
			a, e := f.Authorize("tester", mode, []Item{{Sweep: s.ID}}, 1)
			must(t, e)
			point := "started"
			if mode == "onlyStage" {
				point = "registered"
			} else if slices.Contains([]string{"registered", "reserved", "issued", "intent"}, mode) {
				point = mode
			}
			f.interrupt = stopAt(point)
			_, e = f.RunSweep(s.ID, a.ID, mode)
			f.interrupt = nil
			if !errors.Is(e, errStopped) {
				t.Fatal(e)
			}
			key := s.Expected[0]
			slot := filepath.Join(f.work, Binding{Authorization: a.ID, SweepKey: key}.use())
			if mode == "onlyStage" {
				id := hash([]byte(mode + "\n" + key))[:32]
				must(t, os.Remove(filepath.Join(f.work, "requests", id+".json")))
			}
			if mode == "partial" || mode == "summaryOnly" {
				partial, e := f.Summary(s.ID, a.ID)
				must(t, e)
				if partial.Status != "partial" || len(partial.Failed) != 1 || partial.Failed[0].Key != key || partial.Failed[0].Status != "interrupted" {
					t.Fatal("missing interrupted key")
				}
			} else {
				_, e := locked(f.Dispatcher, func() (*int, error) { return nil, nil })
				must(t, e)
			}
			id := hash([]byte(mode + "\n" + key))[:32]
			want := "abandoned"
			if point == "started" || mode == "onlyStage" {
				want = "unverified"
			}
			assertJob(t, f, id, want, 0)
			if point == "started" {
				var u Reservation
				must(t, json.Unmarshal(read(t, slot), &u))
				if u.Result == nil || u.Result.Status != "interrupted" {
					t.Fatal("reservation not interrupted")
				}
				must(t, os.Remove(slot))
				if mode == "summaryOnly" {
					file := filepath.Join(f.work, "ledger", u.RequestID+".jsonl")
					raw, e := os.ReadFile(file)
					if e != nil {
						t.Error("missing stage log", e)
					} else {
						line, _, ok := bytes.Cut(raw, []byte("\n"))
						if !ok || !bytes.Contains(line, []byte(`"stage":"registered"`)) {
							t.Fatal("missing registered stage")
						}
						must(t, os.WriteFile(file, append(line, '\n'), 0600))
					}
				}
			}
			f.reopen(t)
			receipts := filepath.Join(f.runs, "RECEIPTS.jsonl")
			before := read(t, receipts)
			result, e := f.RunSweep(s.ID, a.ID, mode+"-retry")
			if point != "started" && mode != "onlyStage" {
				must(t, e)
				if result.Status != "complete" || len(result.Rows) != 2 {
					t.Fatal("unused key blocked")
				}
				replay, err := f.RunSweep(s.ID, a.ID, mode+"-retry")
				if err != nil || result.SummarySHA256 != replay.SummarySHA256 {
					t.Fatalf("unused registration broke replay: %v", err)
				}
				return
			}
			if e != nil && !errors.Is(e, ErrConflict) {
				t.Fatal(e)
			}
			if e == nil && (len(result.Failed) != 1 || result.Failed[0].Key != key || result.Failed[0].Status != "interrupted") {
				t.Errorf("%s reopened spent key %s, status=%s", mode, key, result.Status)
			}
			for _, line := range bytes.Split(read(t, receipts)[len(before):], []byte("\n")) {
				if len(line) == 0 {
					continue
				}
				var rec struct {
					Run string `json:"run_id"`
				}
				must(t, json.Unmarshal(line, &rec))
				data := read(t, filepath.Join(f.runs, rec.Run, "run.json"))
				var run struct {
					Derivation Binding `json:"derivation"`
				}
				must(t, json.Unmarshal(data, &run))
				if run.Derivation.SweepKey == key {
					t.Fatalf("new run for spent key %s", key)
				}
			}
		})
	}
}

func TestUncertainStage(t *testing.T) {
	t.Parallel()
	f := setup(t, "v86", "merge", nil)
	for _, mode := range []string{"absent", "torn", "unreadable", "reservationOnly", "fragment", "fragmentOnly"} {
		t.Run(mode, func(t *testing.T) {
			req := f.independent(t, mode)
			before := read(t, filepath.Join(f.runs, "RECEIPTS.jsonl"))
			f.interrupt = stopAt("reserved")
			_, err := f.Run(req)
			if !errors.Is(err, errStopped) {
				t.Fatal(err)
			}
			f.interrupt = nil
			file := filepath.Join(f.work, "ledger", req.RequestID+".jsonl")
			data, err := os.ReadFile(file)
			must(t, err)
			line, _, ok := bytes.Cut(data, []byte("\n"))
			if !ok {
				t.Fatal("missing stage")
			}
			switch mode {
			case "absent":
				must(t, os.Remove(file))
			case "torn":
				must(t, os.WriteFile(file, append(line, '\n', '{'), 0600))
			case "unreadable":
				must(t, os.Remove(file))
				must(t, os.Mkdir(file, 0700))
			case "fragment", "fragmentOnly":
				reg := filepath.Join(f.work, "requests", req.RequestID+".json")
				b := read(t, reg)
				must(t, os.WriteFile(reg, b[:len(b)-1], 0600))
				if mode == "fragmentOnly" {
					must(t, os.Remove(file))
				} else {
					must(t, os.WriteFile(file, append(line, '\n'), 0600))
				}
			case "reservationOnly":
				must(t, os.WriteFile(file, append(line, '\n'), 0600))
			}
			if mode != "reservationOnly" {
				must(t, os.Remove(filepath.Join(f.work, Binding{Authorization: req.Authorization, RequestID: req.RequestID}.use())))
			}
			f.reopen(t)
			req.RequestID += "-new"
			_, err = f.Run(req)
			if err == nil || !bytes.Equal(before, read(t, filepath.Join(f.runs, "RECEIPTS.jsonl"))) {
				t.Fatal("uncertain quota released")
			}
		})
	}
}

func TestRunOverridesRegistered(t *testing.T) {
	t.Parallel()
	f := setup(t, "v86", "merge", nil)
	for _, mode := range []string{"published", "unfinished"} {
		t.Run(mode, func(t *testing.T) {
			req := f.independent(t, mode)
			res := f.execute(t, req, 0)
			before := read(t, filepath.Join(f.runs, "RECEIPTS.jsonl"))
			file := filepath.Join(f.work, "ledger", req.RequestID+".jsonl")
			raw := read(t, file)
			var stages []string
			for _, data := range bytes.Split(bytes.TrimSpace(raw), []byte("\n")) {
				var v struct {
					Stage string `json:"stage"`
				}
				must(t, json.Unmarshal(data, &v))
				stages = append(stages, v.Stage)
			}
			if !slices.Equal(stages, []string{"registered", "reserved", "started", "published"}) {
				t.Fatal(stages)
			}
			line, _, _ := bytes.Cut(raw, []byte("\n"))
			must(t, os.WriteFile(file, append(line, '\n'), 0600))
			must(t, os.Remove(filepath.Join(f.work, Binding{Authorization: req.Authorization, RequestID: req.RequestID}.use())))
			if mode == "unfinished" {
				tmp := filepath.Join(f.runs, ".tmp-"+res.Run)
				must(t, os.Rename(filepath.Join(f.runs, res.Run), tmp))
				must(t, os.Remove(filepath.Join(tmp, "run.json")))
			}
			f.reopen(t)
			req.RequestID += "-new"
			_, err := f.Run(req)
			if err == nil || !bytes.Equal(before, read(t, filepath.Join(f.runs, "RECEIPTS.jsonl"))) {
				t.Fatal("released quota despite run evidence")
			}
		})
	}
}

func TestSweepRejectsKeyRequest(t *testing.T) {
	t.Parallel()
	f := setup(t, "t01", "base", func(src string) {
		units := strings.Fields(string(read(t, filepath.Join(src, "t01/reference/base/sample.csv"))))
		var args []string
		for _, unit := range units[3:] {
			args = append(args, "--restore", unit)
		}
		addArgs(t, src, args...)
	})
	s, err := f.CreateSweep(f.base, "restore", "unit")
	must(t, err)
	a, err := f.Authorize("tester", "", []Item{{Sweep: s.ID}}, 1)
	must(t, err)
	first, err := f.RunSweep(s.ID, a.ID, "original")
	must(t, err)
	if first.Status != "complete" {
		t.Fatal(first.Status)
	}
	b := Binding{Authorization: a.ID, SweepKey: s.Expected[0]}
	use, err := readJSON[Reservation](f.Dispatcher.work, b.use())
	must(t, err)
	snapshot := func() string {
		files := map[string]string{}
		for _, dir := range []string{"sweeps/" + s.ID, "sweeps/" + s.ID + "/requests", b.uses()} {
			names, e := list(f.Dispatcher.work, dir)
			must(t, e)
			for _, n := range names {
				if n != "requests" {
					files[dir+"/"+n] = sum(read(t, filepath.Join(f.work, dir, n)))
				}
			}
		}
		files["receipts"] = sum(read(t, filepath.Join(f.runs, "RECEIPTS.jsonl")))
		return string(encode(files))
	}
	before := snapshot()
	_, err = f.RunSweep(s.ID, a.ID, use.RequestID)
	if !errors.Is(err, ErrConflict) {
		t.Errorf("accepted per-key request as transport: %v", err)
	}
	if before != snapshot() {
		t.Error("changed sweep, reservations or receipts")
	}
	raw, err := os.ReadFile(filepath.Join(f.work, "refusals.jsonl"))
	var refusal Refusal
	if err != nil || json.Unmarshal(raw, &refusal) != nil || refusal.RequestID != use.RequestID || refusal.Proposal != s.ID || refusal.Scope != "sweep" || !slices.Equal(refusal.AuthorizationsChecked, []string{a.ID}) {
		t.Error("missing single matching refusal")
	}
	f.reopen(t)
	again, err := f.RunSweep(s.ID, a.ID, "original")
	if err != nil || again.Version != first.Version || again.SummarySHA256 != first.SummarySHA256 || before != snapshot() {
		t.Fatalf("original replay changed: %v", err)
	}
}
