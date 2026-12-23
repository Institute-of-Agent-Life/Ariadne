package bundle

import (
	"archive/zip"
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"time"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/bundle/storage"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/contrast"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/decision"
	decisions "github.com/Institute-of-Agent-Life/Ariadne/internal/decision/record"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/estmodel"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/jobs"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/refs"
)

type roots struct {
	Runs      string `json:"runs"`
	Workspace string `json:"workspace"`
}
type snapshot struct {
	Plan
	members      map[string][]byte
	restrictions *restrictions
}

func digest(i Index) string {
	var tree any
	d := json.NewDecoder(bytes.NewReader(storage.JSON(i)))
	d.UseNumber()
	if d.Decode(&tree) != nil {
		return ""
	}
	return estmodel.SHA(storage.JSON(tree))
}

func clean(e error) error {
	if e == nil {
		return nil
	}
	var v *Error
	if errors.As(e, &v) {
		return v
	}
	return fail(Invalid, "storage")
}

func Preview(runs, workspace string, q Request) (*Plan, error) {
	s, e := capture(runs, workspace, q, "")
	if e != nil {
		return nil, clean(e)
	}
	return &s.Plan, nil
}

func ShareProjection(runs, workspace string, q Request) (map[string]json.RawMessage, error) {
	if q.Profile != Share {
		return nil, fail(Invalid, "profile")
	}
	p, e := Preview(runs, workspace, q)
	if e != nil {
		return nil, e
	}
	return p.Documents, nil
}

// undecided refuses to export a log of decisions that has a gap.
func undecided() error { return fail(Unclassified, "workspace/decisions") }

// hold keeps every writer out. A decision that was cut off has to be completed
// first, as by any other holder, and only one of them at a time may do that.
func hold(r *os.Root) (*os.File, error) {
	l, e := storage.Lock(r, "dispatch.lock", syscall.LOCK_SH)
	if e != nil {
		return nil, e
	}
	if open, e := decisions.Unfinished(r); e == nil && open == "" {
		return l, nil
	}
	l.Close()
	if l, e = storage.Lock(r, "dispatch.lock", syscall.LOCK_EX); e != nil {
		return nil, e
	}
	if decisions.Reconcile(r, nil) != nil {
		l.Close()
		return nil, undecided()
	}
	return l, nil
}

// followed refuses a handoff that keeps part of the mainline back. Its versions
// build on each other and the last one applies, so the recipient would find the
// history damaged or take an earlier choice for the present one. The error names
// everything that is kept back.
func (c *catalog) followed(r *os.Root, log decisions.Log, withheld map[string]Reason) error {
	missing := map[string]bool{}
	for p, f := range c.files {
		if f.class != Mainline {
			continue
		}
		var m decision.Mainline
		json.Unmarshal(f.data, &m) // damage shows when the history is read
		for _, p := range []string{p, "workspace/" + decisions.Path(decisions.ID(m.DecisionRequestID))} {
			if withheld[p] != "" {
				missing[p] = true
			}
		}
	}
	if len(missing) > 0 {
		return fail(Interrupted, slices.Sorted(maps.Keys(missing))...)
	}
	if _, e := decision.Chosen(r, log, decisions.Study(c.study)); e != nil {
		return fail(Unclassified, "workspace/mainline/"+refs.Study(c.study).Dir())
	}
	return nil
}

// readable reads the decisions of the study, and its mainline if that goes along,
// the way that whoever opens the bundle will. Damage to those of another study
// does not matter here.
func (c *catalog) readable(withheld map[string]Reason, profile Profile) error {
	dir, e := os.MkdirTemp("", "ariadne-decisions-")
	if e != nil {
		return e
	}
	defer os.RemoveAll(dir)
	r, e := os.OpenRoot(dir)
	if e != nil {
		return e
	}
	defer r.Close()
	for p, f := range c.files {
		name, _ := strings.CutPrefix(p, "workspace/")
		if withheld[p] != "" || f.via != "http" && !slices.Contains([]Class{DecisionFile, Adoption, Note, Mainline}, f.class) {
			continue
		}
		if e = storage.Parents(r, name, true); e == nil {
			e = r.WriteFile(name, f.data, 0600)
		}
		if e != nil {
			return e
		}
	}
	log, e := decisions.All(r)
	if e != nil {
		return undecided()
	}
	if profile == Share {
		return nil // it says when something was decided, and not what
	}
	return c.followed(r, log, withheld)
}

