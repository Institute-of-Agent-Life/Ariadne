package baseline

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"os"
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

	// A second mark that a decoder drops makes the first one unclear.
	ledger := read(t, f.ledger())
	write(t, f.ledger(), strings.Replace(ledger, "{", "{\"simu\u200blated\":null,", 1))
	if _, err := OpenSimulated(dir); err == nil || !strings.Contains(err.Error(), "不明确") {
		t.Fatal(err)
	}
	write(t, f.ledger(), ledger)

	// A record without the mark, sealed again, still contradicts its manifest.
	for _, mark := range []*Simulation{nil, {f.m.Simulated.Plan, "zero", 4}} {
		remark(t, f, dir, mark)
		if _, err := OpenVerified(dir); !errors.Is(err, ErrSimulated) {
			t.Fatal(err)
		}
		if _, err := OpenSimulated(dir); err == nil || !strings.Contains(err.Error(), "模拟标记") {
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

// The mark counts by its name, in each of the three files. A decoder drops some of
// these without a word.
func TestMarkIsDecidedByItsName(t *testing.T) {
	spellings := map[string]string{"null": `"simulated":null,`, "case": `"Simulated":null,`, "fold": `"ſimulated":null,`, "hidden": "\"simu\u200blated\":null,",
		"twice": `"simulated":{"plan":{"study":{"id":"x","synthetic":true},"kind":"simulation","id":"p","version":1,"sha256":"` + strings.Repeat("0", 64) + `"},"scenario":"z","rep":1},"simulated":null,`}
	for place := range 3 {
		for name, mark := range spellings {
			f := setup(t)
			f.save()
			line, _, err := Run(f.manifest, f.runs)
			must(t, err)
			dir := filepath.Join(f.runs, strings.Fields(line)[1])
			files := []string{filepath.Join(dir, "manifest.json"), filepath.Join(dir, "run.json"), f.ledger()}
			for i, file := range files {
				must(t, os.Chmod(file, 0o600))
				old := read(t, file)
				text := old
				if i == place {
					text = strings.Replace(old, "{", "{"+mark, 1)
				}
				write(t, file, text)
				for _, later := range files[i+1:] {
					must(t, os.Chmod(later, 0o600))
					write(t, later, strings.ReplaceAll(read(t, later), sum(old), sum(text)))
				}
			}
			where := []string{"manifest", "record", "receipt"}[place] + " " + name
			if _, err := OpenVerified(dir); err == nil {
				t.Error("open", where)
			}
			if _, _, err := OpenPartial(dir, nil); err == nil {
				t.Error("partial", where)
			}
			if !Marked(dir) {
				t.Error("guard", where)
			}
			if _, err := Compare(dir, io.Discard); err == nil {
				t.Error("compare", where)
			}
			if err := Accept(dir, "somebody", "note", io.Discard); err == nil {
				t.Error("accept", where)
			}
			absent(t, filepath.Join(dir, comparisonFile))
		}
	}
	// A second receipt counts even if nobody can decode it, and wherever it is.
	for _, c := range []struct {
		line string
		ok   bool
	}{
		{`{"type":"run","run_id":"ID","simulated":true}`, false}, {`{"type":"run","run_id":"ID","simulated":"x"}`, false},
		{`{"simulated":[1],"type":"run","run_id":"ID"}`, false}, {`{"type":7,"run_id":"ID","Simulated":null}`, false},
		{`{"type":"run","run_id":"ID","simulated":{"plan":`, false}, {`{"type":"accept_intent","run_id":"ID","simulated":1}`, false},
		{`{"type":"run","run_id":"another","simulated":true}`, true}, {`{"type":"run","run_id":7,"simulated":true}`, true},
		{`{"type":"run","run_id":"ID","status":`, true}, {`{"type":"run","run_id":"ID","status":7}`, true}, {`simulated ID`, true},
	} {
		for _, before := range []bool{true, false} {
			f := setup(t)
			f.save()
			line, _, err := Run(f.manifest, f.runs)
			must(t, err)
			id := strings.Fields(line)[1]
			dir := filepath.Join(f.runs, id)
			old, extra := read(t, f.ledger()), strings.ReplaceAll(c.line, "ID", id)+"\n"
			if write(t, f.ledger(), old+extra); before {
				write(t, f.ledger(), extra+old)
			}
			if Marked(dir) == c.ok {
				t.Error("guard", before, c.line)
			}
			_, whole := OpenVerified(dir)
			_, _, part := OpenPartial(dir, nil)
			_, compared := Compare(dir, io.Discard)
			for name, err := range map[string]error{"open": whole, "partial": part, "compare": compared, "accept": Accept(dir, "somebody", "note", io.Discard)} {
				if c.ok && err != nil || !c.ok && !errors.Is(err, ErrSimulated) {
					t.Error(name, before, c.line, err)
				}
			}
			if !c.ok {
				absent(t, filepath.Join(dir, acceptanceFile))
			}
		}
	}
	for name, mark := range spellings {
		f := setup(t)
		f.save()
		write(t, f.manifest, strings.Replace(read(t, f.manifest), "{", "{"+mark, 1))
		if _, _, err := Run(f.manifest, f.runs); err == nil {
			t.Error("run", name, err)
		}
		if _, err := os.Stat(f.runs); err == nil {
			t.Error("folder", name)
		}
	}
	f := setup(t)
	f.m.Derivation = &Derivation{Mode: "run", Changes: []LeverChange{}}
	f.m.Reference = Reference{Kind: "none"}
	f.m.Confirmation = &Confirmation{By: "someone"}
	f.save()
	_, digest, err := decode([]byte(read(t, f.manifest)))
	must(t, err)
	f.m.Confirmation.Digest = digest
	f.save()
	plain := read(t, f.manifest)
	for name, mark := range spellings {
		write(t, f.manifest, strings.Replace(plain, "{", "{"+mark, 1))
		_, _, err = RunDerived(f.manifest, f.runs, func(*Derivation, string) error { t.Error("reserved", name); return nil })
		if !errors.Is(err, ErrSimulated) {
			t.Error(name, err)
		}
		absent(t, f.runs)
	}
	write(t, f.manifest, plain)
	reserved := false
	_, _, err = RunDerived(f.manifest, f.runs, func(*Derivation, string) error { reserved = true; return nil })
	must(t, err)
	if !reserved {
		t.Error("an ordinary derivation")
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

// A receipt with the mark may turn up while a run is being accepted.
func TestMarkDuringAcceptance(t *testing.T) {
	for place := range 5 {
		for _, late := range []bool{false, true} {
			f := setup(t)
			f.save()
			line, _, err := Run(f.manifest, f.runs)
			must(t, err)
			id := strings.Fields(line)[1]
			dir := filepath.Join(f.runs, id)
			mark := func() {
				if place == 0 {
					write(t, f.ledger(), read(t, f.ledger())+`{"type":"run","run_id":"`+id+`","simulated":true}`+"\n")
				} else if place < 3 {
					name := filepath.Join(dir, []string{"run.json", "manifest.json"}[place-1])
					must(t, os.Chmod(name, 0o600))
					write(t, name, strings.Replace(read(t, name), "{", `{"simulated":null,`, 1))
				}
				if place == 4 { // without a mark, but not what was checked
					name := filepath.Join(dir, "manifest.json")
					must(t, os.Chmod(name, 0o600))
					write(t, name, read(t, name)+" ")
				}
			}
			fine := place == 3 // nothing is marked
			check := func(what string, err error) {
				t.Helper()
				// The inventory is the first to miss the old manifest.
				if (err == nil) != fine || !fine && place != 2 && place != 4 && !errors.Is(err, ErrSimulated) {
					t.Fatal(what, place, late, err)
				}
			}
			var old []string
			if !late {
				for _, name := range []string{f.ledger(), filepath.Join(dir, "run.json"), filepath.Join(dir, "manifest.json")} {
					old = append(old, name, read(t, name))
				}
				// A comparison is published for formal runs only.
				_, err = reviewer{beforePublish: mark}.compare(dir, io.Discard)
				check("compare", err)
				if !fine {
					absent(t, filepath.Join(dir, comparisonFile))
				}
				for i := 0; i < len(old); i += 2 {
					write(t, old[i], old[i+1])
				}
			}
			_, err = Compare(dir, io.Discard)
			must(t, err)
			v := reviewer{}
			if late {
				v.beforeCreate = func(*os.Root, string) { mark() }
			} else {
				v.syncReceipt = func(f *os.File) error { defer mark(); return f.Sync() }
			}
			check("accept", v.accept(dir, "somebody", "note", io.Discard))
			if !late && !fine {
				absent(t, filepath.Join(dir, acceptanceFile))
			} else if read(t, filepath.Join(dir, acceptanceFile)) == "" {
				t.Fatal("the file has to stay")
			}
			if strings.Contains(read(t, f.ledger()), `"type":"accepted"`) != fine {
				t.Fatal("accepted", place, late)
			}
		}
	}
}

// The receipts are read once more when an acceptance file changes under the reader.
// What they say by then counts.
func TestMarkWhileReadingAnAcceptance(t *testing.T) {
	for _, marked := range []bool{false, true} {
		f := setup(t)
		f.save()
		line, _, err := Run(f.manifest, f.runs)
		must(t, err)
		id := strings.Fields(line)[1]
		dir := filepath.Join(f.runs, id)
		_, err = Compare(dir, io.Discard)
		must(t, err)
		must(t, Accept(dir, "somebody", "note", io.Discard))
		file := filepath.Join(dir, acceptanceFile)
		v := reviewer{readOnly: true, beforeAcceptanceOpen: func() {
			text := read(t, file)
			must(t, os.Remove(file))
			write(t, file, text)
			if marked {
				write(t, f.ledger(), read(t, f.ledger())+`{"type":"run","run_id":"`+id+`","simulated":true}`+"\n")
			}
		}}
		r, err := v.loadReview(dir, io.Discard)
		if marked != errors.Is(err, ErrSimulated) || !marked && err != nil {
			t.Fatal(marked, err)
		}
		if err == nil {
			r.close()
		}
	}
}
