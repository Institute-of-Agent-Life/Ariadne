package egress

import (
	"bytes"
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"slices"
	"strings"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/jobs"
)

type request struct {
	Schema string `json:"schema"`
	ID     string `json:"id"`
	Access
	Base            string `json:"base_sha256"`
	SelectionSHA256 string `json:"selection_sha256,omitempty"`
	Kind            string `json:"kind"`
	References      string `json:"references_sha256"`
}
type entry struct {
	Schema    string         `json:"schema"`
	ID        string         `json:"id"`
	Study     string         `json:"study"`
	Synthetic jobs.StudyKind `json:"synthetic,omitzero"`
	Cells     []aggregate    `json:"cells"`
}
type state struct {
	records  map[string]Record
	requests map[string]request
	given    []given
	lines    map[string]entry
}

// given is a delivery that the same recipient had. The doubt names one that may be of
// the other study with that id.
type given struct {
	cells []aggregate
	doubt error
}

// history lists what the recipient has. Of the deliveries in doubt it has those that
// with accepts.
func (st *state) history(with func(int) bool) (out []aggregate) {
	for i, g := range st.given {
		if g.doubt == nil || with(i) {
			out = append(out, g.cells...)
		}
	}
	return out
}

// judge decides about each aggregate with the deliveries in doubt and without them. All
// of those were judged together when they were made, so no part of them tells more. The
// doubt matters only where the two answers differ.
func (st *state) judge(allow map[string]bool) func(aggregate) (string, error) {
	none := func(int) bool { return false }
	sure := newIndex(st.history(none))
	if !slices.ContainsFunc(st.given, func(g given) bool { return g.doubt != nil }) {
		return func(x aggregate) (string, error) { return sure.consider(x, allow), nil }
	}
	all := newIndex(st.history(func(int) bool { return true }))
	var accepted []aggregate
	return func(x aggregate) (string, error) {
		reason := sure.consider(x, allow)
		if all.consider(x, allow) == reason {
			if reason == "" {
				accepted = append(accepted, x)
			}
			return reason, nil
		}
		var first error
		for i, g := range st.given {
			if g.doubt == nil {
				continue
			}
			first = cmp.Or(first, g.doubt)
			alone := newIndex(append(st.history(func(n int) bool { return n == i }), accepted...))
			if alone.consider(x, allow) != reason {
				return "", g.doubt
			}
		}
		return "", first
	}
}

func invalid(name string) error {
	return fmt.Errorf("%w，格式或證據不符 %s", ErrRestricted, name)
}

// DeliveryID names a delivery after its job. The digest is written in letters
// that no hexadecimal number has. A delivery id is checked like any other text,
// and digits would match the key of a record by chance.
func DeliveryID(prefix, job string) string {
	return prefix + strings.Map(func(c rune) rune {
		if c <= '9' {
			return 'g' + c - '0'
		}
		return 'q' + c - 'a'
	}, strings.TrimPrefix(job, "job-"))
}
func ledger(recipient string) string { return "egress/ledger/" + recipient + ".jsonl" }
func content(id string) string       { return "egress/" + id + "/content.json" }
func receipt(id string) string       { return "egress/" + id + ".json" }
func requestPath(id string) string   { return "egress/requests/" + id + ".json" }

func list(root *os.Root, dir string) ([]fs.DirEntry, error) {
	entries, e := fs.ReadDir(root.FS(), dir)
	if errors.Is(e, os.ErrNotExist) {
		return nil, nil
	}
	return entries, e
}

