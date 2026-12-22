package assist

import (
	"bytes"
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"os/user"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"time"
	"unicode"
	"unsafe"
)

const sandboxExec = "/usr/bin/sandbox-exec"

// canonical asks the kernel for the path that sandbox rules are matched with.
// It resolves links, letter case and volume aliases. The missing end of a path
// is kept, so a folder on a detached volume stays protected.
func canonical(name string) (string, error) {
	if !filepath.IsAbs(name) || strings.ContainsFunc(name, func(r rune) bool { return r == '"' || r == '\\' || unicode.IsControl(r) }) {
		return "", fmt.Errorf("%w：路徑無法寫入設定檔", ErrSandbox)
	}
	name = filepath.Clean(name)
	f, err := os.Open(name)
	if errors.Is(err, os.ErrNotExist) && name != "/" {
		parent, err := canonical(filepath.Dir(name))
		return filepath.Join(parent, filepath.Base(name)), err
	}
	if err != nil {
		return "", ErrSandbox
	}
	defer f.Close()
	const getPath = 50 // F_GETPATH
	buf := make([]byte, 1024)
	if _, _, errno := syscall.Syscall(syscall.SYS_FCNTL, f.Fd(), getPath, uintptr(unsafe.Pointer(&buf[0]))); errno != 0 {
		return "", ErrSandbox
	}
	real, _, _ := bytes.Cut(buf, []byte{0})
	if strings.ContainsAny(string(real), "\"\\\n") {
		return "", fmt.Errorf("%w：路徑無法寫入設定檔", ErrSandbox)
	}
	return string(real), nil
}

// within compares without letter case, as the usual macOS volumes do.
func within(name, dir string) bool {
	name, dir = strings.ToLower(name), strings.ToLower(dir)
	return name == dir || strings.HasPrefix(name, strings.TrimSuffix(dir, "/")+"/")
}

// homes lists the account's home folder and the one named by HOME.
func homes() ([]string, error) {
	u, err := user.Current()
	if err != nil || u.HomeDir == "" {
		return nil, fmt.Errorf("%w：找不到家目錄", ErrSandbox)
	}
	list := []string{u.HomeDir}
	if h := os.Getenv("HOME"); h != "" {
		list = append(list, h)
	}
	return list, nil
}

// profile writes the rules in their fixed order. The last matching rule wins.
func (x *work) profile() (string, error) {
	home, err := homes()
	if err != nil {
		return "", err
	}
	failed := error(nil)
	resolve := func(list ...string) []string {
		var out []string
		for _, name := range list {
			real, err := canonical(name)
			failed = errors.Join(failed, err)
			if err == nil && !slices.Contains(out, real) {
				out = append(out, real)
			}
		}
		return out
	}
	home = resolve(home...)
	study := resolve(slices.Concat([]string{x.Store.Root.Name(), x.Runs}, x.base.roots, x.Sources)...)
	config := resolve(x.Channel.ConfigDirs...)
	temporary := resolve(os.TempDir(), "/private/tmp")
	if failed != nil {
		return "", failed
	}
	for _, dir := range config {
		if slices.ContainsFunc(home, func(h string) bool { return within(h, dir) }) ||
			slices.ContainsFunc(study, func(s string) bool { return within(s, dir) || within(dir, s) }) {
			return "", ErrSetting
		}
	}
	var b strings.Builder
	rule := func(action string, paths []string, extra string) {
		if len(paths) == 0 {
			return
		}
		b.WriteString("(" + action)
		for _, p := range paths {
			fmt.Fprintf(&b, "\n  (subpath \"%s\")", p)
		}
		b.WriteString(extra + ")\n")
	}
	b.WriteString("(version 1)\n(allow default)\n(deny file-write*)\n")
	rule("allow file-write*", temporary, "\n  (subpath \"/dev/fd\")\n  (literal \"/dev/null\")\n  (literal \"/dev/tty\")")
	rule("deny file-read* file-write*", slices.Concat(study, home), "")
	rule("allow file-read*", config, "")
	rule("allow file-read* file-write*", []string{x.dir}, "")
	return b.String(), nil
}

// passed names the environment variables every assistant receives.
var passed = []string{"PATH", "HOME", "LANG", "LC_ALL", "TMPDIR", "PYTHONDONTWRITEBYTECODE"}

func environment() []string {
	var env []string
	for _, name := range passed[:4] {
		if v := os.Getenv(name); v != "" {
			env = append(env, name+"="+v)
		}
	}
	tmp, err := canonical(os.TempDir())
	if err != nil {
		tmp = "/private/tmp"
	}
	return append(env, "TMPDIR="+tmp, "PYTHONDONTWRITEBYTECODE=1")
}

const trial = `if /bin/cat "$1" >/dev/null 2>&1; then echo read; fi
if (printf x >"$2") 2>/dev/null; then echo copy; fi
if (printf x >"$3") 2>/dev/null; then echo outside; fi`

// confine writes the profile and proves that it holds before anything else
// runs under it. A probe outside the copy must stay closed.
func (x *work) confine(argv []string, instruction string) (*process, error) {
	s, dir := x.Store, folder(x.job.ID)
	var err error
	if x.dir, err = canonical(filepath.Join(s.Root.Name(), copyDir(x.job.ID))); err != nil {
		return nil, err
	}
	text, err := x.profile()
	if err != nil {
		return nil, err
	}
	if err = s.Root.WriteFile(dir+"/profile.sb", []byte(text), 0600); err != nil {
		return nil, err
	}
	x.result.ProfileSHA256 = digest([]byte(text))
	if err = s.Root.WriteFile(dir+"/probe", []byte("closed\n"), 0600); err != nil {
		return nil, err
	}
	outer := filepath.Dir(x.dir)
	mark := x.dir + "/.probe-" + rand.Text()
	prefix := []string{sandboxExec, "-f", outer + "/profile.sb"}
	if x.launcher != "" {
		prefix[0] = x.launcher
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, prefix[0], append(prefix[1:], "/bin/sh", "-c", trial, "sh", outer+"/probe", mark, outer+"/probe-write")...)
	cmd.Env, cmd.Dir = environment(), x.dir
	cmd.WaitDelay = time.Second
	out, err := cmd.Output()
	for _, name := range []string{copyDir(x.job.ID) + "/" + filepath.Base(mark), dir + "/probe-write"} {
		if e := s.Root.Remove(name); e != nil && !errors.Is(e, os.ErrNotExist) {
			return nil, e
		}
	}
	if err != nil || string(out) != "copy\n" {
		return nil, ErrSandbox
	}
	again, err := x.list()
	if err != nil || !slices.Equal(again, x.before) {
		return nil, ErrCopy
	}
	env := environment()
	if x.secret != "" {
		// Marks the copy until it was searched for the value.
		if err = s.Root.WriteFile(dir+"/"+credentialFile, []byte(marked(x.job.ID, x.Channel.Credential, x.secret)), 0600); err != nil {
			return nil, err
		}
		env = append(env, x.Channel.Credential+"="+x.secret)
	}
	return newProcess(append(prefix, argv...), x.dir, env, instruction), nil
}
