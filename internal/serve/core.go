package serve

import (
	"context"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"syscall"
	"time"
)

// Protocol changes when a window can no longer talk to an older core.
const Protocol = "ariadne.core/v1"

const (
	coreLock  = "core.lock"
	coreFile  = "core.json"
	tokenFile = "core.token"
	coreLog   = "core.log"
)

var (
	errNoCore     = errors.New("這個工作區沒有運行中的核心")
	errOtherRuns  = errors.New("運行中的核心使用另一個運行目錄")
	errCoreExists = errors.New("這個工作區已有運行中的核心")
)

// Core tells a window how to find the running core. The token stays in its own
// file, so that this record can be shown.
type Core struct {
	Protocol  string `json:"protocol"`
	PID       int    `json:"pid"`
	Started   string `json:"started_at"`
	URL       string `json:"url"`
	TokenFile string `json:"token_file"`
	Runs      string `json:"runs"`
}

// Address is what a window needs to call a core.
type Address struct {
	URL   string `json:"url"`
	Token string `json:"token"`
}

// shared opens a file that several cores may create at the same moment.
func shared(work *os.Root, name string, flags int) (*os.File, error) {
	flags |= syscall.O_NOFOLLOW | syscall.O_NONBLOCK
	f, e := work.OpenFile(name, flags|os.O_CREATE, 0600)
	// On Darwin the loser of a concurrent creation can be told that the file
	// does not exist.
	if errors.Is(e, os.ErrNotExist) {
		f, e = work.OpenFile(name, flags, 0600)
	}
	return f, e
}

func flock(work *os.Root) (*os.File, error) {
	f, e := shared(work, coreLock, os.O_RDWR)
	if e != nil {
		return nil, e
	}
	for {
		if e = syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); e != syscall.EINTR {
			break
		}
	}
	if e != nil {
		f.Close()
		if errors.Is(e, syscall.EWOULDBLOCK) {
			return nil, errCoreExists
		}
		return nil, e
	}
	return f, nil
}

// hold makes this process the only core of the workspace. It waits a little for
// one that is just ending. The system frees the lock when the process dies.
func hold(ctx context.Context, work *os.Root) (*os.File, error) {
	for end := time.Now().Add(7 * time.Second); ; {
		f, e := flock(work)
		if !errors.Is(e, errCoreExists) || time.Now().After(end) {
			return f, e
		}
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(50 * time.Millisecond):
		}
	}
}

func replace(work *os.Root, name string, data []byte) error {
	tmp := name + ".tmp"
	if e := work.Remove(tmp); e != nil && !errors.Is(e, os.ErrNotExist) {
		return e
	}
	f, e := work.OpenFile(tmp, os.O_CREATE|os.O_EXCL|os.O_WRONLY|syscall.O_NOFOLLOW, 0600)
	if e != nil {
		return e
	}
	info, e := f.Stat()
	if e == nil && info.Mode().Perm()&0077 != 0 {
		e = errors.New("令牌檔會被其他用戶讀到")
	}
	if e == nil {
		_, e = f.Write(data)
	}
	if e = errors.Join(e, f.Sync(), f.Close()); e != nil {
		work.Remove(tmp)
		return e
	}
	return work.Rename(tmp, name)
}

func withdraw(work *os.Root) {
	work.Remove(coreFile)
	work.Remove(tokenFile)
}

// announce writes the token first: whoever sees the record can use it.
func (a *api) announce() error {
	work := a.store.work
	a.core = Core{Protocol: Protocol, PID: os.Getpid(), Started: time.Now().UTC().Format(time.RFC3339Nano),
		URL: "http://" + a.host, TokenFile: filepath.Join(work.Name(), tokenFile), Runs: a.runs.Name()}
	data, e := json.Marshal(a.core)
	if e == nil {
		e = replace(work, tokenFile, []byte(a.token))
	}
	if e == nil {
		e = replace(work, coreFile, data)
	}
	return e
}

