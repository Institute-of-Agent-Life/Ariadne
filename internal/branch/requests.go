package branch

import (
	"errors"
	"os"
	"path"
	"strconv"
	"strings"

	decisions "github.com/Institute-of-Agent-Life/Ariadne/internal/decision/record"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/jobs"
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
	// Planned names what else a decision writes: its id, or its other files.
	Planned []string `json:"planned,omitempty"`
	// Decision is the digest of the decision, if the result is another object.
	Decision string `json:"decision_sha256,omitempty"`
}

// NewRequestID names a request of a caller that has no id of its own.
func NewRequestID() string { return "req-" + token() }

type operation[T any] struct {
	preflight func() error
	plan      func(*httpIndex) error
	check     func(string, *httpIndex) error
	file      func(httpIndex) string
	load      func(httpIndex) (*T, error)
	publish   func(*Dispatcher, *httpIndex) (*T, error)
	done      func() error // after the index of a publication is complete
}

// The index is replaced at allocation and completion. Require the same
// identity throughout the unlocked read, including decoding. A bare
// ErrStale from readFile denotes an identity race; malformed JSON or a
// noncanonical record is a persistent error and must not be retried.
func (d *Dispatcher) precheckIndex(name string) (*httpIndex, error) {
	if e := parents(d.work, name, false); e != nil {
		return nil, e
	}
	for range 5 {
		before, e := d.work.Lstat(name)
		if e != nil {
			return nil, e
		}
		if e = d.httpStage("http-index-stat"); e != nil {
			return nil, e
		}
		idx, e := readJSONHook[httpIndex](d.work, name, func() error { return d.httpStage("http-index-before-open") })
		if e == ErrStale {
			continue
		}
		if e != nil {
			return nil, e
		}
		after, e := d.work.Lstat(name)
		if e != nil {
			return nil, e
		}
		if os.SameFile(before, after) {
			return idx, nil
		}
	}
	return nil, ErrStale
}

func indexed[T any](d *Dispatcher, kind, request string, input any, op operation[T]) (*T, error) {
	if !valid(request) {
		return nil, ErrInvalid
	}
	name := "http-requests/" + kind + "/" + request + ".json"
	digest := canonical(input)
	// The digest is immutable. Reject known conflicts before locked writes
	// holder information or reconciles unrelated interrupted operations.
	old, err := d.precheckIndex(name)
	if err == nil && (old.Digest != digest || old.RequestID != request) {
		return nil, ErrConflict
	}
	if op.preflight != nil {
		if err := op.preflight(); err != nil {
			return nil, err
		}
	}
	if errors.Is(err, os.ErrNotExist) {
		if e := d.httpStage("http-prechecked"); e != nil {
			return nil, e
		}
	} else if err != nil {
		return nil, err
	}
	return transaction(d, func(d *Dispatcher, _ conflicts) (*T, error) {
		if op.preflight != nil {
			if err := op.preflight(); err != nil {
				return nil, err
			}
		}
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
		if op.check != nil {
			if e = op.check(name, r); e != nil {
				return nil, e
			}
		}
		var obj *T
		var done func() error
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
			if e = d.httpStage("http-indexed"); e != nil {
				return nil, e
			}
			obj, e = op.publish(d, r)
			if e != nil {
				return nil, e
			}
			if e = d.httpStage("http-published"); e != nil {
				return nil, e
			}
			done = op.done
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
		if done != nil {
			return obj, done()
		}
		return obj, nil
	})
}

func (d *Dispatcher) httpStage(stage string) error {
	if d.interrupt != nil {
		return d.interrupt(stage)
	}
	return nil
}

// The version directory reserves the number for all writers. HTTP
// bookkeeping lives outside the namespace of declared study products.
type previewOwner struct {
	Executor      string    `json:"executor,omitempty"`
	Grants        grantList `json:"grant_ids,omitempty"`
	PolicyVersion int       `json:"policy_version,omitempty"`
	Step          Step      `json:"step,omitzero"`
	Request       string    `json:"request_id"`
	Proposal      string    `json:"proposal"`
	Sweep         string    `json:"sweep,omitempty"`
	Key           string    `json:"key,omitempty"`
}

func httpPreviewPath(id string, n int) string {
	return "proposals/" + id + "/http-previews/" + strconv.Itoa(n)
}