func capture(runs, work string, q Request, stage string) (*snapshot, error) {
	if q.Profile != Share && q.Profile != Handoff || q.Profile == Share && (q.Settings.SmallCellK < 5 || strings.TrimSpace(q.Question) == "") {
		return nil, fail(Invalid, "settings")
	}
	r, e := os.OpenRoot(work)
	if e != nil {
		return nil, e
	}
	defer r.Close()
	// Nothing writes to an opened handoff, so a preview of it needs no lock file.
	if e = jobs.Received(r); stage != "" || !errors.Is(e, jobs.ErrReceived) {
		l, e := hold(r)
		if e != nil {
			return nil, e
		}
		defer l.Close()
	}
	c, e := scan(runs, work, q.Study, false)
	if e != nil {
		return nil, e
	}
	withheld, e := c.filter(q)
	if e != nil {
		return nil, e
	}
	if e = c.readable(withheld, q.Profile); e != nil {
		return nil, e
	}
	s := &snapshot{members: map[string][]byte{}}
	s.Index = Index{Profile: q.Profile, Study: q.Study, Settings: q.Settings, Boundary: []Boundary{}}
	if q.Profile == Share {
		// A share computes from the raw data. Say which of it is not here.
		if len(c.omitted) > 0 {
			return nil, fail(ExcludedRaw, slices.Sorted(maps.Keys(c.omitted))...)
		}
		models, err := c.verifiedModels(runs, work)
		if err != nil {
			return nil, err
		}
		if e = s.share(c, models, q); e != nil {
			return nil, e
		}
	} else {
		a, e := filepath.Abs(runs)
		if e != nil {
			return nil, e
		}
		b, e := filepath.Abs(work)
		if e != nil {
			return nil, e
		}
		c.files["workspace/relocation.json"] = source{rule: rule{class: Relocation}, data: storage.JSON(roots{a, b})}
		for _, p := range slices.Sorted(maps.Keys(c.files)) {
			f := c.files[p]
			it := Item{p, f.class, estmodel.SHA(f.data), Include, Selected}
			if why, ok := withheld[p]; ok {
				it.Decision = Withhold
				it.Reason = why
			} else {
				s.members[p] = f.data
			}
			s.Items = append(s.Items, it)
		}
		for _, it := range c.omitted {
			s.Items = append(s.Items, it)
		}
		slices.SortFunc(s.Items, func(a, b Item) int { return strings.Compare(a.Path, b.Path) })
	}
	if stage != "" {
		for i, it := range s.Items {
			if it.Decision == Include {
				p := stage + "/" + it.Path
				if e := storage.Parents(r, p, true); e != nil {
					return nil, e
				}
				if e := r.WriteFile(p, s.members[it.Path], 0600); e != nil {
					return nil, e
				}
				b, e := storage.Read(r, p)
				if e != nil {
					return nil, e
				}
				s.members[it.Path] = b
				s.Items[i].SHA256 = estmodel.SHA(b)
			}
		}
	}
	s.PreviewSHA256 = digest(s.Index)
	return s, nil
}

type record struct {
	RequestSHA256 string `json:"request_sha256"`
	PreviewSHA256 string `json:"preview_sha256"`
	State         string `json:"state"`
	*Result
}
type writer struct {
	rename storage.Rename
	create func(*os.Root, string, int, os.FileMode) (*os.File, error)
}

func Export(runs, workspace string, q ExportRequest) (*Result, error) {
	v, e := (writer{(*os.Root).Rename, (*os.Root).OpenFile}).publish(runs, workspace, q)
	return v, clean(e)
}

