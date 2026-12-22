package baseline

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"
)

func passedDir(t *testing.T) string {
	t.Helper()
	f := complete(t)
	return f.file(f.run("succeeded"), "")
}
func journal(dir string) string { return filepath.Join(filepath.Dir(dir), receiptPath) }
func report(dir string) string  { return filepath.Join(dir, "comparison.json") }
func adopted(dir string) string { return filepath.Join(dir, "acceptance.json") }

func mutateJSON(t *testing.T, p string, edit func(map[string]any)) {
	t.Helper()
	var obj map[string]any
	must(t, json.Unmarshal([]byte(read(t, p)), &obj))
	edit(obj)
	b, err := json.Marshal(obj)
	must(t, err)
	write(t, p, string(b)+"\n")
}

type fileState struct {
	Info os.FileInfo
	Data string
}

func snapshotTree(t *testing.T, dir string) map[string]fileState {
	t.Helper()
	states := map[string]fileState{}
	must(t, filepath.Walk(filepath.Dir(dir), func(p string, st os.FileInfo, err error) error {
		if err != nil {
			return err
		}
		state := fileState{Info: st}
		if st.Mode().IsRegular() {
			f, err := os.OpenFile(p, readFlags, 0)
			must(t, err)
			state.Info, err = syncedStat(f)
			must(t, f.Close())
			must(t, err)
			state.Data = read(t, p)
		}
		states[p] = state
		return nil
	}))
	return states
}
func assertUnchanged(t *testing.T, dir string, before map[string]fileState) {
	t.Helper()
	after := snapshotTree(t, dir)
	if len(after) != len(before) {
		t.Fatal("tree changed")
	}
	for p, a := range before {
		b, ok := after[p]
		if !ok || !os.SameFile(a.Info, b.Info) || !a.Info.ModTime().Equal(b.Info.ModTime()) || a.Data != b.Data {
			t.Fatal("changed", p)
		}
	}
}
func rejectBoth(t *testing.T, dir, msg string) {
	t.Helper()
	before := snapshotTree(t, dir)
	done := make(chan error, 1)
	go func() {
		_, err := Compare(dir, io.Discard)
		done <- err
	}()
	if err := await(t, done); err == nil || !strings.Contains(err.Error(), msg) {
		t.Fatalf("compare error %v, want %q", err, msg)
	}
	assertUnchanged(t, dir, before)
	go func() { done <- Accept(dir, "synthetic", "reason", io.Discard) }()
	if err := await(t, done); err == nil || !strings.Contains(err.Error(), msg) {
		t.Fatalf("accept error %v, want %q", err, msg)
	}
	assertUnchanged(t, dir, before)
}

func TestArchiveIntegrity(t *testing.T) {
	for _, mode := range []string{"run_status", "manifest", "missing_receipt", "missing_ledger", "conflict", "receipt_status", "receipt_time", "rename", "temporary", "log", "evidence", "extra", "removed", "symlink", "fifo", "ledger_link", "ledger_fifo", "hardlink"} {
		t.Run(mode, func(t *testing.T) {
			dir := passedDir(t)
			ledger := journal(dir)
			evidence := filepath.Join(dir, "evidence/files/"+script)
			switch mode {
			case "run_status":
				mutateJSON(t, filepath.Join(dir, "run.json"), func(m map[string]any) { m["status"] = "failed" })
			case "manifest":
				write(t, filepath.Join(dir, "manifest.json"), "{}")
			case "missing_receipt":
				write(t, ledger, "")
			case "missing_ledger":
				must(t, os.Remove(ledger))
			case "conflict":
				write(t, ledger, read(t, ledger)+strings.Replace(read(t, ledger), "succeeded", "failed", 1))
			case "receipt_status":
				mutateJSON(t, ledger, func(m map[string]any) { m["status"] = "failed" })
			case "receipt_time":
				mutateJSON(t, ledger, func(m map[string]any) { m["ended_at"] = "other" })
			case "rename", "temporary":
				target := dir + "-renamed"
				if mode == "temporary" {
					target = filepath.Join(filepath.Dir(dir), ".tmp-"+filepath.Base(dir))
				}
				must(t, os.Rename(dir, target))
				dir = target
			case "log":
				write(t, filepath.Join(dir, "logs/probe.tool.stdout"), "changed")
			case "evidence":
				write(t, evidence, "edited")
			case "extra":
				write(t, filepath.Join(dir, "._scratch", "unexpected"), "x")
			case "removed":
				must(t, os.Remove(evidence))
			case "symlink":
				must(t, os.Remove(evidence))
				must(t, os.Symlink("../data/in.csv", evidence))
			case "fifo":
				must(t, os.Remove(evidence))
				fifo(t, evidence)
			case "ledger_link":
				must(t, os.Rename(ledger, ledger+".orig"))
				must(t, os.Symlink(receiptPath+".orig", ledger))
			case "ledger_fifo":
				must(t, os.Remove(ledger))
				fifo(t, ledger)
			case "hardlink":
				requireHardLinks(t)
				must(t, os.Link(ledger, ledger+".link"))
			}
			rejectBoth(t, dir, "")
			absent(t, report(dir))
		})
	}
}

