package ruleset

import (
	"bytes"
	"cmp"
	"encoding/json"
	"errors"
	"slices"
	"time"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/coding"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/refs"
	fs "github.com/Institute-of-Agent-Life/Ariadne/internal/session/versionfs"
)

// Scripts runs the script of a rule in a sandbox. Neither method is called while
// a lock of a study is held.
type Scripts interface {
	// Dispatch starts a job and returns its id. The same request starts one job.
	Dispatch(ScriptJob) (string, error)
	// Receipt reads what a finished job left.
	Receipt(job string) (Receipt, error)
}

// Grant is all that a job of a script is allowed for.
type Grant struct {
	Study        refs.Study `json:"study"`
	Run          *refs.Ref  `json:"run"` // always null
	Dataset      refs.Ref   `json:"dataset"`
	Ruleset      refs.Ref   `json:"ruleset"`
	ScriptSHA256 string     `json:"script_sha256"`
}

// ScriptJob has everything that the sandbox needs. Input has a line for each item
// of the dataset, and the script has to write one line of the output for each of
// them: {"item", "labels"}, where labels are claims or "undetermined".
type ScriptJob struct {
	Grant
	RequestID   string `json:"request_id"`
	InputSHA256 string `json:"input_sha256"`
	Script      []byte `json:"-"`
	Input       []byte `json:"-"`
}

// Receipt binds the output of a job to what went into it.
type Receipt struct {
	Job string `json:"job"`
	Grant
	InputSHA256  string `json:"input_sha256"`
	OutputSHA256 string `json:"output_sha256"`
	Exit         int    `json:"exit"`
	Output       []byte `json:"-"`
}

const mostScript = 1 << 20

func scriptFile(sha string) string { return "rule-scripts/" + sha }

// KeepScript stores a script, which a rule can then name by its digest.
func (s *Store) KeepScript(study refs.Study, by refs.Actor, script []byte) (string, error) {
	if !by.IsResearcher() {
		return "", refs.ErrIdentity
	}
	if len(bytes.TrimSpace(script)) == 0 || len(script) > mostScript {
		return "", invalid("script")
	}
	sha := fs.Hash(script)
	return sha, s.Journal.Keep(study, scriptFile(sha), script)
}

func (s *Store) script(study refs.Study, sha string) ([]byte, error) {
	b, err := s.Journal.Kept(study, scriptFile(sha))
	if err == nil && fs.Hash(b) != sha {
		err = refs.ErrDamaged
	}
	return b, err
}

type TrialRequest struct {
	RequestID string   `json:"request_id"`
	Ruleset   refs.Ref `json:"ruleset"`
	Dataset   refs.Ref `json:"dataset"`
}

// Try starts a job for each script of a ruleset and returns the ids. What the
// jobs find gives no label by itself.
func (s *Store) Try(study refs.Study, by refs.Actor, q TrialRequest) ([]string, error) {
	if !by.IsResearcher() {
		return nil, refs.ErrIdentity
	}
	if !fs.ID(q.RequestID) {
		return nil, invalid("request_id")
	}
	if s.Scripts == nil {
		return nil, refuse("scripts_unavailable")
	}
	var list []string
	var input []byte
	err := s.Read(study, []refs.Study{q.Ruleset.Study}, func(r *Reader) error {
		set, err := load[Ruleset](r, "ruleset", q.Ruleset)
		if err != nil {
			return err
		}
		if list, err = r.scripts(&set); err != nil {
			return err
		}
		f, err := r.Frame(q.Dataset)
		if err == nil {
			input = export(f)
		}
		return err
	})
	if err != nil {
		return nil, err
	}
	if len(list) == 0 {
		return nil, refuse("no_script")
	}
	// One request asks for one thing, whatever the sandbox makes of its id.
	_, err = s.write(study, by, q.RequestID, "rule_try", q, []refs.Study{q.Ruleset.Study}, func(*Reader, *refs.Tx) error { return nil })
	if err != nil {
		return nil, err
	}
	jobs := []string{}
	for _, sha := range list {
		script, err := s.script(q.Ruleset.Study, sha)
		if isMissing(err) {
			err = refs.ErrDamaged // the rule was not saved without it
		}
		if err != nil {
			return nil, err
		}
		// Another study can send the same id, and the sandbox is one for all.
		g := Grant{study, nil, q.Dataset, q.Ruleset, sha}
		job, err := s.Scripts.Dispatch(ScriptJob{Grant: g, RequestID: "s-" + digest([]any{q.RequestID, g})[:32], InputSHA256: fs.Hash(input), Script: script, Input: input})
		if err != nil {
			return nil, err
		}
		jobs = append(jobs, job)
	}
	return jobs, nil
}

// scripts lists the digests of the scripts that decide in a ruleset.
func (r *Reader) scripts(set *Ruleset) ([]string, error) {
	out := []string{}
	for _, x := range set.Steps {
		if x.Rule == nil {
			continue
		}
		rule, err := load[Rule](r, "rule", *x.Rule)
		if err != nil {
			return nil, err
		}
		if sha := rule.Authority.Script; sha != "" && !slices.Contains(out, sha) {
			out = append(out, sha)
		}
	}
	return out, nil
}

