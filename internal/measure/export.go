package measure

import (
	"bytes"
	"encoding/csv"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"time"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/baseline"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/library"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/refs"
	fs "github.com/Institute-of-Agent-Life/Ariadne/internal/session/versionfs"
)

// Run is an archived run with the digests of the data that it read.
type Run struct {
	Ref      refs.Ref
	Inputs   map[string]string // by path
	Outputs  []string
	Manifest json.RawMessage
}

// Runs lists the runs of a study that may serve as evidence. It takes no lock of
// the study. Unread are those that nobody can check, whosever they are.
type Runs interface {
	List(study refs.Study) (runs []Run, unread []string, err error)
}

// Archive lists the archived runs that Trust gives to a study.
type Archive struct{ refs.Archive }

func (a Archive) List(study refs.Study) ([]Run, []string, error) {
	out, unread := []Run{}, []string{}
	if a.Trust == nil {
		return nil, nil, refs.ErrKind
	}
	ids, err := a.finished()
	if err != nil {
		return nil, nil, err
	}
	for _, id := range ids {
		v, err := baseline.OpenVerified(filepath.Join(a.Runs, id))
		if errors.Is(err, baseline.ErrSimulated) {
			continue
		}
		if err != nil {
			// Whose it is cannot be known, so nobody is told that all were read.
			unread = append(unread, id)
			continue
		}
		run := Run{Ref: refs.Ref{Study: study, Kind: "run", ID: id, SHA256: v.RunSHA256()}, Inputs: map[string]string{}, Outputs: []string{}}
		for _, f := range v.Manifest.Files {
			if f.Role == "input" { // a script is no data, whatever is in it
				run.Inputs[f.Path] = f.SHA256
			}
		}
		for _, o := range v.Record.Outputs {
			run.Outputs = append(run.Outputs, o.Path)
		}
		run.Manifest, err = json.Marshal(v.Manifest)
		v.Close()
		if err != nil {
			return nil, nil, err
		}
		if a.Trust(study, id, run.Ref.SHA256) == nil {
			out = append(out, run)
		}
	}
	return out, unread, nil
}

// finished names the runs that have a result, and those that are in the register of the
// archive although nothing of them is left. One that is in neither is not known.
func (a Archive) finished() ([]string, error) {
	names, err := filepath.Glob(filepath.Join(a.Runs, "*", "run.json"))
	if err != nil {
		return nil, err
	}
	for i := range names {
		names[i] = filepath.Base(filepath.Dir(names[i]))
	}
	b, err := os.ReadFile(filepath.Join(a.Runs, "RECEIPTS.jsonl"))
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}
	for line := range bytes.Lines(b) {
		var x struct {
			Type      string `json:"type"`
			Run       string `json:"run_id"`
			Simulated bool   `json:"simulated"`
		}
		if json.Unmarshal(line, &x) == nil && x.Type == "run" && fs.ID(x.Run) && !x.Simulated {
			names = append(names, x.Run)
		}
	}
	slices.Sort(names)
	return slices.Compact(names), nil
}

// Export is a table that was made of a measurement, with a note that names the study
// and the version. The table alone does not say that: without a row it is the same
// for all. BareSHA256 is what it would be without the version in its rows, as
// somebody could have made it by hand.
type Export struct {
	Seq         int      `json:"seq"`
	Measurement refs.Ref `json:"measurement"`
	Files
	BareSHA256 string     `json:"bare_sha256"`
	Rows       int        `json:"rows"`
	By         refs.Actor `json:"by"`
	At         time.Time  `json:"at"`
}

// Files are the digests of the two that a run has to read.
type Files struct {
	CSVSHA256  string `json:"csv_sha256"`
	NoteSHA256 string `json:"note_sha256"`
}

// readBy says whether a run has read both, or at least the numbers.
func (e *Export) readBy(run *Run) (both, numbers bool) {
	has := func(sha string) bool {
		for _, x := range run.Inputs {
			if x == sha {
				return true
			}
		}
		return false
	}
	csv := has(e.CSVSHA256)
	return csv && has(e.NoteSHA256), csv || has(e.BareSHA256)
}

// Exported has the bytes of both files.
type Exported struct {
	Export
	CSV  []byte `json:"-"`
	Note []byte `json:"-"`
}

