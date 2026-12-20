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
	"time"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/lineage"
)

type api struct {
	host, token string
	runs        *os.Root
	store       *store
	reader      func(*lineage.Run) evidence
}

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
	if err = json.NewEncoder(out).Encode(map[string]string{"url": "http://" + a.host, "token": a.token}); err != nil {
		return err
	}
	server := &http.Server{Handler: a, ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 30 * time.Second, IdleTimeout: 30 * time.Second}
	done := make(chan error, 1)
	go func() { done <- server.Serve(ln) }()
	eof := make(chan struct{})
	go func() { io.Copy(io.Discard, in); close(eof) }()
	select {
	case <-ctx.Done():
	case <-eof:
	case err = <-done:
		return err
	}
	grace, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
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

func disjoint(root, other *os.Root) error {
	info, err := root.Stat(".")
	if err != nil {
		return err
	}
	for p := other.Name(); ; p = filepath.Dir(p) {
		current, err := os.Stat(p)
		if err != nil {
			return err
		}
		if os.SameFile(info, current) {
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
	defer work.Close()
	root, err := realRoot(runs)
	if err != nil {
		return nil, fmt.Errorf("无法打开运行目录: %w", err)
	}
	if err = disjoint(root, work); err == nil {
		err = disjoint(work, root)
	}
	if err != nil {
		root.Close()
		return nil, err
	}
	s, err := openStore(work)
	if err != nil {
		root.Close()
		return nil, fmt.Errorf("无法打开选区目录: %w", err)
	}
	return &api{runs: root, store: s, host: host, token: token}, nil
}

func (a *api) close() { a.store.root.Close(); a.runs.Close() }