func (d *Dispatcher) reservePreview(owner previewOwner) (int, error) {
	claim, e := d.store().PreviewClaim(owner.jobRequest())
	if e != nil {
		return 0, ErrConflict
	}
	if claim != nil {
		p, err := d.Proposal(owner.Proposal)
		if err != nil || p.ContentSHA256 != claim.Content || claim.Proposal != p.ID || string(claim.Owner) != string(encode(owner)) {
			return 0, ErrConflict
		}
		dir := httpPreviewPath(owner.Proposal, claim.Version)
		existing, err := readJSON[previewOwner](d.work, dir+"/owner.json")
		if errors.Is(err, os.ErrNotExist) {
			if e = d.publish(dir, "owner.json", owner); e != nil {
				return 0, e
			}
		} else if err != nil || *existing != owner {
			return 0, ErrConflict
		}
		return claim.Version, d.store().ClaimPreview(claim.Request, claim.Proposal, claim.Content, claim.Owner, claim.Version)
	}
	parent := "proposals/" + owner.Proposal + "/previews"
	n, e := d.indexPreviews(owner.Proposal)
	if e != nil {
		return 0, e
	}
	dir := previewPath(owner.Proposal, n)
	if e = parents(d.work, dir, true); e != nil {
		return 0, e
	}
	if e = d.work.Mkdir(dir, 0700); e != nil {
		return 0, e
	}
	if e = syncDir(d.work, parent); e != nil {
		return 0, e
	}
	p, e := d.Proposal(owner.Proposal)
	if e != nil {
		return 0, e
	}
	if e = d.store().ClaimPreview(owner.jobRequest(), owner.Proposal, p.ContentSHA256, encode(owner), n); e != nil {
		return 0, ErrConflict
	}
	if e = d.publish(httpPreviewPath(owner.Proposal, n), "owner.json", owner); e != nil {
		return 0, e
	}
	if e = d.httpStage("owner-published"); e != nil {
		return 0, e
	}
	return n, syncDir(d.work, path.Dir(parent))
}

// An incomplete legacy marker is not a publication. Only the owner may
// discard it, and never once the request was acknowledged as complete.
func (d *Dispatcher) checkPreview(owner previewOwner, n int, completed bool) (bool, error) {
	dir := previewPath(owner.Proposal, n)
	stored, e := readJSON[previewOwner](d.work, httpPreviewPath(owner.Proposal, n)+"/owner.json")
	if e != nil || *stored != owner {
		return false, ErrConflict
	}
	mark, e := readFile(d.work, dir+"/complete")
	if errors.Is(e, os.ErrNotExist) {
		return false, nil
	}
	if e != nil {
		return false, e
	}
	if !completed && len(strings.TrimSpace(string(mark))) < 64 {
		return false, d.work.Remove(dir + "/complete")
	}
	return true, nil
}

var ErrPreviewName = errors.New("预览产物与保留名称冲突")

// list filters workspace metadata and staging names. A study may declare
// outputs such as .tmp-results/check.csv, so publication needs raw names.
func (d *Dispatcher) previewNames(dir string) ([]string, error) {
	if e := parents(d.work, dir+"/entry", false); e != nil {
		return nil, e
	}
	f, e := d.work.Open(dir)
	if e != nil {
		return nil, e
	}
	defer f.Close()
	return f.Readdirnames(-1)
}

