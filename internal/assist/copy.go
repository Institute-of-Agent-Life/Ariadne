package assist

import (
	"encoding/json"
	"errors"
	"io/fs"
	"maps"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"time"
	"unicode"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/baseline"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/budget"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/egress"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/jobs"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/policy"
)

// delivery reads content that passed the disclosure checks for this executor.
func (x *work) delivery(id, sha string) ([]byte, error) {
	var r egress.Record
	raw, err := x.Store.Root.ReadFile("egress/" + id + ".json")
	if err != nil || !jobs.UniqueJSON(raw) || json.Unmarshal(raw, &r) != nil {
		return nil, ErrCopy
	}
	body, err := x.Store.Root.ReadFile("egress/" + id + "/content.json")
	if err != nil || r.ID != id || r.Kind != "stage" || !r.Passed || r.Recipient != x.job.Executor || r.SHA256 != sha || len(body) != r.Bytes || digest(body) != sha || !jobs.UniqueJSON(body) {
		return nil, ErrCopy
	}
	return body, nil
}

// allowed runs under dispatch.lock. Both deliveries must still be authorized by
// the latest policy, for the study and channel of the grant and for the run
// that the job is bound to.
func (x *work) allowed() error {
	o, e := x.object()
	if e != nil {
		return e
	}
	study, e := o.Owner("工作 " + x.job.ID)
	if e != nil {
		return e
	}
	p, e := policy.Current(x.Store, study)
	if e != nil {
		return e
	}
	q, e := p.Authorize(x.job, o, policy.Action(x.job, false))
	if e != nil {
		return e
	}
	// Once the limit is set, the time that the object asks for is fixed too.
	if x.wall != 0 && x.wall != time.Duration(q.Seconds)*time.Second {
		return ErrSetting
	}
	if x.Catalog.Base() != o.BaseRunSHA256 {
		return ErrCopy
	}
	for id, sha := range map[string]string{copyID(x.job.RequestID): x.job.CopySHA256, textID(x.job.RequestID): x.job.InstructionSHA256} {
		if _, e := x.delivery(id, sha); e != nil {
			return e
		}
		r, e := x.Catalog.Standing(x.Store, id, sha)
		if e != nil {
			if errors.Is(e, jobs.ErrUnverified) {
				return e
			}
			return errors.Join(ErrWithdrawn, e)
		}
		if r.Study != q.Study || r.Synthetic != q.Synthetic || r.Channel != q.Channel || r.Recipient != x.job.Executor {
			return ErrCopy
		}
	}
	return nil
}

// load reads the archived run that the job is bound to.
func (x *work) load(study, sha string) error {
	x.base = base{taken: map[string]bool{}, roles: map[string]string{}, scripts: map[string]string{}, bytes: map[string][]byte{}}
	seen := map[string]bool{}
	for id := x.Run; id != ""; {
		if seen[id] || filepath.Base(id) != id {
			return ErrCopy
		}
		seen[id] = true
		v, err := baseline.OpenVerified(filepath.Join(x.Runs, id))
		if err != nil {
			return errors.Join(ErrCopy, err)
		}
		if v.Record.Root != "" {
			x.base.roots = append(x.base.roots, v.Record.Root)
		}
		if id == x.Run {
			err = x.base.read(v)
			if v.RunSHA256() != sha {
				err = ErrCopy
			}
		}
		id = ""
		if d := v.Record.Derivation; d != nil {
			id = d.BaseRun
		}
		v.Close()
		if err != nil {
			return err
		}
	}
	return nil
}

func (b *base) read(v *baseline.VerifiedRun) error {
	for _, step := range v.Manifest.Steps {
		b.reserve(step.Outputs...)
		if step.Stdout != nil {
			b.reserve(*step.Stdout)
		}
	}
	for _, f := range v.Manifest.Files {
		b.reserve(f.Path)
		switch f.Role {
		case "script":
			raw, err := v.Evidence("evidence/files/" + f.Path)
			if err != nil || digest(raw) != f.SHA256 {
				return ErrCopy
			}
			b.scripts[f.Path], b.bytes[f.Path] = f.SHA256, raw
		case "input", "data":
		default:
			continue // supporting files are never part of the copy
		}
		b.roles[f.Path] = f.Role
	}
	return nil
}