func TestReceiptNoiseAndDeterminism(t *testing.T) {
	dir := passedDir(t)
	p := journal(dir)
	write(t, filepath.Join(dir, "._manifest.json"), appleSample)
	write(t, filepath.Join(dir, ".DS_Store"), finderSample)
	line := read(t, p)
	write(t, p, line+"{bad\n"+line)
	var log bytes.Buffer
	c, err := Compare(dir, &log)
	must(t, err)
	if !c.Reproduced || log.String() != "回執略過 1 行無法解析的記錄。\n" {
		t.Fatal(c, log.String())
	}
	write(t, p, line+"{unfinished")
	before := snapshotTree(t, dir)
	compareTest(t, dir)
	assertUnchanged(t, dir, before)
	log.Reset()
	must(t, Accept(dir, "tester", "", &log))
	if log.String() != "回執略過 1 行無法解析的記錄。\n" {
		t.Fatal(log.String())
	}
	entries := strings.Split(strings.TrimSpace(read(t, p)), "\n")
	for _, offset := range []int{1, 3} {
		if !json.Valid([]byte(entries[len(entries)-offset])) {
			t.Fatal(entries)
		}
	}
	compareTest(t, dir)
}

func TestPublishedMetadata(t *testing.T) {
	for _, tc := range []struct{ name, file, data string }{
		{"orphan", "._x", appleSample},
		{"wrong_magic", "._manifest.json", "ignored"},
		{"bad_finder", ".DS_Store", "x"},
		{"symlink", ".DS_Store", ""},
		{"directory", "._scratch/report", "x"},
		{"empty_directory", ".DS_Store", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := passedDir(t)
			compareTest(t, dir)
			switch tc.name {
			case "symlink":
				must(t, os.Symlink("manifest.json", filepath.Join(dir, tc.file)))
			case "empty_directory":
				must(t, os.Mkdir(filepath.Join(dir, tc.file), 0700))
			default:
				write(t, filepath.Join(dir, tc.file), tc.data)
			}
			rejectBoth(t, dir, "清冊以外的檔案")
		})
	}
}

func TestComparisonTamper(t *testing.T) {
	for _, name := range []string{"reproduced", "gaps", "numeric", "half", "symlink", "fifo", "dangling"} {
		t.Run(name, func(t *testing.T) {
			dir := passedDir(t)
			compareTest(t, dir)
			p := report(dir)
			switch name {
			case "dangling":
				must(t, os.Remove(p))
				must(t, os.Symlink("absent-target", p))
			case "half":
				s := read(t, p)
				write(t, p, s[:len(s)/2])
			case "symlink":
				must(t, os.Remove(p))
				must(t, os.Symlink("manifest.json", p))
			case "fifo":
				must(t, os.Remove(p))
				fifo(t, p)
			default:
				s := read(t, p)
				switch name {
				case "reproduced":
					s = strings.Replace(s, "\"reproduced\": true", "\"reproduced\": false", 1)
				case "gaps":
					s = strings.Replace(s, "\"gaps\": []", "\"gaps\": [\"altered\"]", 1)
				case "numeric":
					s = strings.Replace(s, "\"raw\": \"8\"", "\"raw\": \"666\"", 1)
				}
				if s == read(t, p) {
					t.Fatal("mutation missed")
				}
				write(t, p, s)
			}
			rejectBoth(t, dir, "比較記錄與重算不符，需人工處理")
			absent(t, adopted(dir))
		})
	}
}

