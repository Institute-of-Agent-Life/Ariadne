package egress

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"maps"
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

// given is a delivery that the same recipient had. Its receipt is named if that may be
// one of the other study with the id.
type given struct {
	cells []aggregate
	doubt string
}

// Every group of deliveries in doubt doubles the histories that there may be.
const mostDoubt = 6

// judge decides about each aggregate for every history that the recipient may have, which
// is with any of the deliveries in doubt. An answer that all of them share needs nobody to
// tell which it was. The next aggregates are then judged with this one in all of them.
//
// This leaves out no history that could differ. A delivery that is not even connected to
// the aggregate if all are there never touches the decision. Deliveries that add the same
// to what is known make the same histories.
func (st *state) judge(study string, allow map[string]bool) func(aggregate) (string, error) {
	ix, of := newIndex(), map[int]string{}
	for _, g := range st.given {
		for _, x := range g.cells {
			if g.doubt != "" {
				of[len(ix.items)] = g.doubt
			}
			ix.add(x)
		}
	}
	return func(x aggregate) (string, error) {
		var sure []aggregate
		adds := map[string]map[string]aggregate{}
		for _, i := range ix.near(x) {
			if a, name := ix.items[i], of[i]; name == "" {
				sure = append(sure, a)
			} else {
				if adds[name] == nil {
					adds[name] = map[string]aggregate{}
				}
				adds[name][a.key()] = a
			}
		}
		doubt := alike(sure, adds)
		if len(doubt) > mostDoubt {
			return "", unclear(study, slices.Concat(doubt...))
		}
		answers := make([]string, 1<<len(doubt))
		for set := range answers {
			history := slices.Clone(sure)
			for i, names := range doubt {
				if set>>i&1 == 1 {
					history = slices.AppendSeq(history, maps.Values(adds[names[0]]))
				}
			}
			answers[set] = decision(history, x, allow)
		}
		var matter []string
		for i, names := range doubt {
			for set, answer := range answers {
				if answer != answers[set^1<<i] {
					matter = append(matter, names...)
					break
				}
			}
		}
		if len(matter) > 0 {
			return "", unclear(study, matter)
		}
		if answers[0] == "" {
			ix.add(x)
		}
		return answers[0], nil
	}
}

// alike puts the deliveries together that add the same, and leaves out what adds nothing.
func alike(sure []aggregate, adds map[string]map[string]aggregate) [][]string {
	if len(adds) == 0 {
		return nil
	}
	known := map[string]bool{}
	for _, a := range sure {
		known[a.key()] = true
	}
	groups := map[string][]string{}
	for name, cells := range adds {
		maps.DeleteFunc(cells, func(key string, _ aggregate) bool { return known[key] })
		if len(cells) > 0 {
			key := strings.Join(slices.Sorted(maps.Keys(cells)), "\n")
			groups[key] = append(groups[key], name)
		}
	}
	return slices.Collect(maps.Values(groups))
}

// unclear names the receipts that have to say of which study they are.
func unclear(study string, names []string) error {
	slices.Sort(names)
	return &jobs.UnsaidError{Record: "外發紀錄 " + strings.Join(names, "、"), Study: study}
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
						if same, e := r.same(a); e != nil {
							st.given = append(st.given, given{x.Cells, receipt(r.ID)})
						} else if same {
							st.given = append(st.given, given{cells: x.Cells})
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
