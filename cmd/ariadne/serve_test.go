package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"syscall"
	"testing"
	"time"
)

func TestServeRefuses(t *testing.T) {
	runs, work := t.TempDir(), t.TempDir()
	nested := filepath.Join(runs, "nested")
	alias := filepath.Join(work, "alias")
	if err := os.Mkdir(nested, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(nested, alias); err != nil {
		t.Fatal(err)
	}
	linkedWork := t.TempDir()
	if err := os.Symlink(runs, filepath.Join(linkedWork, "selections")); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct{ name, dir, ws, addr string }{
		{"linkedSelections", runs, linkedWork, "127.0.0.1:0"},
		{"same", runs, runs, "127.0.0.1:0"}, {"inside", runs, nested, "127.0.0.1:0"}, {"ancestor", nested, runs, "127.0.0.1:0"},
		{"alias", runs, alias, "127.0.0.1:0"}, {"aliasReverse", alias, runs, "127.0.0.1:0"},
		{"all", runs, work, "0.0.0.0:0"}, {"ipv6all", runs, work, "[::]:0"}, {"name", runs, work, "localhost:0"}, {"other", runs, work, "127.0.0.2:0"}, {"missing", runs, "", "127.0.0.1:0"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var out, stderr bytes.Buffer
			code := run([]string{"serve", "-runs", tc.dir, "-workspace", tc.ws, "-addr", tc.addr}, &out, &stderr)
			if code != 2 || out.Len() != 0 || stderr.Len() == 0 || strings.Contains(stderr.String(), "usage: ariadne baseline") {
				t.Fatalf("exit %d %q %q", code, out.String(), stderr.String())
			}
		})
	}
}

func TestServeProcess(t *testing.T) {
	bin := filepath.Join(t.TempDir(), "ariadne")
	if b, err := exec.Command("go", "build", "-o", bin, ".").CombinedOutput(); err != nil {
		t.Fatalf("%v: %s", err, b)
	}
	for _, mode := range []string{"stdin", "SIGTERM", "SIGINT"} {
		t.Run(mode, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
			defer cancel()
			args := []string{"serve", "-runs", t.TempDir(), "-workspace", t.TempDir()}
			host := "127.0.0.1"
			if mode == "SIGINT" {
				host = "::1"
				args = append(args, "-addr", "[::1]:0")
			}
			cmd := exec.CommandContext(ctx, bin, args...)
			var stderr bytes.Buffer
			cmd.Stderr = &stderr
			in, err := cmd.StdinPipe()
			if err != nil {
				t.Fatal(err)
			}
			defer in.Close()
			out, err := cmd.StdoutPipe()
			if err != nil {
				t.Fatal(err)
			}
			if err = cmd.Start(); err != nil {
				t.Fatal(err)
			}
			defer func() {
				if cmd.ProcessState == nil {
					cancel()
					cmd.Wait()
				}
			}()
			line, err := bufio.NewReader(out).ReadBytes('\n')
			if err != nil {
				cmd.Wait()
				t.Fatalf("first line: %v %s", err, stderr.String())
			}
			var h struct{ URL, Token string }
			if err = json.Unmarshal(line, &h); err != nil || !regexp.MustCompile("^[0-9a-f]{64}$").MatchString(h.Token) || !strings.HasPrefix(h.URL, "http://") {
				t.Fatalf("invalid startup JSON: %v", err)
			}
			addr := strings.TrimPrefix(h.URL, "http://")
			actual, _, err := net.SplitHostPort(addr)
			if err != nil || actual != host {
				t.Fatalf("bound %q %v", addr, err)
			}
			client := &http.Client{Timeout: 3 * time.Second, Transport: &http.Transport{DisableKeepAlives: true}}
			for _, want := range []int{401, 200} {
				req, err := http.NewRequest("GET", h.URL+"/v1/tree", nil)
				if err != nil {
					t.Fatal(err)
				}
				if want == 200 {
					req.Header.Set("Authorization", "Bearer "+h.Token)
				}
				resp, err := client.Do(req)
				if err != nil {
					t.Fatal(err)
				}
				resp.Body.Close()
				if resp.StatusCode != want {
					t.Fatal(resp.StatusCode)
				}
			}
			switch mode {
			case "stdin":
				err = in.Close()
			case "SIGTERM":
				err = cmd.Process.Signal(syscall.SIGTERM)
			case "SIGINT":
				err = cmd.Process.Signal(os.Interrupt)
			}
			if err != nil {
				t.Fatal(err)
			}
			if err = cmd.Wait(); err != nil {
				t.Fatalf("exit: %v %s", err, stderr.String())
			}
			if conn, err := net.DialTimeout("tcp", addr, time.Second); err == nil {
				conn.Close()
				t.Fatal("still listening")
			}
		})
	}
}