func TestAcceptanceTamper(t *testing.T) {
	for _, name := range []string{"swap", "run_json_sha256", "manifest_sha256", "comparison_sha256", "reproduced", "gaps", "by", "at", "note", "deleted", "broken", "missing_intent", "conflicting_accepted", "completion_hash", "one_byte", "fifo", "symlink"} {
		t.Run(name, func(t *testing.T) {
			dir := passedDir(t)
			compareTest(t, dir)
			must(t, Accept(dir, "tester", "checked", io.Discard))
			p := adopted(dir)
			switch name {
			case "swap":
				other := passedDir(t)
				compareTest(t, other)
				must(t, Accept(other, "other", "", io.Discard))
				a, b := read(t, p), read(t, adopted(other))
				write(t, p, b)
				write(t, adopted(other), a)
				rejectBoth(t, other, "採納記錄遺失或不一致，需人工處理")
			case "deleted":
				must(t, os.Remove(p))
			case "broken":
				write(t, p, "{")
			case "fifo":
				must(t, os.Remove(p))
				fifo(t, p)
			case "symlink":
				must(t, os.Remove(p))
				must(t, os.Symlink("manifest.json", p))
			case "missing_intent":
				removeReceipt(t, dir, "accept_intent")
			case "one_byte":
				write(t, p, strings.Replace(read(t, p), "tester", "Tester", 1))
			case "conflicting_accepted", "completion_hash":
				ledger := read(t, journal(dir))
				lines := strings.Split(strings.TrimSpace(ledger), "\n")
				last := lines[len(lines)-1]
				changed := strings.Replace(last, sum(read(t, p)), sum("other"), 1)
				if last == changed {
					t.Fatal("completion not found")
				}
				if name == "conflicting_accepted" {
					write(t, journal(dir), ledger+changed+"\n")
				} else {
					write(t, journal(dir), strings.Replace(ledger, last, changed, 1))
				}
			default:
				var m map[string]any
				must(t, json.Unmarshal([]byte(read(t, p)), &m))
				old, _ := json.Marshal(m[name])
				replacement := "\"modified\""
				if name == "reproduced" {
					replacement = "false"
				} else if name == "gaps" {
					replacement = "[\"changed\"]"
				}
				prefix := "\"" + name + "\": "
				modified := strings.Replace(read(t, p), prefix+string(old), prefix+replacement, 1)
				if modified == read(t, p) {
					t.Fatal("mutation missed")
				}
				write(t, p, modified)
			}
			rejectBoth(t, dir, "採納記錄遺失或不一致，需人工處理")
		})
	}
}

func removeReceipt(t *testing.T, dir, kind string) {
	p := journal(dir)
	lines := strings.Split(read(t, p), "\n")
	found := false
	for i, line := range lines {
		var r map[string]string
		if json.Unmarshal([]byte(line), &r) == nil && r["type"] == kind {
			lines[i] = ""
			found = true
		}
	}
	if !found {
		t.Fatal("missing receipt", kind)
	}
	write(t, p, strings.Join(lines, "\n"))
}