type ExportRequest struct {
	RequestID   string   `json:"request_id"`
	Measurement refs.Ref `json:"measurement"`
}

var header = []string{"unit", "start", "numerator", "denominator", "undetermined", "score", "low", "high", "missing", "measurement"}

// csv writes a result for a run to read. An empty score has its reason beside it.
func (r *Result) csv() (full, bare []byte, err error) {
	of := func(x *string) string {
		if x == nil {
			return ""
		}
		return *x
	}
	id := r.Measurement.ID + "@" + strconv.Itoa(r.Measurement.Version)
	rows := [][]string{header}
	for _, x := range r.Rows {
		start, low, high := "", "", ""
		if x.Start != nil {
			start = x.Start.Format(time.RFC3339)
		}
		if b := x.Bounds; b != nil {
			low, high = of(b.ScoreLow), of(b.ScoreHigh)
		}
		rows = append(rows, []string{x.Unit, start, x.Numerator, strconv.Itoa(x.Denominator), strconv.Itoa(x.Undetermined), of(x.Score), low, high, string(x.Missing), id})
	}
	if full, err = lines(rows); err != nil {
		return nil, nil, err
	}
	for i := range rows {
		rows[i] = rows[i][:len(header)-1]
	}
	bare, err = lines(rows)
	return full, bare, err
}

// files makes the table and its note.
func (r *Result) files() (csv, note, bare []byte, err error) {
	if csv, bare, err = r.csv(); err == nil {
		note, err = json.MarshalIndent(map[string]any{"study": r.Dataset.Study, "measurement": r.Measurement, "csv_sha256": hash(csv)}, "", "  ")
	}
	return csv, note, bare, err
}

func lines(rows [][]string) ([]byte, error) {
	var b bytes.Buffer
	w := csv.NewWriter(&b)
	err := w.WriteAll(rows)
	return b.Bytes(), err
}

// Export writes the file of a measurement and registers its digest. The same
// measurement always gives the same file.
func (s *Store) Export(study refs.Study, by refs.Actor, q ExportRequest) (*Exported, error) {
	if !by.IsResearcher() {
		return nil, refs.ErrIdentity
	}
	done, ok, err := s.Journal.Answered(s.request(study, by, q.RequestID, "measure_export", q))
	if err != nil {
		return nil, err
	}
	if !ok {
		if done, err = s.export(study, by, q); err != nil {
			return nil, err
		}
	}
	o, err := sole(done, "measure_export")
	if err != nil {
		return nil, err
	}
	out := &Exported{}
	if out.Export, err = refs.Read[Export](o); err != nil {
		return nil, err
	}
	if out.CSV, err = s.kept(study, out.CSVSHA256); err != nil {
		return nil, err
	}
	if out.Note, err = s.kept(study, out.NoteSHA256); err != nil {
		return nil, err // one file without the other is no export
	}
	return out, nil
}

// export notes what the table says before it is stored, so the same request can be
// answered again without that.
func (s *Store) export(study refs.Study, by refs.Actor, q ExportRequest) (none refs.Result, err error) {
	r, err := s.result(study, q.Measurement)
	if err != nil {
		return none, err
	}
	if err = s.noting(study, by, r.tells(nil, r.Rows)); err != nil {
		return none, err
	}
	csv, note, bare, err := r.files()
	if err != nil {
		return none, err
	}
	x := Export{Measurement: q.Measurement, Rows: len(r.Rows), BareSHA256: hash(bare)}
	if x.CSVSHA256, err = s.keep(study, csv); err != nil {
		return none, err
	}
	if x.NoteSHA256, err = s.keep(study, note); err != nil {
		return none, err
	}
	return s.write(study, by, q.RequestID, "measure_export", q, func(r *Reader, tx *refs.Tx) error {
		if _, err := load[Measurement](r, "measurement", q.Measurement); err != nil {
			return err
		}
		return add(tx, "measure_export", refs.Sole, func(seq int) any {
			x.Seq, x.By, x.At = seq, tx.By(), tx.At()
			return x
		})
	})
}