// Audit the whole workspace before changing any tail or uncommitted copy.
// Only a receipt can commit a disclosure. Orphan lines remain reusable.
func (c *Catalog) audit(root *os.Root, a Access) (*state, error) {
	st := &state{records: map[string]Record{}, requests: map[string]request{}, lines: map[string]entry{}}
	tails := map[string]int64{}
	var remove []string
	var dirs []string
	for _, dir := range []string{"egress", "egress/requests", "egress/ledger"} {
		files, e := list(root, dir)
		if e != nil {
			return nil, e
		}
		for _, f := range files {
			name := dir + "/" + f.Name()
			if strings.HasPrefix(f.Name(), "._") {
				continue
			}
			if f.IsDir() && dir == "egress" {
				if f.Name() != "requests" && f.Name() != "ledger" {
					dirs = append(dirs, f.Name())
				}
				continue
			}
			if f.Type()&fs.ModeSymlink != 0 {
				return nil, invalid(name)
			}
			if strings.HasPrefix(f.Name(), ".tmp-") && dir == "egress" {
				remove = append(remove, name)
				continue
			}
			b, e := root.ReadFile(name)
			if e != nil {
				return nil, e
			}
			switch dir {
			case "egress":
				var r Record
				if strict(b, &r) != nil || r.Schema != schema || !validID(r.ID) || receipt(r.ID) != name || !r.Access.valid() || !fingerprint.MatchString(r.SHA256) {
					return nil, invalid(name)
				}
				st.records[r.ID] = r
			case "egress/requests":
				var req request
				prefix := []byte(`{"schema":"ariadne.egress/v1",`)
				if !json.Valid(b) && (bytes.HasPrefix(prefix, b) || bytes.HasPrefix(b, prefix)) {
					remove = append(remove, name)
					continue
				}
				if strict(b, &req) != nil || req.Schema != schema || !validID(req.ID) || requestPath(req.ID) != name || !req.Access.valid() || !fingerprint.MatchString(req.References) {
					return nil, invalid(name)
				}
				// An earlier request does not say its kind. If it was made from this
				// run, it has the kind of this run.
				if req.Synthetic == jobs.Unsaid && req.Base == c.base {
					req.Synthetic = c.kind()
					if r, ok := st.records[req.ID]; ok && r.Synthetic == jobs.Unsaid {
						r.Synthetic = c.kind()
						st.records[r.ID] = r
					}
				}
				st.requests[req.ID] = req
			case "egress/ledger":
				recipient := strings.TrimSuffix(f.Name(), ".jsonl")
				if !fingerprint.MatchString(recipient) || name != ledger(recipient) {
					return nil, invalid(name)
				}
				off := 0
				for off < len(b) {
					line, _, complete := bytes.Cut(b[off:], []byte("\n"))
					var x entry
					if !complete {
						if json.Valid(line) && (strict(line, &x) != nil || x.Schema != schema) {
							return nil, invalid(name)
						}
						tails[name] = int64(off)
						break
					}
					if strict(line, &x) != nil || x.Schema != schema || !validID(x.ID) || len(x.Cells) == 0 || !identifier.MatchString(x.Study) {
						return nil, invalid(name)
					}
					digest := hash(line)
					key := recipient + digest
					if _, ok := st.lines[key]; ok {
						return nil, invalid(name)
					}
					st.lines[key] = x
					if r, ok := st.records[x.ID]; ok && r.Passed && r.Recipient == recipient && r.LedgerSHA256 == digest && recipient == a.Recipient {
						if same, e := r.same(a); same || e != nil {
							st.given = append(st.given, given{x.Cells, e})
						}
					}
					off += len(line) + 1
				}
			}
		}
	}
	for id, r := range st.records {
		req, ok := st.requests[id]
		if req.Synthetic == jobs.Unsaid {
			req.Synthetic = r.Synthetic // the receipt was written later
		}
		if !ok || r.Access != req.Access || r.Kind != req.Kind || r.SelectionSHA256 != req.SelectionSHA256 {
			return nil, invalid(receipt(id))
		}
		if r.LedgerSHA256 != "" {
			x, ok := st.lines[r.Recipient+r.LedgerSHA256]
			if !r.Passed || !ok || x.ID != id || x.Study != r.Study || x.Synthetic != jobs.Unsaid && x.Synthetic != r.Synthetic {
				return nil, invalid(ledger(r.Recipient))
			}
		}
	}
	for name, n := range tails {
		f, e := root.OpenFile(name, os.O_WRONLY, 0)
		if e != nil {
			return nil, e
		}
		if e = errors.Join(f.Truncate(n), f.Sync(), f.Close()); e != nil {
			return nil, e
		}
	}
	for _, dir := range dirs {
		if strings.HasPrefix(dir, ".tmp-") || validID(dir) && !st.records[dir].Passed {
			remove = append(remove, "egress/"+dir)
		}
	}
	for _, name := range remove {
		if e := root.RemoveAll(name); e != nil {
			return nil, e
		}
	}
	return st, nil
}