func TestAcceptanceRules(t *testing.T) {
	f := complete(t)
	f.m.Confirmation = nil
	dir := f.file(f.run("succeeded"), "")
	if err := Accept(dir, "tester", "reason", io.Discard); err == nil {
		t.Fatal("no comparison")
	}
	absent(t, report(dir))
	absent(t, adopted(dir))
	c := compareTest(t, dir)
	for _, args := range [][2]string{{" \t", "note"}, {"tester", ""}, {"tester", " \t"}} {
		before := snapshotTree(t, dir)
		if err := Accept(dir, args[0], args[1], io.Discard); err == nil {
			t.Fatal("should reject", args)
		}
		assertUnchanged(t, dir, before)
	}
	must(t, Accept(dir, "tester", "manual", io.Discard))
	var a Acceptance
	must(t, json.Unmarshal([]byte(read(t, adopted(dir))), &a))
	if a.Reproduced || a.By != "tester" || a.Note != "manual" || !reflect.DeepEqual(a.Gaps, c.Gaps) || a.ComparisonSHA256 != sum(read(t, report(dir))) {
		t.Fatal(a)
	}
	before := snapshotTree(t, dir)
	compareTest(t, dir)
	if Accept(dir, "new", "other", io.Discard) == nil {
		t.Fatal("second accept")
	}
	assertUnchanged(t, dir, before)
}

func TestAcceptanceRecovery(t *testing.T) {
	for _, mode := range []string{"intent_only", "before_completion", "intent_write_failure", "completion_write_failure"} {
		t.Run(mode, func(t *testing.T) {
			dir := passedDir(t)
			compareTest(t, dir)
			switch mode {
			case "intent_only", "before_completion":
				must(t, Accept(dir, "first", "", io.Discard))
				removeReceipt(t, dir, "accepted")
				if mode == "intent_only" {
					must(t, os.Remove(adopted(dir)))
				}
			default:
				v := reviewer{}
				v.writeReceipt = func(f *os.File, p []byte) (int, error) {
					if strings.Contains(string(p), "accept_intent") == (mode == "intent_write_failure") {
						return 0, errors.New("injected")
					}
					return f.Write(p)
				}
				if v.accept(dir, "first", "", io.Discard) == nil {
					t.Fatal("unexpected success")
				}
			}
			if mode == "intent_only" || mode == "intent_write_failure" {
				absent(t, adopted(dir))
				must(t, Accept(dir, "second", "", io.Discard))
			}
			before := snapshotTree(t, dir)
			compareTest(t, dir)
			if Accept(dir, "again", "", io.Discard) == nil {
				t.Fatal("adopted twice")
			}
			assertUnchanged(t, dir, before)
		})
	}
}

type acceptResult struct {
	by     string
	code   int
	stderr string
}

func await[T any](t *testing.T, ch <-chan T) T {
	t.Helper()
	select {
	case value := <-ch:
		return value
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for review")
		var zero T
		return zero
	}
}

// Pause each writer at the requested boundary without blocking its competitor.
func pauseAccept(t *testing.T, dir, phase string, names ...string) (func(), <-chan acceptResult) {
	t.Helper()
	arrived := make(chan struct{}, len(names))
	resume := make(chan struct{})
	release := sync.OnceFunc(func() { close(resume) })
	t.Cleanup(release)
	done := make(chan acceptResult, len(names))
	for _, by := range names {
		go func() {
			pause := sync.OnceFunc(func() {
				arrived <- struct{}{}
				select {
				case <-resume:
				case <-time.After(5 * time.Second):
					t.Error("accept pause timed out")
				}
			})
			v := reviewer{}
			switch phase {
			case "initial_open":
				v.beforeAcceptanceOpen = pause
			case "initial_ledger", "final_ledger":
				v.afterLedger = func(final bool) {
					if final == (phase == "final_ledger") {
						pause()
					}
				}
			case "create":
				v.beforeCreate = func(_ *os.Root, _ string) { pause() }
			case "intent":
				v.syncReceipt = func(f *os.File) error {
					if err := f.Sync(); err != nil {
						return err
					}
					pause()
					return nil
				}
			}
			var stderr bytes.Buffer
			code := v.acceptCommand(dir, by, "", io.Discard, &stderr)
			done <- acceptResult{by, code, stderr.String()}
		}()
	}
	for range names {
		await(t, arrived)
	}
	return release, done
}

func competingAccept(t *testing.T, dir string) {
	t.Helper()
	done := make(chan error, 1)
	go func() { done <- Accept(dir, "second", "", io.Discard) }()
	must(t, await(t, done))
}

func checkLoser(t *testing.T, loser acceptResult) {
	t.Helper()
	if loser.code != 2 || !strings.Contains(loser.stderr, "此運行已被採納，採納檔已存在") || strings.Contains(loser.stderr, "需人工處理") || strings.Contains(loser.stderr, "openat") {
		t.Fatal(loser)
	}
}