// Use is a place where a measurement counts. The core finds it. Nobody can say
// that there is one.
type Use struct {
	Consumer refs.Ref `json:"consumer"`
	Elements []string `json:"elements"` // of a model
	Outputs  []string `json:"outputs"`  // of a run, among them its tables
	// Confirmed is false for a run that read the same numbers without the note that
	// says of which version they are. That is no use.
	Confirmed bool        `json:"confirmed"`
	Text      string      `json:"text"`
	Notes     []UseRecord `json:"notes"`
}

const unconfirmed = "未确认：数值相同，但没有同时读入写明测量版本的说明文件"

// UseRecord is what the researcher adds to a use that there is.
type UseRecord struct {
	Seq         int      `json:"seq"`
	Measurement refs.Ref `json:"measurement"`
	Purpose
	By refs.Actor `json:"by"`
	At time.Time  `json:"at"`
}

type Purpose struct {
	Consumer  refs.Ref `json:"consumer"`
	Transform string   `json:"transform"`
	Window    string   `json:"window"`
	Purpose   string   `json:"purpose"`
}

type NoteRequest struct {
	RequestID   string   `json:"request_id"`
	Measurement refs.Ref `json:"measurement"`
	Purpose
}

// What stands in a list of what is unread for a whole source: that some model, entry of
// the dictionary or draft is damaged, or that nobody can tell what runs there are.
const (
	modelsUnread = "models"
	runsUnread   = "runs"
)

// Uses lists all uses of one version of a measurement. Unread are archived runs,
// upgrades and models of which nobody can tell whether they have to do with it.
func (s *Store) Uses(study refs.Study, measurement refs.Ref) (uses []Use, unread []string, err error) {
	exports, notes, moved, lost := []Export{}, []UseRecord{}, false, []string{}
	err = s.Read(study, func(r *Reader) (err error) {
		if _, err = load[Measurement](r, "measurement", measurement); err != nil {
			return err
		}
		if exports, err = readLines[Export](r, "measure_export", refs.Sole); err != nil {
			return err
		}
		if notes, err = readLines[UseRecord](r, "measure_use", refs.Sole); err != nil {
			return err
		}
		moved, lost, err = r.upgraded(measurement)
		return err
	})
	if err != nil {
		return nil, nil, err
	}
	uses, unread, err = s.consumers(study, measurement, exports)
	if len(uses) > 0 || slices.ContainsFunc(unread, func(x string) bool { return !one(x, modelsUnread, runsUnread) }) {
		err = nil // nothing at all would look as if there was no use
	}
	for i := range uses {
		if moved && uses[i].Confirmed && uses[i].Consumer.Kind == "run" {
			uses[i].Text = rerun
		}
		for _, n := range notes {
			if n.Measurement == measurement && n.Consumer == uses[i].Consumer {
				uses[i].Notes = append(uses[i].Notes, n)
			}
		}
	}
	return uses, append(unread, lost...), err
}

// consumers takes no lock, so that it can also be asked while one is held. With an
// error it still gives all that could be read, and unread names the source.
func (s *Store) consumers(study refs.Study, measurement refs.Ref, exports []Export) ([]Use, []string, error) {
	out, unread := []Use{}, []string{}
	var runs []Run
	var noModel, noRun error
	if s.Runs != nil {
		runs, unread, noRun = s.Runs.List(study)
	}
	if s.Causal != nil {
		var list []library.Use
		list, noModel = s.Causal.Uses(study, []refs.Ref{measurement})
		for _, x := range list {
			i := slices.IndexFunc(out, func(u Use) bool { return u.Consumer == x.User })
			if i < 0 {
				i, out = len(out), append(out, Use{Consumer: x.User, Elements: []string{}, Outputs: []string{}, Confirmed: true, Notes: []UseRecord{}})
			}
			if x.Element != "" {
				out[i].Elements = append(out[i].Elements, x.Element)
			}
		}
	}
	for _, run := range runs {
		read, same := false, false
		for _, e := range exports {
			if e.Measurement == measurement {
				both, numbers := e.readBy(&run)
				read, same = read || both, same || numbers
			}
		}
		if !read && !same {
			continue
		}
		u := Use{Consumer: run.Ref, Elements: []string{}, Outputs: list(run.Outputs), Confirmed: read, Notes: []UseRecord{}}
		if !read {
			u.Text = unconfirmed
		}
		out = append(out, u)
	}
	if noModel != nil {
		unread = append(unread, modelsUnread)
	}
	if noRun != nil {
		unread = append(unread, runsUnread)
	}
	return out, unread, errors.Join(noModel, noRun)
}