func (d *Dispatcher) publishPreview(p *Proposal, b *baseData, n int) (*Preview, error) {
	dir := previewPath(p.ID, n)
	if e := d.httpStage("http-recovery-reset"); e != nil {
		return nil, e
	}
	// The preview command itself writes manifest.json before it can
	// create output directories. Detect this collision before setup.
	usesManifest := func(file string) bool {
		top, _, _ := strings.Cut(file, "/")
		return strings.EqualFold(top, "manifest.json")
	}
	for file := range b.files {
		if usesManifest(file) {
			return nil, ErrPreviewName
		}
	}
	if cmd := b.commands.Preview; cmd != nil {
		for _, file := range cmd.Outputs {
			if usesManifest(file) {
				return nil, ErrPreviewName
			}
		}
	}
	attempt := dir + "/source"
	if e := parents(d.work, attempt, true); e != nil {
		return nil, e
	}
	if e := d.work.Mkdir(attempt, 0700); e != nil {
		return nil, e
	}
	var manifest string
	v, e := d.computePreview(p, b, n, attempt, func() error {
		data, err := readFile(d.work, attempt+"/manifest.json")
		if err != nil {
			return err
		}
		manifest = hash(data)
		return d.httpStage("http-manifest")
	})
	if e != nil {
		return nil, e
	}
	// Check the entire namespace before moving even the first product.
	if manifest != "" {
		data, err := readFile(d.work, attempt+"/manifest.json")
		if err != nil || hash(data) != manifest {
			return nil, ErrPreviewName
		}
	}
	names, e := d.previewNames(attempt)
	if e != nil {
		return nil, e
	}
	for _, name := range names {
		if strings.EqualFold(name, "source") || strings.EqualFold(name, "complete") || strings.EqualFold(name, "preview.json") || strings.EqualFold(name, "interrupted") ||
			name != "manifest.json" && usesManifest(name) {
			return nil, ErrPreviewName
		}
	}
	// Publish independent copies. The execution tree remains private to this
	// version even if a descendant still has an output open.
	for file := range v.Outputs {
		data, err := readFile(d.work, attempt+"/"+file)
		if err != nil {
			return nil, err
		}
		if err = write(d.work, dir+"/"+file, data); err != nil {
			return nil, err
		}
	}
	if manifest != "" {
		data, err := readFile(d.work, attempt+"/manifest.json")
		if err != nil || hash(data) != manifest {
			return nil, ErrPreviewName
		}
		if err = write(d.work, dir+"/manifest.json", data); err != nil {
			return nil, err
		}
	}
	raw := encode(v)
	if e = write(d.work, dir+"/preview.json", raw); e != nil {
		return nil, e
	}
	if e = d.httpStage("http-preview-json"); e != nil {
		return nil, e
	}
	tmp := dir + "/.tmp-" + token()
	if e = write(d.work, tmp, []byte(hash(raw))); e != nil {
		return nil, e
	}
	if e = syncDir(d.work, dir); e != nil {
		return nil, e
	}
	if e = d.httpStage("http-marker-ready"); e != nil {
		return nil, e
	}
	if e = d.verifyOutputs(dir, v); e != nil {
		return nil, e
	}
	lock, err := d.lock()
	if err != nil {
		return nil, err
	}
	defer lock.Close()
	if e = d.work.Remove(dir + "/interrupted"); e != nil && !errors.Is(e, os.ErrNotExist) {
		return nil, e
	}
	if e = d.work.Rename(tmp, dir+"/complete"); e != nil {
		return nil, e
	}
	if e = syncDir(d.work, dir); e != nil {
		return nil, e
	}
	if e = d.httpStage("http-marker-renamed"); e != nil {
		return nil, e
	}
	_, e = d.indexPreviews(p.ID)
	return v, e
}

func (d *Dispatcher) PreviewRequest(request, id string) (*Preview, error) {
	owner := previewOwner{Request: request, Proposal: id}
	if a := d.actor; a != nil {
		owner.Executor = a.Executor
		owner.Grants = grantList(strings.Join(a.GrantIDs, ","))
		owner.PolicyVersion = a.PolicyVersion
		if a.Step != nil {
			owner.Step = *a.Step
		}
	}
	return indexed(d, "preview", request, id, operation[Preview]{
		preflight: func() error {
			p, e := d.Proposal(id)
			if e != nil {
				return nil
			} // The plan records invalid proposals as refusals.
			claim, err := d.store().PreviewClaim(request)
			if err != nil || claim != nil && string(claim.Owner) != string(encode(owner)) {
				return ErrConflict
			}
			if e = d.store().CheckPreviewClaim(request, id, p.ContentSHA256); e != nil {
				return ErrConflict
			}
			return nil
		},
		plan: func(r *httpIndex) error {
			p, b, e := d.ready(id)
			if e != nil {
				return d.refuse(Request{Proposal: id, RequestID: request}, "", e)
			}
			if e := d.agentReady(request, id); e != nil {
				return e
			}
			if _, _, e = d.previewGrant(owner, p, b); e != nil {
				return e
			}
			r.ID = id
			n, e := d.reservePreview(owner)
			r.Version = n
			return e
		},
		check: func(name string, r *httpIndex) error {
			if r.ID != id || r.Version < 1 {
				return ErrConflict
			}
			if !r.Allocated {
				if e := d.httpStage("http-index-synced"); e != nil {
					return e
				}
			}
			if _, e := d.checkPreview(owner, r.Version, r.Complete); e != nil {
				return e
			}
			if r.Allocated {
				return nil
			}
			if e := d.httpStage("http-preview-created"); e != nil {
				return e
			}
			r.Allocated = true
			return replace(d.work, name, encode(r))
		},
		file: func(r httpIndex) string { return previewPath(id, r.Version) + "/complete" },
		load: func(r httpIndex) (*Preview, error) {
			return d.ReadPreview(id, r.Version)
		},
		publish: func(d *Dispatcher, r *httpIndex) (*Preview, error) {
			p, b, e := d.ready(id)
			if e != nil {
				return nil, e
			}
			// A retry after HTTP index publication bypasses plan.
			if e = d.agentReady(request, id); e != nil {
				return nil, e
			}
			v, e := d.previewJob(owner, p, b, r.Version)
			if d.actor != nil && errors.Is(e, jobs.ErrHeld) {
				e = d.refuse(Request{Proposal: id, RequestID: request}, "", e)
			}
			return v, e
		},
	})
}