func checkWinner(t *testing.T, dir, by, original string) {
	t.Helper()
	raw := read(t, adopted(dir))
	var a Acceptance
	must(t, json.Unmarshal([]byte(raw), &a))
	ledger := read(t, journal(dir))
	if a.By != by || !strings.HasPrefix(ledger, original) {
		t.Fatal(a.By, ledger)
	}
	lines := strings.Fields(strings.TrimPrefix(ledger, original))
	if len(lines) != 3 {
		t.Fatal(ledger)
	}
	var receipts [3]acceptanceReceipt
	for i, line := range lines {
		must(t, json.Unmarshal([]byte(line), &receipts[i]))
		r := receipts[i]
		if r.RunID != filepath.Base(dir) || !hashPattern.MatchString(r.AcceptanceSHA256) {
			t.Fatal(r)
		}
	}
	digest := sum(raw)
	if receipts[0].Type != "accept_intent" || receipts[1].Type != "accept_intent" ||
		receipts[0].AcceptanceSHA256 == receipts[1].AcceptanceSHA256 ||
		(receipts[0].AcceptanceSHA256 != digest && receipts[1].AcceptanceSHA256 != digest) ||
		receipts[2] != (acceptanceReceipt{"accepted", filepath.Base(dir), digest}) {
		t.Fatal(receipts)
	}
	before := snapshotTree(t, dir)
	compareTest(t, dir)
	if Accept(dir, "again", "", io.Discard) == nil {
		t.Fatal("second adoption")
	}
	assertUnchanged(t, dir, before)
}

func TestAcceptStaleLedger(t *testing.T) {
	for _, phase := range []string{"initial_ledger", "initial_open", "final_ledger"} {
		for _, mode := range []string{"completed", "tampered"} {
			t.Run(phase+"/"+mode, func(t *testing.T) {
				dir := passedDir(t)
				compareTest(t, dir)
				// A previous abandoned intent must not hide a corrupt adoption.
				if mode == "tampered" {
					entry, err := json.Marshal(acceptanceReceipt{"accept_intent", filepath.Base(dir), sum("abandoned")})
					must(t, err)
					write(t, journal(dir), read(t, journal(dir))+string(entry)+"\n")
				}
				// Model the exFAT inode transition deterministically on either volume.
				// Keep the first inode alive while the competing writer publishes.
				if phase == "initial_open" {
					write(t, adopted(dir), "pending")
				}
				release, done := pauseAccept(t, dir, phase, "first")
				if phase == "initial_open" {
					must(t, os.Rename(adopted(dir), filepath.Join(t.TempDir(), "pending")))
				}
				competingAccept(t, dir)
				if mode == "tampered" {
					write(t, adopted(dir), strings.Replace(read(t, adopted(dir)), "second", "Second", 1))
				}
				before := snapshotTree(t, dir)
				release()
				loser := await(t, done)
				assertUnchanged(t, dir, before)
				if mode == "completed" {
					checkLoser(t, loser)
					compareTest(t, dir)
				} else if loser.code != 2 || !strings.Contains(loser.stderr, "採納記錄遺失或不一致，需人工處理") {
					t.Fatal(loser)
				}
			})
		}
	}
}

func TestConcurrentAccept(t *testing.T) {
	dir := passedDir(t)
	compareTest(t, dir)
	original := read(t, journal(dir))
	release, done := pauseAccept(t, dir, "intent", "first", "second")
	release()
	winner, loser := await(t, done), await(t, done)
	if winner.code != 0 {
		winner, loser = loser, winner
	}
	if winner.code != 0 || winner.stderr != "" {
		t.Fatal(winner, loser)
	}
	checkLoser(t, loser)
	checkWinner(t, dir, winner.by, original)
}

