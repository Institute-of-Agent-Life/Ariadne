package branch

import (
	"errors"
	"os"
	"path"
	"strings"
)

// The index is a durable promise of an identity, not a pointer to the latest
// object. At is part of the authorization hash and distinguishes judgments
// by different writers at the same version.
type httpIndex struct {
	RequestID    string `json:"request_id"`
	Digest       string `json:"content_sha256"`
	ID           string `json:"id"`
	Version      int    `json:"version,omitempty"`
	At           string `json:"at"`
	Allocated    bool   `json:"allocated,omitempty"`
	Complete     bool   `json:"complete"`
	ResultSHA256 string `json:"result_sha256,omitempty"`
}

type operation[T any] struct {
	plan    func(*httpIndex) error
	reserve func(string, *httpIndex) error
	file    func(httpIndex) string
	load    func(httpIndex) (*T, error)
	publish func(httpIndex) (*T, error)
}

func indexed[T any](d *Dispatcher, kind, request string, input any, op operation[T]) (*T, error) {
	if !valid(request) {
		return nil, ErrInvalid
	}
	name := "http-requests/" + kind + "/" + request + ".json"
	digest := canonical(input)
	return locked(d, func() (*T, error) {
		r, e := readJSON[httpIndex](d.work, name)
		if errors.Is(e, os.ErrNotExist) {
			r = &httpIndex{RequestID: request, Digest: digest, At: now()}
			if e = op.plan(r); e != nil {
				return nil, e
			}
			if e = replace(d.work, name, encode(r)); e != nil {
				return nil, e
			}
			if e = syncDir(d.work, "http-requests"); e != nil {
				return nil, e
			}
			if e = syncDir(d.work, "."); e != nil {
				return nil, e
			}
		} else if e != nil {
			return nil, e
		} else if r.Digest != digest || r.RequestID != request || !valid(r.ID) {
			return nil, ErrConflict
		}
		var obj *T
		file := op.file(*r)
		if e = parents(d.work, file, false); e == nil {
			_, e = d.work.Lstat(file)
		}
		switch {
		case e == nil:
			obj, e = op.load(*r)
			if e != nil {
				return nil, e
			}
		case !errors.Is(e, os.ErrNotExist):
			return nil, e
		case r.Complete:
			return nil, ErrStale
		default:
			if op.reserve != nil {
				if e = op.reserve(name, r); e != nil {
					return nil, e
				}
			}
			if d.interrupt != nil {
				if e = d.interrupt("http-indexed"); e != nil {
					return nil, e
				}
			}
			obj, e = op.publish(*r)
			if e != nil {
				return nil, e
			}
			if d.interrupt != nil {
				if e = d.interrupt("http-published"); e != nil {
					return nil, e
				}
			}
		}
		result := hash(encode(obj))
		if r.Complete {
			if r.ResultSHA256 != result {
				return nil, ErrStale
			}
		} else {
			r.Complete = true
			r.ResultSHA256 = result
			if e = replace(d.work, name, encode(r)); e != nil {
				return nil, e
			}
		}
		return obj, nil
	})
}

// A directory reserves the version even if a CLI preview runs before retry.
// Move only our own incomplete attempt aside. Never replace a completed one.
func (d *Dispatcher) reservePreview(name string, r *httpIndex) error {
	dir := previewPath(r.ID, r.Version)
	if e := parents(d.work, dir, true); e != nil {
		return e
	}
	if _, e := d.work.Lstat(dir); e == nil {
		// If Mkdir succeeded but the index update did not, this version may
		// only contain the marker written by reconciliation. A CLI publication
		// must never be mistaken for our own or moved aside.
		if !r.Allocated {
			files, err := list(d.work, dir)
			if err != nil {
				return err
			}
			if len(files) > 0 && (len(files) != 1 || files[0] != "interrupted") {
				return ErrConflict
			}
		}
		if e := d.work.Rename(dir, path.Dir(dir)+"/.tmp-"+token()); e != nil {
			return e
		}
	} else if !errors.Is(e, os.ErrNotExist) {
		return e
	}
	if e := d.work.Mkdir(dir, 0700); e != nil {
		return e
	}
	if e := syncDir(d.work, path.Dir(dir)); e != nil {
		return e
	}
	if d.interrupt != nil {
		if e := d.interrupt("http-preview-created"); e != nil {
			return e
		}
	}
	r.Allocated = true
	return replace(d.work, name, encode(r))
}

