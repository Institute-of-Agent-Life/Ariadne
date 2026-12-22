package baseline

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"path/filepath"
	"strings"
	"testing"
)

func (f *fixture) simulate() {
	f.m.Simulated = &Simulation{Plan{PlanStudy{"wind", true}, "simulation", "plan", 1, sum("plan")}, "zero", 3}
	f.m.Reference = Reference{Kind: "none"}
}

func loose() *Control {
	return &Control{JobID: "job", Record: func(int, string) error { return nil }, Stop: func() {}}
}

// Every formal entry refuses a run on generated data, and nothing but the
// simulation reads it.
func TestSimulatedRunStaysApart(t *testing.T) {
	f := setup(t)
	f.simulate()
	f.save()
	for _, manifest := range []string{read(t, f.manifest), strings.Replace(read(t, f.manifest), `"simulated":{`, `"simulated":null,"x":{`, 1)} {
		write(t, f.manifest, manifest)
		if _, code, err := Run(f.manifest, f.runs); code != 2 || !errors.Is(err, ErrSimulated) {
			t.Fatal(code, err)
		}
		absent(t, f.runs)
	}
	f.save()
	var seen string
	line, code, err := RunSimulated(f.manifest, f.runs, func(s *Simulation, sha string) error {
		seen = sha
		if *s != *f.m.Simulated {
			t.Fatal(s)
		}
		return nil
	}, loose())
	must(t, err)
	if code != 0 || seen != sum(read(t, f.manifest)) {
		t.Fatal(line, code, seen)
	}
	dir := filepath.Join(f.runs, strings.Fields(line)[1])
	for name, open := range map[string]func() error{
		"open":    func() error { _, err := OpenVerified(dir); return err },
		"partial": func() error { _, _, err := OpenPartial(dir, nil); return err },
		"compare": func() error { _, err := Compare(dir, io.Discard); return err },
		"accept":  func() error { return Accept(dir, "somebody", "note", io.Discard) },
	} {
		if err := open(); !errors.Is(err, ErrSimulated) {
			t.Fatal(name, err)
		}
	}
	absent(t, filepath.Join(dir, comparisonFile))
	v, err := OpenSimulated(dir)
	must(t, err)
	v.Close()
	if *v.Record.Simulated != *f.m.Simulated || !strings.Contains(read(t, f.ledger()), `"simulated":{"plan":`) || !Marked(dir) {
		t.Fatal(v.Record.Simulated)
	}

	// A record without the mark, sealed again, still contradicts its manifest.
	for _, mark := range []*Simulation{nil, {f.m.Simulated.Plan, "zero", 4}} {
		remark(t, f, dir, mark)
		if _, err := OpenVerified(dir); !errors.Is(err, ErrSimulated) {
			t.Fatal(err)
		}
		if _, err := OpenSimulated(dir); err == nil || !strings.Contains(err.Error(), "不一致") {
			t.Fatal(err)
		}
	}
}

// remark puts another mark on a record and seals it again.
func remark(t *testing.T, f *fixture, dir string, mark *Simulation) {
	t.Helper()
	var rec Record
	must(t, json.Unmarshal([]byte(read(t, filepath.Join(dir, "run.json"))), &rec))
	rec.Simulated = mark
	b, err := json.Marshal(rec)
	must(t, err)
	write(t, filepath.Join(dir, "run.json"), string(b))
	b, err = json.Marshal(rec.receipt(sum(string(b))))
	must(t, err)
	write(t, f.ledger(), string(b)+"\n")
}

func TestMarkOnARecordAlone(t *testing.T) {
	f := setup(t)
	f.save()
	line, _, err := Run(f.manifest, f.runs)
	must(t, err)
	dir := filepath.Join(f.runs, strings.Fields(line)[1])
	remark(t, f, dir, nil)
	v, err := OpenVerified(dir)
	must(t, err)
	v.Close()
	remark(t, f, dir, &Simulation{Plan{PlanStudy{"wind", true}, "simulation", "plan", 1, sum("plan")}, "zero", 3})
	if _, err := OpenVerified(dir); !errors.Is(err, ErrSimulated) {
		t.Fatal(err)
	}
	if _, err := OpenSimulated(dir); err == nil {
		t.Fatal("the manifest has no mark")
	}
}