// publish is also the recovery path. Only this request's lock holder can
// enter, remove its transient files, or advance its reservation.
func (w writer) publish(runs, work string, q ExportRequest) (*Result, error) {
	if !storage.NewID(q.RequestID) || len(q.PreviewSHA256) != 64 || !storage.ID(q.Study.ID) {
		return nil, fail(Invalid, "request")
	}
	r, e := os.OpenRoot(work)
	if e != nil {
		return nil, e
	}
	defer r.Close()
	prefix := "bundles/" + q.RequestID
	l, e := storage.Lock(r, prefix+".lock", syscall.LOCK_EX)
	if e != nil {
		return nil, e
	}
	defer l.Close()
	stage := "bundles/.staging/" + q.RequestID
	if e = storage.Parents(r, stage, true); e != nil {
		return nil, e
	}
	if e = r.RemoveAll(stage); e != nil {
		return nil, e
	}
	defer r.RemoveAll(stage)
	name := prefix + ".json"
	dst := prefix + ".zip"
	rec := record{estmodel.SHA(storage.JSON(q.Request)), q.PreviewSHA256, "reserved", nil}
	prev, e := storage.Read(r, name)
	_, ze := r.Lstat(dst)
	if ze != nil && !errors.Is(ze, fs.ErrNotExist) {
		return nil, ze
	}
	if errors.Is(e, fs.ErrNotExist) {
		if ze == nil {
			return nil, fail(Conflict, "zip")
		}
		if e = storage.Atomic(r, name, storage.JSON(rec), false, w.rename); e != nil {
			return nil, e
		}
	} else {
		var existing record
		if e != nil || json.Unmarshal(prev, &existing) != nil || existing.RequestSHA256 != rec.RequestSHA256 || existing.PreviewSHA256 != rec.PreviewSHA256 {
			return nil, fail(Conflict, "request_id")
		}
		if existing.State == "done" && existing.Result != nil {
			b, e := storage.Read(r, dst)
			if e != nil || existing.SHA256 != estmodel.SHA(b) || existing.ID != q.RequestID {
				return nil, fail(Conflict, "zip")
			}
			return existing.Result, nil
		}
		if existing.State != "reserved" {
			return nil, fail(Conflict, "state")
		}
	}
	finish := func(b []byte) (*Result, error) {
		rec.State = "done"
		rec.Result = &Result{q.RequestID, int64(len(b)), estmodel.SHA(b)}
		if e := storage.Sync(r, "bundles"); e != nil {
			return nil, e
		}
		if e := storage.Atomic(r, name, storage.JSON(rec), true, w.rename); e != nil {
			return nil, e
		}
		return rec.Result, nil
	}
	if ze == nil {
		b, e := storage.Read(r, dst)
		if e != nil {
			return nil, e
		}
		if ar, e := unpack(b); e == nil && ar.matches(q) {
			return finish(b)
		}
		if e = r.Remove(dst); e != nil {
			return nil, e
		}
	}
	if e = r.Mkdir(stage, 0700); e != nil {
		return nil, e
	}
	snap, e := capture(runs, work, q.Request, stage)
	if e != nil {
		return nil, e
	}
	if q.PreviewSHA256 != snap.PreviewSHA256 {
		return nil, fail(Conflict, "preview_sha256")
	}
	tmp := stage + "/archive.zip"
	file, e := w.create(r, tmp, os.O_CREATE|os.O_WRONLY|os.O_EXCL, 0600)
	if e != nil {
		return nil, e
	}
	if e = errors.Join(snap.encode(file), file.Sync(), file.Close()); e != nil {
		return nil, e
	}
	b, e := storage.Read(r, tmp)
	if e != nil {
		return nil, e
	}
	ar, e := unpack(b)
	if e != nil || !ar.matches(q) {
		return nil, fail(Conflict, "members")
	}
	if q.Profile == Share {
		if e = snap.restrictions.check(ar); e != nil {
			return nil, e
		}
	}
	if _, e = r.Lstat(dst); !errors.Is(e, fs.ErrNotExist) {
		return nil, fail(Conflict, "zip")
	}
	if e = w.rename(r, tmp, dst); e != nil {
		return nil, e
	}
	return finish(b)
}

