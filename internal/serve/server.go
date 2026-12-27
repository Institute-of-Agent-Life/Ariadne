// Package serve exposes verified, read-only runs and workspace selections on loopback.
package serve

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"time"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/lineage"
)

type api struct {
	host, token string
	runs        *os.Root
	store       *store
	reader      func(*lineage.Run) evidence
	core        Core
	desk        *desk // only in a running core
}

// Run serves until ctx ends or in closes. A nil in is a resident core, which
// outlives the window that asked for it.
func Run(ctx context.Context, runs, workspace, addr string, in io.Reader, out io.Writer) error {
	host, _, err := net.SplitHostPort(addr)
	if err != nil || host != "127.0.0.1" && host != "::1" {
		return errors.New("监听地址只允许 127.0.0.1 或 ::1，并须指定端口")
	}
	ln, err := net.Listen("tcp", addr)
	if err != nil {
		return fmt.Errorf("无法监听本机地址: %w", err)
	}
	defer ln.Close()
	var secret [32]byte
	rand.Read(secret[:])
	a, err := newAPI(runs, workspace, ln.Addr().String(), hex.EncodeToString(secret[:]))
	if err != nil {
		return err
	}
	defer a.close()
	lock, err := hold(ctx, a.store.work)
	if err != nil {
		return err
	}
	defer lock.Close()
	withdraw(a.store.work)
	defer withdraw(a.store.work)
	ending, end := context.WithCancel(context.Background())
	defer end()
	if a.desk, err = openDesk(ending, a); err != nil {
		return err
	}
	defer a.desk.Close()
	// Whoever takes a lock next finishes what was left as well, so a study that
	// cannot be read does not keep the others from being served.
	if err = a.desk.bench.Recover(); err != nil {
		fmt.Fprintln(os.Stderr, "未能补完全部中断的写入：", describe(err))
	}
	if err = a.announce(); err != nil {
		return err
	}
	if err = json.NewEncoder(out).Encode(map[string]string{"url": "http://" + a.host, "token": a.token}); err != nil {
		return err
	}
	server := &http.Server{Handler: a, ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 30 * time.Second, IdleTimeout: 30 * time.Second}
	// Shutdown takes a connection on which nothing was asked yet for busy in its first
	// five seconds, which would use up the grace of a core that has nothing left to do.
	var silent sync.Map
	var over atomic.Bool
	server.ConnState = func(c net.Conn, state http.ConnState) {
		if state != http.StateNew {
			silent.Delete(c)
			return
		}
		silent.Store(c, nil)
		if over.Load() { // it was taken just before, and may have missed the sweep below
			c.Close()
		}
	}
	server.RegisterOnShutdown(func() {
		over.Store(true)
		silent.Range(func(c, _ any) bool { c.(net.Conn).Close(); return true })
	})
	done := make(chan error, 1)
	go func() { done <- server.Serve(ln) }()
	a.desk.reconnect()
	a.desk.asking.Go(func() {
		if err := a.desk.bench.Reconcile(ending); err != nil {
			fmt.Fprintln(os.Stderr, "未能核实全部检索：", describe(err))
		}
	})
	eof := make(chan struct{})
	if in != nil {
		go func() { io.Copy(io.Discard, in); close(eof) }()
	}
	select {
	case <-ctx.Done():
	case <-eof:
	case err = <-done:
		return err
	}
	withdraw(a.store.work) // no window may join a core that ends
	end()
	// Requests and turns share one grace. A client that sends nothing must not
	// give a turn more time.
	grace, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	closed := make(chan struct{})
	go func() { a.desk.engine.close(grace); close(closed) }()
	defer func() { <-closed }()
	if err = server.Shutdown(grace); err != nil {
		return server.Close()
	}
	return nil
}

func realRoot(dir string) (*os.Root, error) {
	p, err := filepath.EvalSymlinks(dir)
	if err != nil {
		return nil, err
	}
	p, err = filepath.Abs(p)
	if err != nil {
		return nil, err
	}
	return os.OpenRoot(p)
}

// The descriptors survive a rename. Check the original resolved paths as
// well, including ancestors that may have been replaced by symlinks.
func checkRoots(runs, work *os.Root) error {
	runInfo, err := runs.Stat(".")
	if err != nil {
		return err
	}
	workInfo, err := work.Stat(".")
	if err != nil {
		return err
	}
	if err := disjoint(runs.Name(), runInfo, workInfo); err != nil {
		return err
	}
	return disjoint(work.Name(), workInfo, runInfo)
}

func disjoint(name string, pinned, other os.FileInfo) error {
	for p := name; ; p = filepath.Dir(p) {
		current, err := os.Lstat(p)
		if err != nil {
			return err
		}
		if !current.IsDir() || p == name && !os.SameFile(pinned, current) {
			return errors.New("运行目录或工作区已移动或被替换")
		}
		if os.SameFile(other, current) {
			return errors.New("运行目录与工作区不能相同或互相包含")
		}
		if filepath.Dir(p) == p {
			return nil
		}
	}
}

func newAPI(runs, workspace, host, token string) (*api, error) {
	work, err := realRoot(workspace)
	if err != nil {
		return nil, fmt.Errorf("无法打开工作区: %w", err)
	}
	root, err := realRoot(runs)
	if err != nil {
		work.Close()
		return nil, fmt.Errorf("无法打开运行目录: %w", err)
	}
	s, err := openStore(work, root)
	if err != nil {
		work.Close()
		root.Close()
		return nil, fmt.Errorf("无法打开选区目录: %w", err)
	}
	return &api{runs: root, store: s, host: host, token: token}, nil
}

func (a *api) close() {
	a.store.root.Close()
	a.store.work.Close()
	a.runs.Close()
}