// Annotate adds what a use is for. One that the core does not find cannot be
// added in this way.
func (s *Store) Annotate(study refs.Study, by refs.Actor, q NoteRequest) (UseRecord, error) {
	var out UseRecord
	done, err := s.write(study, by, q.RequestID, "measure_use", q, func(r *Reader, tx *refs.Tx) error {
		if blank(q.Purpose.Purpose) {
			return invalid("purpose")
		}
		if _, err := load[Measurement](r, "measurement", q.Measurement); err != nil {
			return err
		}
		exports, err := readLines[Export](r, "measure_export", refs.Sole)
		if err != nil {
			return err
		}
		uses, unread, err := s.consumers(study, q.Measurement, exports)
		if !slices.ContainsFunc(uses, func(u Use) bool { return u.Consumer == q.Consumer && u.Confirmed }) {
			switch {
			case err != nil:
				return err
			case q.Consumer.Kind == "run" && slices.Contains(unread, q.Consumer.ID):
				return refs.ErrDamaged
			}
			return refuse("no_such_use")
		}
		return add(tx, "measure_use", refs.Sole, func(seq int) any { return UseRecord{seq, q.Measurement, q.Purpose, tx.By(), tx.At()} })
	})
	if err != nil {
		return out, err
	}
	o, err := sole(done, "measure_use")
	if err != nil {
		return out, err
	}
	return refs.Read[UseRecord](o)
}

// Compared are two archived runs that differ only in the export that they read.
type Compared struct {
	Path   string   `json:"path"` // of the file that differs
	Before refs.Ref `json:"before"`
	After  refs.Ref `json:"after"`
}

// alike compares two runs, of which one has to have read before and the other
// after. If anything else in their manifests differs, a difference in their
// results could come from that.
func (s *Store) alike(study refs.Study, before, after string, a, b refs.Ref) (*Compared, error) {
	if s.Runs == nil {
		return nil, refs.ErrKind
	}
	if a == b { // without a leak both tables are the same
		return nil, refuse("same_run")
	}
	runs, unread, err := s.Runs.List(study)
	if err != nil {
		return nil, err
	}
	find := func(ref refs.Ref, sha string) (*Run, string, error) {
		i := slices.IndexFunc(runs, func(r Run) bool { return r.Ref == ref })
		if slices.Contains(unread, ref.ID) {
			return nil, "", refs.ErrDamaged
		}
		if i < 0 {
			return nil, "", refs.ErrNotFound
		}
		at := []string{}
		for file, x := range runs[i].Inputs {
			if x == sha {
				at = append(at, file)
			}
		}
		if len(at) != 1 {
			return nil, "", refuse("input_differs")
		}
		return &runs[i], at[0], nil
	}
	x, file, err := find(a, before)
	if err != nil {
		return nil, err
	}
	y, other, err := find(b, after)
	if err != nil {
		return nil, err
	}
	if file != other {
		return nil, refuse("input_differs")
	}
	p, err := without(x.Manifest, file)
	if err != nil {
		return nil, err
	}
	q, err := without(y.Manifest, file)
	if err != nil {
		return nil, err
	}
	if !bytes.Equal(p, q) {
		return nil, refuse("manifests_differ")
	}
	return &Compared{file, a, b}, nil
}

// without takes the digest of one input out of a manifest, which names it in two
// places.
func without(manifest []byte, file string) ([]byte, error) {
	var m map[string]any
	d := json.NewDecoder(bytes.NewReader(manifest))
	d.UseNumber()
	if err := d.Decode(&m); err != nil {
		return nil, fmt.Errorf("%w：%w", refs.ErrDamaged, err)
	}
	files, _ := m["files"].([]any)
	for _, x := range files {
		if f, ok := x.(map[string]any); ok && f["path"] == file {
			f["sha256"] = ""
		}
	}
	if r, ok := m["reference"].(map[string]any); ok {
		if digests, ok := r["file_sha256"].(map[string]any); ok && digests[file] != nil {
			digests[file] = ""
		}
	}
	return json.Marshal(m)
}