func TestRunSimulatedRefusals(t *testing.T) {
	allow := func(*Simulation, string) error { return nil }
	for name, change := range map[string]func(*fixture){
		"unmarked":        func(f *fixture) { f.m.Simulated = nil; f.m.Derivation = &Derivation{Mode: "run"} },
		"both":            func(f *fixture) { f.m.Derivation = &Derivation{Mode: "run"} },
		"reference":       func(f *fixture) { f.m.Reference.Kind = "output" },
		"plan kind":       func(f *fixture) { f.m.Simulated.Plan.Kind = "design" },
		"plan id":         func(f *fixture) { f.m.Simulated.Plan.ID = "" },
		"plan study":      func(f *fixture) { f.m.Simulated.Plan.Study.ID = "" },
		"plan version":    func(f *fixture) { f.m.Simulated.Plan.Version = 0 },
		"plan digest":     func(f *fixture) { f.m.Simulated.Plan.SHA256 = "x" },
		"scenario":        func(f *fixture) { f.m.Simulated.Scenario = "" },
		"rep":             func(f *fixture) { f.m.Simulated.Rep = 0 },
		"source of truth": func(f *fixture) { f.m.Reference.Env = map[string]string{"tool": "ready"} },
	} {
		f := setup(t)
		f.simulate()
		change(f)
		f.save()
		if line, code, err := RunSimulated(f.manifest, f.runs, allow, loose()); err == nil || code != 2 {
			t.Fatal(name, line, code, err)
		}
		absent(t, f.runs)
	}
	f := setup(t)
	f.simulate()
	f.save()
	no := errors.New("no")
	if _, _, err := RunSimulated(f.manifest, f.runs, func(*Simulation, string) error { return no }, loose()); !errors.Is(err, no) {
		t.Fatal(err)
	}
	if _, _, err := RunSimulated(f.manifest, f.runs, nil, loose()); err == nil {
		t.Fatal("no check")
	}
	if _, _, err := RunSimulated(f.manifest, f.runs, allow, nil); err == nil {
		t.Fatal("no control")
	}
	absent(t, f.runs)
}

func TestMarked(t *testing.T) {
	f := setup(t)
	f.save()
	line, _, err := Run(f.manifest, f.runs)
	must(t, err)
	dir := filepath.Join(f.runs, strings.Fields(line)[1])
	if Marked(dir) {
		t.Fatal("an ordinary run")
	}
	if _, err := OpenSimulated(dir); err == nil {
		t.Fatal("opened an ordinary run as a simulation")
	}
	record, ledger := read(t, filepath.Join(dir, "run.json")), read(t, f.ledger())
	if !Marked(dir + "-none") {
		t.Fatal("a missing run")
	}
	for _, bad := range []string{"", "null", "{", strings.Replace(record, "{", `{"simulated":null,`, 1), strings.Replace(record, "{", `{"Simu\u200blated":1,`, 1)} {
		write(t, filepath.Join(dir, "run.json"), bad)
		if !Marked(dir) {
			t.Fatalf("%.30q", bad)
		}
	}
	write(t, filepath.Join(dir, "run.json"), record)
	for _, bad := range []string{"", strings.Replace(ledger, `"type"`, `"simulated":{"rep":1},"type"`, 1)} {
		write(t, f.ledger(), bad)
		if !Marked(dir) {
			t.Fatalf("%.60q", bad)
		}
	}
	write(t, f.ledger(), ledger)
	if Marked(dir) {
		t.Fatal("restored")
	}
	write(t, filepath.Join(dir, "run.json"), record+strings.Repeat(" ", maxRecord))
	if !Marked(dir) {
		t.Fatal("too large to read")
	}
}

// Without the mark, records and receipts keep their bytes.
func TestUnmarkedBytes(t *testing.T) {
	f := setup(t)
	f.save()
	line, _, err := Run(f.manifest, f.runs)
	must(t, err)
	d := json.NewDecoder(strings.NewReader(read(t, filepath.Join(f.runs, strings.Fields(line)[1], "run.json"))))
	names := []string{}
	_, err = d.Token()
	must(t, err)
	for d.More() {
		key, err := d.Token()
		must(t, err)
		names = append(names, key.(string))
		must(t, d.Decode(&json.RawMessage{}))
	}
	want := "derivation schema run_id manifest_sha256 status refusal started_at ended_at host root environment files reference_files " +
		"env_probes steps outputs originals_unchanged evidence_changed undeclared_files inventory"
	if got := strings.Join(names, " "); got != want {
		t.Fatal(got)
	}
	b, err := json.Marshal((&Record{RunID: "r", ManifestSHA256: "m", Status: "succeeded", EndedAt: "t"}).receipt("s"))
	must(t, err)
	if want := `{"type":"run","run_id":"r","run_json_sha256":"s","manifest_sha256":"m","status":"succeeded","ended_at":"t"}`; string(b) != want {
		t.Fatalf("%s", b)
	}
	b, err = json.Marshal(Manifest{})
	must(t, err)
	if bytes.Contains(b, []byte("simulated")) {
		t.Fatalf("%s", b)
	}
}