type inputLine struct {
	Item       string             `json:"item"`
	Record     string             `json:"record"`
	Version    int                `json:"version"`
	Source     string             `json:"source"`
	Text       *string            `json:"text"`
	Missing    string             `json:"text_missing"`
	EventAt    *time.Time         `json:"event_at"`
	CapturedAt time.Time          `json:"captured_at"`
	Values     map[string]*string `json:"values"`
}

// export writes the items of a dataset as a script reads them. A dataset never
// changes, so this is always the same.
func export(f *coding.Frame) []byte {
	var out bytes.Buffer
	for _, x := range f.Items {
		line := inputLine{Item: x.ID, Record: x.Record, Version: x.Version, Source: x.Source, Missing: string(x.Missing),
			EventAt: x.EventAt, CapturedAt: x.CapturedAt, Values: map[string]*string{}}
		if x.Missing == "" {
			line.Text = &x.Text
		}
		for column := range x.Values {
			line.Values[column] = nil
			if v := x.Column(column); v != "" {
				line.Values[column] = &v
			}
		}
		b, err := json.Marshal(line)
		if err != nil {
			panic(err) // of texts and times, which always have a form
		}
		out.Write(append(b, '\n'))
	}
	return out.Bytes()
}

// outputs is what a script says about each item of a dataset. Nil labels say that
// it could not tell.
type outputs map[string]coding.Labels

func (s *Store) receipts(jobs []string) ([]Receipt, error) {
	if len(jobs) > 0 && s.Scripts == nil {
		return nil, refuse("scripts_unavailable")
	}
	if twice(jobs) || len(jobs) > mostSteps {
		return nil, invalid("jobs")
	}
	out := []Receipt{}
	for _, job := range jobs {
		x, err := s.Scripts.Receipt(job)
		if err != nil {
			return nil, err
		}
		if x.Job != job {
			return nil, refs.ErrDamaged
		}
		out = append(out, x)
	}
	slices.SortFunc(out, func(a, b Receipt) int { return cmp.Compare(a.ScriptSHA256, b.ScriptSHA256) })
	return out, nil
}

// accepted compares receipts with the dataset and the ruleset as they are now, and
// reads the outputs. There has to be just one for each script of the ruleset.
func (r *Reader) accepted(ruleset, dataset refs.Ref, list []Receipt) (map[string]outputs, error) {
	set, err := load[Ruleset](r, "ruleset", ruleset)
	if err != nil {
		return nil, err
	}
	want, err := r.scripts(&set)
	if err != nil {
		return nil, err
	}
	f, err := r.Frame(dataset)
	if err != nil || len(list) == 0 {
		return nil, err // the script that lacks its receipt is named later
	}
	input := fs.Hash(export(f))
	out := map[string]outputs{}
	for _, x := range list {
		if x.Grant != (Grant{r.Study, nil, dataset, ruleset, x.ScriptSHA256}) || !slices.Contains(want, x.ScriptSHA256) || out[x.ScriptSHA256] != nil ||
			x.InputSHA256 != input || fs.Hash(x.Output) != x.OutputSHA256 {
			return nil, refuse("script_receipt_mismatch")
		}
		if x.Exit != 0 {
			return nil, refuse("script_failed")
		}
		if out[x.ScriptSHA256], err = answers(f, x.Output); err != nil {
			return nil, err
		}
	}
	return out, nil
}

func answers(f *coding.Frame, output []byte) (outputs, error) {
	out := outputs{}
	for line := range bytes.Lines(output) {
		var x struct {
			Item   *string        `json:"item"`
			Labels *coding.Labels `json:"labels"`
		}
		if fs.Decode(line, &x) != nil || x.Item == nil || x.Labels == nil {
			return nil, refuse("script_output")
		}
		if _, err := f.Item(*x.Item); err != nil {
			return nil, refuse("script_output")
		}
		if _, ok := out[*x.Item]; ok {
			return nil, refuse("script_output")
		}
		out[*x.Item] = *x.Labels
	}
	if len(out) != len(f.Items) {
		return nil, refuse("script_output") // an item that is left out would look as if nothing applied
	}
	return out, nil
}

// told reads the answer of a script like that of a condition. It is checked as the
// script wrote it, with all that its definition asks for, before any label is renamed
// or joined with one of another rule. So an item for which anything is wrong gets
// nothing from it, and nobody can take it for right under other names. That none
// applies is an answer too.
func (m *machine) told(x *coding.Item, labels coding.Labels) (verdict, coding.Labels) {
	cannot := func(why ...string) (verdict, coding.Labels) { return verdict{is: Unknown, missing: why}, nil }
	if labels == nil {
		return cannot("script_undetermined")
	}
	var no *refused
	if errors.As(coding.ValidateLabels(&m.from, x, labels), &no) {
		return cannot(no.Reasons...)
	}
	if len(labels) == 0 {
		return verdict{is: No}, nil
	}
	out := coding.Labels{}
	for _, c := range labels {
		if m.mapping != nil {
			to := m.names[c.Label]
			if to == "" { // it could be the name of something else here
				return cannot("mapping_missing:" + c.Label)
			}
			if c.Label = to; !m.own.Roles {
				c.Roles = nil
			}
		}
		out = append(out, c)
	}
	return verdict{is: Yes}, out
}