type archive struct {
	m       Manifest
	members map[string][]byte
	gaps    []Gap
}

func (a archive) matches(q ExportRequest) bool {
	for _, gap := range a.gaps {
		if gap.Kind != Withheld {
			return false
		}
	}
	return a.m.PreviewSHA256 == q.PreviewSHA256 && a.m.Profile == q.Profile && a.m.Settings == q.Settings && a.m.Study == q.Study
}

const (
	maxFiles = 20000
	maxBytes = 512 << 20
)

func unpack(b []byte) (*archive, error) {
	z, e := zip.NewReader(bytes.NewReader(b), int64(len(b)))
	if e != nil || len(z.File) > maxFiles {
		return nil, fail(Invalid, "zip")
	}
	files := map[string][]byte{}
	left := int64(maxBytes)
	seen := map[string]bool{}
	for _, f := range z.File {
		key := strings.ToLower(f.Name)
		if !storage.Path(f.Name) || seen[key] || !f.Mode().IsRegular() || f.UncompressedSize64 > uint64(left) {
			return nil, fail(Invalid, "entry")
		}
		seen[key] = true
		r, e := f.Open()
		if e != nil {
			return nil, e
		}
		data, e := io.ReadAll(io.LimitReader(r, left+1))
		r.Close()
		left -= int64(len(data))
		if e != nil || left < 0 {
			return nil, fail(Invalid, "entry")
		}
		files[f.Name] = data
	}
	a := &archive{members: files, gaps: []Gap{}}
	raw := files["bundle.json"]
	delete(files, "bundle.json")
	if _, e = contrast.DecodeUnique(raw, &a.m); e != nil || a.m.Schema != "ariadne.bundle/v1" || a.m.PreviewSHA256 != digest(a.m.Index) || len(a.m.Items) > maxFiles || !bytes.Equal(raw, storage.JSON(a.m)) {
		return nil, fail(Invalid, "bundle.json")
	}
	seen = map[string]bool{}
	indexed := map[string]bool{}
	for _, it := range a.m.Items {
		p := it.Path
		root, _, _ := strings.Cut(p, "/")
		if !storage.Path(p) || root != "runs" && root != "workspace" || seen[strings.ToLower(p)] || len(it.SHA256) != 64 {
			return nil, fail(Invalid, "index")
		}
		seen[strings.ToLower(p)] = true
		indexed[p] = true
		data, ok := files[p]
		var k GapKind
		switch {
		case it.Decision == Withhold && !ok:
			k = Withheld
		case it.Decision != Include:
			return nil, fail(Invalid, "decision")
		case !ok:
			k = Missing
		case estmodel.SHA(data) != it.SHA256:
			k = Tampered
		}
		if k != "" {
			a.gaps = append(a.gaps, Gap{p, k, it.SHA256})
			delete(files, p)
		}
	}
	for p := range files {
		if !indexed[p] {
			return nil, fail(Invalid, "unexpected_member")
		}
	}
	return a, nil
}

func (snap *snapshot) encode(file io.Writer) error {
	z := zip.NewWriter(file)
	add := func(p string, b []byte) error {
		x, e := z.Create(p)
		if e == nil {
			_, e = x.Write(b)
		}
		return e
	}
	m := Manifest{snap.Index, "ariadne.bundle/v1", time.Now().UTC().Format(time.RFC3339Nano), snap.PreviewSHA256}
	e := add("bundle.json", storage.JSON(m))
	for _, it := range m.Items {
		if e == nil && it.Decision == Include {
			e = add(it.Path, snap.members[it.Path])
		}
	}
	return errors.Join(e, z.Close())
}