func TestAcceptRevalidation(t *testing.T) {
	for _, mode := range []string{"completed_deleted", "publishing", "comparison", "log", "evidence", "run"} {
		t.Run(mode, func(t *testing.T) {
			dir := passedDir(t)
			compareTest(t, dir)
			release, done := pauseAccept(t, dir, "intent", "first")
			switch mode {
			case "publishing":
				// The competing creator has opened the file but has not written it yet.
				// Append as the other writer would. Truncating and rewriting
				// the ledger can change its identity on exFAT.
				parent, err := os.OpenRoot(filepath.Dir(dir))
				must(t, err)
				defer parent.Close()
				ledger, err := openLedger(parent, true)
				must(t, err)
				entry := acceptanceReceipt{"accept_intent", filepath.Base(dir), sum("second")}
				must(t, (runner{}).appendReceipt(parent, ledger, entry))
				must(t, ledger.Close())
				write(t, adopted(dir), "")
			case "run":
				write(t, filepath.Join(dir, "run.json"), "{}")
			case "completed_deleted":
				competingAccept(t, dir)
				must(t, os.Remove(adopted(dir)))
			case "comparison":
				write(t, report(dir), "{}")
			case "log":
				write(t, filepath.Join(dir, "logs/probe.tool.stdout"), "changed")
			case "evidence":
				write(t, filepath.Join(dir, "evidence/files/"+script), "changed")
			}
			before := snapshotTree(t, dir)
			release()
			result := await(t, done)
			if result.code != 2 || result.stderr == "" {
				t.Fatal("accepted after change", mode)
			}
			assertUnchanged(t, dir, before)
			if mode == "publishing" {
				checkLoser(t, result)
				rejectBoth(t, dir, "採納記錄遺失或不一致，需人工處理")
				return
			}
			absent(t, adopted(dir))
			want := 0
			if mode == "completed_deleted" {
				want = 1
			}
			if strings.Count(read(t, journal(dir)), "\"accepted\"") != want {
				t.Fatal("wrong completion count")
			}
		})
	}
}

func TestAcceptPublicationRace(t *testing.T) {
	for _, mode := range []string{"deleted", "exclusive_exists"} {
		t.Run(mode, func(t *testing.T) {
			dir := passedDir(t)
			compareTest(t, dir)
			original := read(t, journal(dir))
			release, done := pauseAccept(t, dir, "create", "first")
			competingAccept(t, dir)
			if mode == "deleted" {
				must(t, os.Remove(adopted(dir)))
			}
			before := snapshotTree(t, dir)
			release()
			loser := await(t, done)
			if mode == "exclusive_exists" {
				checkLoser(t, loser)
				assertUnchanged(t, dir, before)
				checkWinner(t, dir, "second", original)
				return
			}
			if loser.code != 2 || strings.TrimSpace(loser.stderr) != "此運行已有完成採納記錄，採納檔與回執不一致，需人工處理" {
				t.Fatal(loser)
			}
			ledger := read(t, journal(dir))
			if ledger != before[journal(dir)].Data || strings.Count(ledger, "\"accepted\"") != 1 {
				t.Fatal(ledger)
			}
			var a Acceptance
			must(t, json.Unmarshal([]byte(read(t, adopted(dir))), &a))
			if a.By != "first" {
				t.Fatal(a)
			}
			rejectBoth(t, dir, "採納記錄遺失或不一致，需人工處理")
		})
	}
}

func TestPausedCompare(t *testing.T) {
	dir := passedDir(t)
	v := reviewer{}
	var before map[string]fileState
	v.beforePublish = func() {
		compareTest(t, dir)
		must(t, Accept(dir, "other", "", io.Discard))
		before = snapshotTree(t, dir)
	}
	_, err := v.compare(dir, io.Discard)
	must(t, err)
	assertUnchanged(t, dir, before)
}

func TestAcceptanceNoteUnicode(t *testing.T) {
	dir := passedDir(t)
	compareTest(t, dir)
	must(t, Accept(dir, "tester", "A\u2028B\u2029C", io.Discard))
	compareTest(t, dir)
}

