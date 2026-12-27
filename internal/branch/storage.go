// Package branch constructs immutable proposals and dispatches authorized
// runs. Mutable workspace indices are projections of the published files.
package branch

import (
	"bytes"
	"crypto/rand"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"syscall"
	"time"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/budget"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/jobs"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/policy"
)

var (
	ErrConflict     = errors.New("请求绑定冲突")
	ErrStale        = errors.New("证据或版本不匹配")
	ErrUnauthorized = errors.New("没有匹配授权或额度已用尽")
	ErrScope        = errors.New("提案范围不符")
	ErrInvalid      = errors.New("无效声明或请求")
	safeID          = regexp.MustCompile("^[a-zA-Z0-9][a-zA-Z0-9_.-]{0,199}$")
)

// ValidName is the rule for the name of a value, for everybody who reads levers.json.
func ValidName(s string) bool { return valid(s) }

func valid(s string) bool  { return safeID.MatchString(s) }
func now() string          { return time.Now().UTC().Format(time.RFC3339Nano) }
func hash(b []byte) string { return fmt.Sprintf("%x", sha256.Sum256(b)) }
func encode(v any) []byte {
	// Only internal JSON types (strings, integers, booleans and collections).
	b, err := json.Marshal(v)
	if err != nil {
		panic(err)
	}
	return b
}
func canonical(v any) string {
	var obj any
	dec := json.NewDecoder(bytes.NewReader(encode(v)))
	dec.UseNumber()
	if err := dec.Decode(&obj); err != nil {
		panic(err)
	}
	return hash(encode(obj))
}
func token() string { return strings.ToLower(rand.Text()) }

type Dispatcher struct {
	actor         *Agent
	verifiedProbe *reuseProbe
	held          *os.File
	group         *jobs.Group
	Configure     func(*jobs.Store)
	Inputs        InputSource // nil until a study can replace inputs

	work *os.Root
	runs *os.Root
	// Fault points are scoped to one dispatcher, never shared across clients.
	interrupt func(string) error
}