func (d *Dispatcher) PreviewRequest(request, id string) (*Preview, error) {
	return indexed(d, "preview", request, id, operation[Preview]{
		reserve: d.reservePreview,
		plan: func(r *httpIndex) error {
			if _, _, e := d.checked(id); e != nil {
				return d.refuse(Request{Proposal: id, RequestID: request}, "", e)
			}
			r.ID = id
			n, e := d.indexPreviews(id)
			r.Version = n
			return e
		},
		file: func(r httpIndex) string { return previewPath(id, r.Version) + "/complete" },
		load: func(r httpIndex) (*Preview, error) {
			if !r.Allocated || r.ID != id {
				return nil, ErrConflict
			}
			return d.ReadPreview(id, r.Version)
		},
		publish: func(r httpIndex) (*Preview, error) {
			p, b, e := d.checked(id)
			if e != nil {
				return nil, e
			}
			return d.previewAt(p, b, r.Version, previewPath(id, r.Version))
		},
	})
}

func (d *Dispatcher) JudgeRequest(request string, in JudgmentInput) (*Judgment, error) {
	var planned *Judgment
	file := func(r httpIndex) string { return judgmentPath(r.ID, r.Version) }
	return indexed(d, "judgment", request, in, operation[Judgment]{
		plan: func(r *httpIndex) error {
			j, e := d.judge(in, in.Supersedes+1, r.At)
			if e != nil {
				return e
			}
			r.ID, r.Version, planned = j.ID, j.Version, j
			return nil
		},
		file: file,
		load: func(r httpIndex) (*Judgment, error) {
			j, e := readJSON[Judgment](d.work, file(r))
			if e != nil || j.Schema != "ariadne.judgment/v1" || j.ID != r.ID || j.Version != r.Version || j.At != r.At || canonical(j.JudgmentInput) != r.Digest {
				return nil, ErrConflict
			}
			return j, nil
		},
		publish: func(r httpIndex) (*Judgment, error) {
			if planned == nil {
				j, e := d.judge(in, r.Version, r.At)
				if e != nil {
					return nil, e
				}
				planned = j
			}
			if planned.ID != r.ID {
				return nil, ErrConflict
			}
			return planned, replace(d.work, file(r), encode(planned))
		},
	})
}
func (d *Dispatcher) AuthorizeRequest(request, by, note string, items []Item, limit int) (*Authorization, error) {
	var planned *Authorization
	input := struct {
		By, Note string
		Items    []Item
		Limit    int
	}{by, note, items, limit}
	return indexed(d, "authorization", request, input, operation[Authorization]{
		plan: func(r *httpIndex) error {
			a, e := d.prepareAuthorization(by, note, items, limit, r.At)
			if e != nil {
				return e
			}
			planned = a
			r.ID = a.ID
			return nil
		},
		file: func(r httpIndex) string { return "authorizations/" + r.ID + "/authorization.json" },
		load: func(r httpIndex) (*Authorization, error) { return d.Authorization(r.ID) },
		publish: func(r httpIndex) (*Authorization, error) {
			if planned == nil {
				a, e := d.prepareAuthorization(by, note, items, limit, r.At)
				if e != nil {
					return nil, e
				}
				planned = a
			}
			if planned.ID != r.ID {
				return nil, ErrStale
			}
			return d.authorize(planned)
		},
	})
}
func (d *Dispatcher) CreateSweepRequest(request, base, lever, each string) (*Sweep, error) {
	return indexed(d, "sweep", request, []string{base, lever, each}, operation[Sweep]{
		plan: func(r *httpIndex) error { r.ID = "sweep-" + token(); return nil },
		file: func(r httpIndex) string { return "sweeps/" + r.ID + "/sweep.json" },
		load: func(r httpIndex) (*Sweep, error) {
			s, e := d.Sweep(r.ID)
			if e != nil {
				return nil, e
			}
			if s.Base.Run != base || s.Lever != lever || each != "unit" {
				return nil, ErrStale
			}
			return s, nil
		},
		publish: func(r httpIndex) (*Sweep, error) { return d.createSweep(r.ID, base, lever, each) },
	})
}
func (d *Dispatcher) AdoptRequest(request, id, run, by string) (*Adoption, error) {
	file := func(r httpIndex) string { return "adoptions/" + r.ID + ".json" }
	return indexed(d, "adoption", request, []string{id, run, by}, operation[Adoption]{
		plan: func(r *httpIndex) error {
			if !valid(id) || !valid(run) || strings.TrimSpace(by) == "" {
				return ErrInvalid
			}
			r.ID = "adopt-" + token()
			return nil
		},
		file: file,
		load: func(r httpIndex) (*Adoption, error) {
			a, e := readJSON[Adoption](d.work, file(r))
			if e != nil || a.Schema != "ariadne.adoption/v1" || a.ID != r.ID || a.Proposal != id || a.Run != run || a.By != by {
				return nil, ErrStale
			}
			return a, nil
		},
		publish: func(r httpIndex) (*Adoption, error) {
			a, e := d.adopt(r.ID, id, run, by)
			if e != nil {
				return nil, e
			}
			return a, replace(d.work, file(r), encode(a))
		},
	})
}