func (d *Dispatcher) sweepPreview(request string, s *Sweep, key string, p *Proposal, b *baseData) (*Preview, error) {
	if e := d.httpStage("http-sweep-proposal"); e != nil {
		return nil, e
	}
	owner := previewOwner{Request: request, Proposal: p.ID, Sweep: s.ID, Key: key}
	n, e := d.reservePreview(owner)
	if e != nil {
		return nil, e
	}
	published, e := d.checkPreview(owner, n, false)
	if e != nil {
		return nil, e
	}
	var v *Preview
	if published {
		v, e = d.ReadPreview(p.ID, n)
	} else {
		v, e = d.previewJob(owner, p, b, n)
	}
	if e != nil {
		return nil, e
	}
	if v.ContentSHA256 != p.ContentSHA256 {
		return nil, ErrStale
	}
	if key == s.Expected[0] {
		if e = d.httpStage("http-sweep-first"); e != nil {
			return nil, e
		}
	}
	if key == s.Expected[len(s.Expected)-1] {
		if e = d.httpStage("http-sweep-last"); e != nil {
			return nil, e
		}
	}
	return v, nil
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
		publish: func(d *Dispatcher, r *httpIndex) (*Judgment, error) {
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
			return planned, replace(d.work, file(*r), encode(planned))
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
		publish: func(d *Dispatcher, r *httpIndex) (*Authorization, error) {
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
		publish: func(d *Dispatcher, r *httpIndex) (*Sweep, error) {
			return d.createSweep(r.ID, base, lever, each, func(s *Sweep, k string, p *Proposal, b *baseData) (*Preview, error) {
				return d.sweepPreview(request, s, k, p, b)
			})
		},
	})
}

// AdoptRequest adopts an exception without a preview. It is the way in that
// existed before decisions did, and it records one like every other.
func (d *Dispatcher) AdoptRequest(request, id, run, by string) (*Adoption, error) {
	file := func(r httpIndex) string { return "adoptions/" + r.ID + ".json" }
	return indexed(d, "adoption", request, []string{id, run, by}, operation[Adoption]{
		plan: func(r *httpIndex) error {
			if !valid(id) || !valid(run) || strings.TrimSpace(by) == "" {
				return ErrInvalid
			}
			if e := d.unclaimed("adoption", request); e != nil {
				return e
			}
			r.ID, r.Planned = "adopt-"+token(), []string{decisions.ID(request)}
			return nil
		},
		file: file,
		load: func(r httpIndex) (*Adoption, error) {
			a, e := readJSON[Adoption](d.work, file(r))
			if e != nil || a.Schema != "ariadne.adoption/v1" || a.ID != r.ID || a.Proposal != id || a.Run != run || a.By != by {
				return nil, ErrStale
			}
			if _, e = d.promised("adoption", request); errors.Is(e, ErrConflict) && a.DecisionRequestID == "" {
				e = nil // from before decisions existed
			}
			return a, e
		},
		publish: func(d *Dispatcher, r *httpIndex) (*Adoption, error) {
			a, in, e := d.PlanAdoption(r.ID, request, id, run, by)
			if e != nil {
				return nil, e
			}
			if r.Planned == nil { // an index from before decisions existed
				r.Planned = []string{decisions.ID(request)}
			}
			return a, d.commit("adoption", r, in, a)
		},
		done: d.closed,
	})
}