func Open(runs, workspace string) (*Dispatcher, error) {
	open := func(name string) (*os.Root, error) {
		if name == "" {
			return nil, ErrInvalid
		}
		abs, e := filepath.Abs(name)
		if e != nil {
			return nil, e
		}
		p, e := filepath.EvalSymlinks(abs)
		if e != nil {
			return nil, e
		}
		return os.OpenRoot(p)
	}
	w, e := open(workspace)
	if e != nil {
		return nil, e
	}
	r, e := open(runs)
	if e != nil {
		w.Close()
		return nil, e
	}
	d := &Dispatcher{work: w, runs: r}
	if e = d.checkRoots(); e != nil {
		d.Close()
		return nil, e
	}
	return d, nil
}
func (d *Dispatcher) Close() { d.work.Close(); d.runs.Close() }
func (d *Dispatcher) checkRoots() error {
	for a, b := range map[*os.Root]*os.Root{d.work: d.runs, d.runs: d.work} {
		pinned, e := a.Stat(".")
		if e != nil {
			return e
		}
		other, e := b.Stat(".")
		if e != nil {
			return e
		}
		for p := a.Name(); ; p = filepath.Dir(p) {
			info, e := os.Lstat(p)
			if e != nil {
				return e
			}
			if !info.IsDir() || p == a.Name() && !os.SameFile(info, pinned) || os.SameFile(info, other) {
				return errors.New("工作区或运行目录改变或重叠")
			}
			if p == filepath.Dir(p) {
				break
			}
		}
	}
	return nil
}
func parents(r *os.Root, p string, makeDirs bool) error {
	if !fs.ValidPath(p) || strings.ContainsAny(p, "\\\x00") {
		return ErrInvalid
	}
	dir := "."
	for _, part := range strings.Split(path.Dir(p), "/") {
		dir = path.Join(dir, part)
		if makeDirs {
			if e := r.Mkdir(dir, 0700); e != nil && !errors.Is(e, os.ErrExist) {
				return e
			}
		}
		i, e := r.Lstat(dir)
		if e != nil {
			return e
		}
		if !i.IsDir() {
			return ErrInvalid
		}
	}
	return nil
}
func readFile(r *os.Root, p string) ([]byte, error) { return readWithHook(r, p, nil) }
func readWithHook(r *os.Root, p string, beforeOpen func() error) ([]byte, error) {
	if e := parents(r, p, false); e != nil {
		return nil, e
	}
	i, e := r.Lstat(p)
	if e != nil {
		return nil, e
	}
	if !i.Mode().IsRegular() {
		return nil, ErrInvalid
	}
	if beforeOpen != nil {
		if e = beforeOpen(); e != nil {
			return nil, e
		}
	}
	f, e := r.OpenFile(p, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if e != nil {
		return nil, e
	}
	defer f.Close()
	st, e := f.Stat()
	if e != nil || !st.Mode().IsRegular() || !os.SameFile(i, st) {
		return nil, ErrStale
	}
	return io.ReadAll(f)
}
func readJSON[T any](r *os.Root, p string) (*T, error) {
	return readJSONHook[T](r, p, nil)
}
func readJSONHook[T any](r *os.Root, p string, hook func() error) (*T, error) {
	b, e := readWithHook(r, p, hook)
	if e != nil {
		return nil, e
	}
	var x T
	if e = json.Unmarshal(b, &x); e != nil {
		return nil, e
	}
	if reg, ok := any(&x).(*Binding); ok {
		if string(reg.Executor) == policy.Local() {
			reg.Executor = ""
		}
		if bytes.Equal(reg.record(), b) {
			return &x, nil
		}
	}
	if !bytes.Equal(encode(x), b) {
		return nil, fmt.Errorf("%w: %s", ErrStale, p)
	}
	return &x, nil
}
func list(r *os.Root, p string) ([]string, error) {
	if e := parents(r, p+"/entry", false); e != nil {
		if errors.Is(e, os.ErrNotExist) {
			return nil, nil
		}
		return nil, e
	}
	f, e := r.Open(p)
	if e != nil {
		return nil, e
	}
	defer f.Close()
	names, e := f.Readdirnames(-1)
	if e != nil {
		return nil, e
	}
	names = slices.DeleteFunc(names, func(s string) bool {
		return strings.HasPrefix(s, "._") || s == ".DS_Store" || strings.HasPrefix(s, ".tmp-")
	})
	slices.Sort(names)
	return names, nil
}
func syncDir(r *os.Root, p string) error {
	f, e := r.Open(p)
	if e != nil {
		return e
	}
	defer f.Close()
	return f.Sync()
}
func write(r *os.Root, p string, data []byte) error {
	if e := parents(r, p, true); e != nil {
		return e
	}
	f, e := r.OpenFile(p, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if e != nil {
		return e
	}
	if _, e = f.Write(data); e == nil {
		e = f.Sync()
	}
	return errors.Join(e, f.Close())
}
func replace(r *os.Root, p string, data []byte) error {
	tmp := path.Join(path.Dir(p), ".tmp-"+token())
	if e := write(r, tmp, data); e != nil {
		return e
	}
	if e := r.Rename(tmp, p); e != nil {
		return e
	}
	return syncDir(r, path.Dir(p))
}
func (d *Dispatcher) publish(dir, name string, v any) error {
	w := d.work
	if e := parents(w, dir, true); e != nil {
		return e
	}
	tmp := path.Join(path.Dir(dir), ".tmp-"+token())
	if e := w.Mkdir(tmp, 0700); e != nil {
		return e
	}
	if e := write(w, tmp+"/"+name, encode(v)); e != nil {
		return e
	}
	if e := syncDir(w, tmp); e != nil {
		return e
	}
	if e := w.Rename(tmp, dir); e != nil {
		return e
	}
	return syncDir(w, path.Dir(dir))
}

func (d *Dispatcher) lock() (*os.File, error) {
	if e := d.checkRoots(); e != nil {
		return nil, e
	}
	if e := jobs.Received(d.work); e != nil {
		return nil, e
	}
	const p = "dispatch.lock"
	if i, e := d.work.Lstat(p); e == nil && !i.Mode().IsRegular() {
		return nil, ErrInvalid
	} else if e != nil && !errors.Is(e, os.ErrNotExist) {
		return nil, e
	}
	f, e := d.work.OpenFile(p, os.O_RDWR|os.O_CREATE|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0600)
	// Concurrent first opens on Darwin can lose the O_CREAT lookup.
	// Only join the winner's permanent lock file.
	if errors.Is(e, os.ErrNotExist) {
		f, e = d.work.OpenFile(p, os.O_RDWR|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0600)
	}
	if e != nil {
		return nil, e
	}
	fail := func(e error) (*os.File, error) { f.Close(); return nil, e }
	for {
		e = syscall.Flock(int(f.Fd()), syscall.LOCK_EX)
		if e != syscall.EINTR {
			break
		}
	}
	if e != nil {
		return fail(e)
	}
	if e = d.checkRoots(); e != nil {
		return fail(e)
	}
	i, e := f.Stat()
	if e != nil || !i.Mode().IsRegular() || i.Sys().(*syscall.Stat_t).Nlink != 1 {
		return fail(ErrInvalid)
	}
	cur, e := d.work.Lstat(p)
	if e != nil || !os.SameFile(i, cur) {
		return fail(ErrStale)
	}
	host, _ := os.Hostname()
	if e = f.Truncate(0); e == nil {
		_, e = f.Write(encode(map[string]any{"pid": os.Getpid(), "started_at": now(), "host": host}))
	}
	if e == nil {
		e = f.Sync()
	}
	if e != nil {
		return fail(e)
	}
	return f, nil
}
func locked[T any](d *Dispatcher, fn func() (*T, error)) (*T, error) {
	return withLedger(d, func(conflicts) (*T, error) { return fn() })
}

func withLedger[T any](d *Dispatcher, fn func(conflicts) (*T, error)) (*T, error) {
	return transaction(d, func(_ *Dispatcher, c conflicts) (*T, error) { return fn(c) })
}
func (d *Dispatcher) unlock() {
	if d.held != nil {
		d.held.Close()
		d.held = nil
	}
}
func (d *Dispatcher) relock() error {
	if d.held != nil {
		return nil
	}
	l, e := d.lock()
	d.held = l
	if e != nil {
		return e
	}
	return d.store().RepairDirtyLocked()
}

// A transaction owns its own descriptor, including while a sweep drops
// and reacquires the lock between independent deliveries.
func transaction[T any](original *Dispatcher, fn func(*Dispatcher, conflicts) (*T, error)) (*T, error) {
	copy := *original
	d := &copy
	l, e := d.lock()
	if e != nil {
		return nil, e
	}
	d.held = l
	defer d.unlock()
	if e = d.store().RecoverLocked(); e != nil {
		return nil, e
	}
	blocked, e := d.reconcile()
	if e != nil {
		return nil, e
	}
	if e = d.migrate(); e != nil {
		return nil, e
	}
	return fn(d, blocked)
}

type Refusal struct {
	At                    string   `json:"at"`
	Proposal              string   `json:"proposal"`
	RequestID             string   `json:"request_id"`
	RequestedBy           string   `json:"requested_by"`
	Reason                string   `json:"reason"`
	Scope                 string   `json:"scope"`
	AuthorizationsChecked []string `json:"authorizations_checked"`
}

func (d *Dispatcher) refuse(req Request, scope string, cause error) error {
	const p = "refusals.jsonl"
	reason := cause.Error()
	if a := d.actor; a != nil {
		opaque := func(x string) string { return "sha256:" + hash([]byte(x))[:16] }
		req.RequestedBy = a.Executor
		if !valid(req.RequestID) {
			req.RequestID = opaque(req.RequestID)
		}
		if proposal, e := d.Proposal(req.Proposal); e != nil {
			req.Proposal = opaque(req.Proposal)
			scope = ""
		} else {
			scope = proposal.Scope
		}
		if _, e := d.Authorization(req.Authorization); e != nil {
			req.Authorization = opaque(req.Authorization)
		}
		reason = "invalid"
		held := errors.Is(cause, jobs.ErrHeld)
		for _, v := range []struct {
			err  error
			code string
		}{{ErrConflict, "conflict"}, {ErrStale, "stale"}, {ErrUnauthorized, "unauthorized"}, {ErrScope, "scope"}, {policy.ErrDenied, "denied"}, {budget.ErrLimit, "limit"}, {jobs.ErrRisk, "risk"}, {jobs.ErrConflict, "conflict"}, {jobs.ErrUnverified, "unverified"}} {
			if errors.Is(cause, v.err) {
				cause = v.err
				reason = v.code
				break
			}
		}
		if reason == "invalid" && d.interrupt == nil {
			cause = ErrInvalid
		}
		if held {
			// The agent is told that it was a decision, but not which.
			cause, reason = fmt.Errorf("%w: %w", cause, jobs.ErrHeld), "held"
		}
	}
	if i, e := d.work.Lstat(p); e == nil && !i.Mode().IsRegular() {
		return errors.Join(cause, ErrInvalid)
	}
	f, e := d.work.OpenFile(p, os.O_WRONLY|os.O_APPEND|os.O_CREATE|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0600)
	if e != nil {
		return errors.Join(cause, e)
	}
	defer f.Close()
	i, e := f.Stat()
	if e != nil || !i.Mode().IsRegular() || i.Sys().(*syscall.Stat_t).Nlink != 1 {
		return errors.Join(cause, ErrInvalid)
	}
	checked := []string{}
	if req.Authorization != "" {
		checked = append(checked, req.Authorization)
	}
	b := encode(Refusal{now(), req.Proposal, req.RequestID, req.RequestedBy, reason, scope, checked})
	if _, e = f.Write(append(b, '\n')); e == nil {
		e = f.Sync()
	}
	return errors.Join(cause, e)
}

// publishFile runs under dispatch.lock. The temporary name identifies
// its destination even if the process dies before writing a single byte.
func (d *Dispatcher) publishFile(name, stage string, data []byte) error {
	r := d.work
	if e := parents(r, name, true); e != nil {
		return e
	}
	absent := func() error {
		if _, e := r.Lstat(name); errors.Is(e, os.ErrNotExist) {
			return nil
		} else if e != nil {
			return e
		}
		return ErrConflict
	}
	if e := absent(); e != nil {
		return e
	}
	dir := path.Dir(name)
	tmp := dir + "/.tmp-" + path.Base(name)
	f, e := r.OpenFile(tmp, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if e != nil {
		return e
	}
	if d.interrupt != nil {
		e = d.interrupt(stage + "-created")
		if e == nil {
			n := len(data) / 2
			_, e = f.Write(data[:n])
			data = data[n:]
		}
		if e == nil {
			e = d.interrupt(stage + "-writing")
		}
	}
	if e == nil {
		_, e = f.Write(data)
	}
	if e == nil {
		e = f.Sync()
	}
	if err := errors.Join(e, f.Close()); err != nil {
		return err
	}
	if e = absent(); e != nil {
		return e
	}
	if e = r.Rename(tmp, name); e != nil {
		return e
	}
	return syncDir(r, dir)
}

// A torn request must keep its id reserved, but has not yet charged a use.
// A torn summary is disposable: its inputs are the durable per-key results.
func (d *Dispatcher) recoverTemps(dir string) error {
	r := d.work
	if e := parents(r, dir+"/entry", false); errors.Is(e, os.ErrNotExist) {
		return nil
	} else if e != nil {
		return e
	}
	f, e := r.Open(dir)
	if e != nil {
		return e
	}
	names, e := f.Readdirnames(-1)
	f.Close()
	if e != nil {
		return e
	}
	changed := false
	for _, name := range names {
		dst, ok := strings.CutPrefix(name, ".tmp-")
		if !ok || !strings.HasSuffix(dst, ".json") || !valid(strings.TrimSuffix(dst, ".json")) {
			continue
		}
		p := dir + "/" + name
		info, e := r.Lstat(p)
		if e != nil || !info.Mode().IsRegular() {
			continue
		}
		if dir == "requests" {
			blocked := dir + "/.interrupted-" + dst
			if _, e := r.Lstat(blocked); errors.Is(e, os.ErrNotExist) {
				if e = r.Rename(p, blocked); e != nil {
					return e
				}
				changed = true
			}
		} else if strings.HasPrefix(dst, "summary-") || strings.HasSuffix(dir, "/requests") {
			if e = r.Remove(p); e != nil {
				return e
			}
			changed = true
		}
	}
	if changed {
		return syncDir(r, dir)
	}
	return nil
}