// fold compares names as the manifest of a baseline does.
func fold(name string) string { return strings.ToUpper(name) }

func (b *base) reserve(names ...string) {
	for _, name := range names {
		b.taken[fold(path.Clean(name))] = true
	}
}

// reserved reports a new name that the run already uses for something else,
// also as a folder of it or below it.
func (b base) reserved(name string) bool {
	name = fold(name)
	for old := range b.taken {
		if old == name || strings.HasPrefix(old, name+"/") || strings.HasPrefix(name, old+"/") {
			return true
		}
	}
	return false
}

// plain accepts relative paths that mean the same file to every later reader.
func plain(name string) bool {
	return name != "." && fs.ValidPath(name) && !strings.ContainsFunc(name, func(r rune) bool { return r == '\\' || unicode.IsControl(r) })
}

// unfold writes the delivered files into a new folder. It checks every name
// before it creates anything.
func unfold(root *os.Root, dir string, files map[string]string, b base) error {
	folded := map[string]bool{}
	for name := range files {
		same := fold(name)
		if !plain(name) || folded[same] || b.roles[name] == "" {
			return ErrCopy
		}
		folded[same] = true
	}
	if len(files) != len(b.roles) {
		return ErrCopy
	}
	if err := root.MkdirAll(path.Dir(dir), 0700); err != nil {
		return err
	}
	if err := root.Mkdir(dir, 0755); err != nil {
		return err
	}
	for _, name := range slices.Sorted(maps.Keys(files)) {
		if err := root.MkdirAll(path.Dir(dir+"/"+name), 0755); err != nil {
			return err
		}
		f, err := root.OpenFile(dir+"/"+name, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0644)
		if err != nil {
			return errors.Join(ErrCopy, err)
		}
		_, err = f.WriteString(files[name])
		if err = errors.Join(err, f.Close()); err != nil {
			return err
		}
	}
	return nil
}

// prepare does everything that precedes the assistant: settings, copy, first
// listing, profile and the trial of the sandbox.
func (x *work) prepare() (*process, error) {
	if err := x.Store.Locked(x.permitted); err != nil {
		return nil, err
	}
	var err error
	if x.secret, err = x.Channel.secret(); err != nil {
		return nil, err
	}
	object, err := x.object()
	if err != nil {
		return nil, err
	}
	held, err := budget.Held(x.Store, x.job.ID)
	if err != nil {
		return nil, err
	}
	if held.Seconds != max(1, object.WallSeconds) {
		return nil, ErrSetting
	}
	x.wall = time.Duration(held.Seconds) * time.Second
	raw, err := x.delivery(copyID(x.job.RequestID), x.job.CopySHA256)
	if err != nil {
		return nil, err
	}
	var parts []map[string]string
	if json.Unmarshal(raw, &parts) != nil || len(parts) != 1 {
		return nil, ErrCopy
	}
	raw, err = x.delivery(textID(x.job.RequestID), x.job.InstructionSHA256)
	if err != nil {
		return nil, err
	}
	var text []string
	if json.Unmarshal(raw, &text) != nil || len(text) == 0 {
		return nil, ErrCopy
	}
	if err = x.load(object.Study, object.BaseRunSHA256); err != nil {
		return nil, err
	}
	cmd, err := x.command()
	if err != nil {
		return nil, err
	}
	if err = unfold(x.Store.Root, copyDir(x.job.ID), parts[0], x.base); err != nil {
		return nil, err
	}
	if x.before, err = x.list(); err != nil {
		return nil, err
	}
	found := 0
	for _, item := range x.before {
		if want := x.base.scripts[item.Path]; want != "" {
			if item.SHA256 != want {
				return nil, ErrCopy
			}
			found++
		}
	}
	if found != len(x.base.scripts) {
		return nil, ErrCopy
	}
	if err = x.Store.Boundary("assist-copied"); err != nil {
		return nil, err
	}
	return x.confine(cmd, strings.Join(text, "\n\n"))
}