func TestAcceptanceFieldsWithMatchingIntent(t *testing.T) {
	for _, name := range []string{"empty_by", "missing_note", "missing_reproduced", "invalid_time", "wrong_run", "wrong_manifest", "wrong_comparison", "wrong_gaps", "wrong_reproduced", "blank_reason"} {
		t.Run(name, func(t *testing.T) {
			f := complete(t)
			f.m.Confirmation = nil
			dir := f.file(f.run("succeeded"), "")
			compareTest(t, dir)
			must(t, Accept(dir, "synthetic", "explanation", io.Discard))
			p := adopted(dir)
			oldHash := sum(read(t, p))
			mutateJSON(t, p, func(m map[string]any) {
				switch name {
				case "empty_by":
					m["by"] = " "
				case "missing_note":
					delete(m, "note")
				case "missing_reproduced":
					delete(m, "reproduced")
				case "invalid_time":
					m["at"] = ""
				case "wrong_run":
					m["run_json_sha256"] = sum("old")
				case "wrong_manifest":
					m["manifest_sha256"] = sum("old")
				case "wrong_comparison":
					m["comparison_sha256"] = sum("old")
				case "wrong_gaps":
					m["gaps"] = []string{"other"}
				case "wrong_reproduced":
					m["reproduced"] = true
				case "blank_reason":
					m["note"] = "\t"
				}
			})
			ledger := journal(dir)
			write(t, ledger, strings.ReplaceAll(read(t, ledger), oldHash, sum(read(t, p))))
			rejectBoth(t, dir, "採納記錄遺失或不一致，需人工處理")
		})
	}
}

func TestIntegrityAfterCompare(t *testing.T) {
	for _, mode := range []string{"status", "ended_at", "rename", "distinct_completion"} {
		t.Run(mode, func(t *testing.T) {
			dir := passedDir(t)
			compareTest(t, dir)
			p := journal(dir)
			switch mode {
			case "status", "ended_at":
				mutateJSON(t, p, func(m map[string]any) { m[mode] = "changed" })
			case "rename":
				must(t, os.Rename(dir, dir+"-moved"))
				dir += "-moved"
			case "distinct_completion":
				must(t, Accept(dir, "reviewer", "", io.Discard))
				lines := strings.Split(strings.TrimSpace(read(t, p)), "\n")
				last := lines[len(lines)-1]
				write(t, p, read(t, p)+strings.TrimSuffix(last, "}")+",\"additional\":true}\n")
			}
			rejectBoth(t, dir, "")
		})
	}
}

func TestPublishedDirectoryCase(t *testing.T) {
	for _, stage := range []string{"before_compare", "after_compare"} {
		t.Run(stage, func(t *testing.T) {
			dir := passedDir(t)
			if stage == "after_compare" {
				compareTest(t, dir)
			}
			parent, id := filepath.Split(dir)
			renamed := filepath.Join(parent, strings.Replace(id, "T", "t", 1))
			must(t, os.Rename(dir, renamed))
			entries, err := os.ReadDir(parent)
			must(t, err)
			found := false
			for _, e := range entries {
				if e.Name() == id {
					t.Fatal("old entry still present")
				}
				if e.Name() == filepath.Base(renamed) {
					found = true
				}
			}
			if !found {
				t.Fatal("missing renamed entry")
			}
			rejectBoth(t, renamed, "運行目錄名稱")
			original, err := os.Stat(dir)
			if errors.Is(err, os.ErrNotExist) {
				t.Skip("case-sensitive temporary volume, original spelling unavailable")
			}
			must(t, err)
			current, err := os.Stat(renamed)
			must(t, err)
			if !os.SameFile(original, current) {
				t.Fatal("spellings identify different directories")
			}
			rejectBoth(t, dir, "運行目錄名稱")
		})
	}
}

func TestDuplicateCompletion(t *testing.T) {
	dir := passedDir(t)
	compareTest(t, dir)
	must(t, Accept(dir, "first", "", io.Discard))
	ledger := read(t, journal(dir))
	lines := strings.Split(strings.TrimSpace(ledger), "\n")
	write(t, journal(dir), ledger+lines[len(lines)-1]+"\n")
	before := snapshotTree(t, dir)
	compareTest(t, dir)
	if Accept(dir, "second", "", io.Discard) == nil {
		t.Fatal("duplicate completion allowed new adoption")
	}
	assertUnchanged(t, dir, before)
}