func small(work *os.Root, name string) ([]byte, error) {
	f, e := work.OpenFile(name, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if e != nil {
		return nil, e
	}
	defer f.Close()
	info, e := f.Stat()
	if e != nil || !info.Mode().IsRegular() || info.Mode().Perm()&0077 != 0 || info.Size() > 1<<16 {
		return nil, errNoCore
	}
	return io.ReadAll(f)
}

// Attach finds the running core of a workspace. The lock proves that one is
// alive, and its own answer proves that the record is not from an earlier one.
func Attach(ctx context.Context, runs, workspace string) (Address, error) {
	var none Address
	work, e := realRoot(workspace)
	if e != nil {
		return none, e
	}
	defer work.Close()
	if f, e := flock(work); e == nil {
		f.Close()
		return none, errNoCore
	} else if !errors.Is(e, errCoreExists) {
		return none, e
	}
	data, e := small(work, coreFile)
	if e != nil {
		return none, errNoCore
	}
	token, e := small(work, tokenFile)
	if e != nil {
		return none, errNoCore
	}
	var c Core
	if json.Unmarshal(data, &c) != nil || c.Protocol != Protocol {
		return none, errors.New("運行中的核心版本不同，請先結束它")
	}
	u, e := url.Parse(c.URL)
	if e != nil || u.Scheme != "http" || u.Host == "" || u.Path != "" {
		return none, errNoCore
	}
	if host, _, e := net.SplitHostPort(u.Host); e != nil || host != "127.0.0.1" && host != "::1" {
		return none, errNoCore
	}
	if raw, e := hex.DecodeString(string(token)); e != nil || len(raw) != 32 {
		return none, errNoCore
	}
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	q, e := http.NewRequestWithContext(ctx, "GET", c.URL+"/v1/core", nil)
	if e != nil {
		return none, e
	}
	q.Header.Set("Authorization", "Bearer "+string(token))
	client := http.Client{
		Transport:     &http.Transport{DisableKeepAlives: true}, // no proxy
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
	r, e := client.Do(q)
	if e != nil {
		return none, errNoCore
	}
	defer r.Body.Close()
	var live Core
	if r.StatusCode != 200 || json.NewDecoder(io.LimitReader(r.Body, 1<<16)).Decode(&live) != nil || live != c {
		return none, errNoCore
	}
	root, e := realRoot(runs)
	if e != nil {
		return none, e
	}
	defer root.Close()
	if root.Name() != c.Runs {
		return none, errOtherRuns
	}
	return Address{c.URL, string(token)}, nil
}

// Detach returns the running core, or starts one that outlives its caller.
// command builds the process that will call Resident.
func Detach(ctx context.Context, runs, workspace string, command func() (*exec.Cmd, error)) (Address, error) {
	var none Address
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	for {
		a, e := Attach(ctx, runs, workspace)
		if !errors.Is(e, errNoCore) {
			return a, e
		}
		a, e = launch(ctx, runs, workspace, command)
		if !errors.Is(e, errCoreExists) {
			return a, e
		}
		select {
		case <-ctx.Done():
			return none, e
		case <-time.After(100 * time.Millisecond):
		}
	}
}

// exitExists is the exit code of a core that found another one.
const exitExists = 3

func ExitCode(e error) int {
	if errors.Is(e, errCoreExists) {
		return exitExists
	}
	return 2
}

// launch starts a core and waits for its address. Another window can do the
// same at that moment. Whichever core gets the lock serves both.
func launch(ctx context.Context, runs, workspace string, command func() (*exec.Cmd, error)) (Address, error) {
	var a Address
	work, e := realRoot(workspace)
	if e != nil {
		return a, e
	}
	defer work.Close()
	log, e := shared(work, coreLog, os.O_WRONLY|os.O_APPEND)
	if e != nil {
		return a, e
	}
	defer log.Close()
	c, e := command()
	if e != nil {
		return a, e
	}
	c.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	c.Stdin, c.Stderr = nil, log
	out, e := c.StdoutPipe()
	if e != nil {
		return a, e
	}
	if e = c.Start(); e != nil {
		return a, e
	}
	ready := make(chan error, 1)
	go func() { ready <- json.NewDecoder(io.LimitReader(out, 1<<16)).Decode(&a) }()
	discard := func() {
		c.Process.Kill()
		<-ready
		c.Wait()
	}
	for {
		select {
		case e = <-ready:
			if e == nil {
				return a, c.Process.Release()
			}
			// It has closed its output and is about to exit with a reason.
			late := time.AfterFunc(5*time.Second, func() { c.Process.Kill() })
			c.Wait()
			late.Stop()
			if c.ProcessState.ExitCode() == exitExists {
				return Address{}, errCoreExists
			}
			return Address{}, errors.New("核心沒有啟動，原因見工作區的 " + coreLog)
		case <-ctx.Done():
			discard()
			return Address{}, ctx.Err()
		case <-time.After(100 * time.Millisecond):
		}
		// While another core answers, ours only waits for the lock.
		other, e := Attach(ctx, runs, workspace)
		if errors.Is(e, errNoCore) {
			continue
		}
		if data, err := small(work, coreFile); err == nil {
			var now Core
			if json.Unmarshal(data, &now) == nil && now.PID == c.Process.Pid {
				continue // ours; its address is on the way
			}
		}
		discard()
		return other, e
	}
}

func authorized(r *http.Request, token string) bool {
	auth := r.Header.Values("Authorization")
	return len(auth) == 1 && subtle.ConstantTimeCompare([]byte(auth[0]), []byte("Bearer "+token)) == 1
}