func write(root *os.Root, name string, flags int, data []byte, mid func()) error {
	f, e := root.OpenFile(name, os.O_CREATE|os.O_WRONLY|flags, 0600)
	if e != nil {
		return e
	}
	if mid != nil {
		n := len(data) / 2
		if _, e = f.Write(data[:n]); e != nil {
			f.Close()
			return e
		}
		mid()
		data = data[n:]
	}
	_, e = f.Write(data)
	return errors.Join(e, f.Sync(), f.Close())
}

func (c *Catalog) point(name string) {
	if c.fault != nil {
		c.fault(name)
	}
}
func readContent(root *os.Root, r Record) ([]byte, error) {
	b, e := root.ReadFile(content(r.ID))
	if e != nil || !r.Passed || len(b) != r.Bytes || hash(b) != r.SHA256 {
		return nil, ErrRestricted
	}
	return b, nil
}

type build func(*state, selection) ([]byte, []aggregate, error)

func (c *Catalog) deliver(s *jobs.Store, id string, a Access, kind string, refs any, compose build) (Record, error) {
	var r Record
	if !a.valid() || !validID(id) || c.text(selection{}, id+" "+a.Channel+" "+a.GrantID, false) != nil {
		return r, ErrRestricted
	}
	if e := c.own(a); e != nil {
		return r, e
	}
	b, e := json.Marshal(refs)
	if e != nil {
		return r, ErrRestricted
	}
	req := request{Schema: schema, ID: id, Access: a, Base: c.base, Kind: kind, References: hash(b)}
	e = s.Locked(func() error {
		root := s.Root
		st, e := c.audit(root, a)
		if e != nil {
			return e
		}
		if prev, ok := st.requests[id]; ok {
			req.SelectionSHA256 = prev.SelectionSHA256
			if prev != req {
				return jobs.ErrConflict
			}
			if saved, ok := st.records[id]; ok {
				r = saved
				if !r.Passed {
					return ErrRestricted
				}
				_, e = readContent(root, r)
				return e
			}
		} else {
			if a.Level == "excerpt" {
				sel, err := c.selection(s, a.Selection)
				if err != nil {
					return err
				}
				req.SelectionSHA256 = sel.digest
			}
			if e = root.MkdirAll("egress/requests", 0700); e != nil {
				return e
			}
			raw, _ := json.Marshal(req)
			if e = write(root, requestPath(id), os.O_EXCL, raw, nil); e != nil {
				return e
			}
		}
		c.point("requested")
		r = Record{Schema: schema, ID: id, Access: a, Kind: kind, SHA256: req.References, SelectionSHA256: req.SelectionSHA256}
		sel, e := c.authorize(s, a, st.records)
		var body []byte
		var cells []aggregate
		if e == nil {
			if sel.digest != req.SelectionSHA256 {
				return jobs.ErrConflict
			}
			body, cells, e = compose(st, sel)
			if body != nil {
				r.Bytes = len(body)
				r.SHA256 = hash(body)
			}
		}
		if errors.Is(e, jobs.ErrUnverified) {
			return e // it can pass once the record that this names is complete
		}
		if e != nil {
			r.Reason = "restricted"
			return errors.Join(ErrRestricted, s.SaveLocked(receipt(id), r))
		}
		tmp := "egress/.tmp-" + id
		if e = root.Mkdir(tmp, 0700); e != nil {
			return e
		}
		if e = write(root, tmp+"/content.json", os.O_EXCL, body, func() { c.point("writing") }); e != nil {
			return e
		}
		c.point("staged")
		if len(cells) > 0 {
			line, e := json.Marshal(entry{schema, id, a.Study, a.Synthetic, cells})
			if e != nil {
				return e
			}
			r.LedgerSHA256 = hash(line)
			if _, ok := st.lines[a.Recipient+r.LedgerSHA256]; !ok {
				if e = root.MkdirAll("egress/ledger", 0700); e != nil {
					return e
				}
				if e = write(root, ledger(a.Recipient), os.O_APPEND, append(line, '\n'), func() { c.point("half-ledger") }); e != nil {
					return e
				}
			}
			c.point("appended")
		}
		if e = root.Rename(tmp, "egress/"+id); e != nil {
			return e
		}
		c.point("renamed")
		c.point("before-record")
		r.Passed = true
		if err := s.SaveLocked(receipt(id), r); err != nil {
			r.Passed = false
			return err
		}
		return nil
	})
	return r, e
}
