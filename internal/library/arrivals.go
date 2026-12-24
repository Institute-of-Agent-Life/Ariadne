package library

import (
	"bytes"
	"crypto/rand"
	"encoding/json"
	"errors"
	"io"
	"os"
	"slices"
	"syscall"

	fs "github.com/Institute-of-Agent-Life/Ariadne/internal/session/versionfs"
)

// A scripted provider writes down which requests reached it, before it answers
// them. The log only grows: its first line has a name that no other log ever had,
// and each other line one request. The seal says how long the log was and what it
// said, so nobody takes a shorter or a changed one for the whole.
const (
	ArrivalsFile = "arrivals.jsonl"
	SealFile     = "arrivals.seal.json"
	arrivalsLock = "arrivals.lock"
)

type arrivalsHead struct {
	Records string `json:"records"`
}
type arrival struct {
	Token string `json:"token"`
}
type arrivalsSeal struct {
	Size   int    `json:"size"`
	SHA256 string `json:"sha256"`
}

// lockArrivals is held from taking a request until its reply is stored, and while
// somebody asks for one.
func lockArrivals(r *os.Root) (release func(), err error) {
	f, err := fs.Lock(r, arrivalsLock)
	if err != nil {
		return nil, err
	}
	return func() { syscall.Flock(int(f.Fd()), syscall.LOCK_UN); f.Close() }, nil
}

// BeginArrivals gives a folder without a log a new one. A log that lost its seal
// stays as it is, and tells nothing.
func BeginArrivals(r *os.Root) error {
	release, err := lockArrivals(r)
	if err != nil {
		return err
	}
	defer release()
	if _, err = r.Lstat(ArrivalsFile); !errors.Is(err, os.ErrNotExist) {
		return err
	}
	head, err := line(arrivalsHead{rand.Text()})
	if err != nil {
		return err
	}
	// The seal comes first: a log without one counts as damaged.
	if err = sealArrivals(r, head); err != nil {
		return err
	}
	return replaceFile(r, ArrivalsFile, head)
}

// arrivalsName is the name of the log. It never changes, so this needs no lock.
func arrivalsName(r *os.Root) string {
	log, err := readFile(r, ArrivalsFile)
	first, _, whole := bytes.Cut(log, []byte("\n"))
	var head arrivalsHead
	if err != nil || !whole || fs.Decode(first, &head) != nil {
		return ""
	}
	return head.Records
}

// readArrivals returns the log and the requests in it, if nothing is missing. The
// last request may have come without being sealed, if the process ended there.
func readArrivals(r *os.Root) (log []byte, tokens []string, err error) {
	log, err = readFile(r, ArrivalsFile)
	if err != nil {
		return nil, nil, err
	}
	var s arrivalsSeal
	if err = fs.Read(r, SealFile, &s); err != nil {
		return nil, nil, err
	}
	if s.Size <= 0 || s.Size > len(log) || fs.Hash(log[:s.Size]) != s.SHA256 || log[len(log)-1] != '\n' {
		return nil, nil, fs.Damaged
	}
	lines := bytes.Split(log[:len(log)-1], []byte("\n"))
	for _, x := range lines[1:] {
		var a arrival
		if fs.Decode(x, &a) != nil || a.Token == "" || slices.Contains(tokens, a.Token) {
			return nil, nil, fs.Damaged
		}
		tokens = append(tokens, a.Token)
	}
	return log, tokens, nil
}

// arrive writes a request down. The caller holds the lock.
func arrive(r *os.Root, token string) error {
	log, tokens, err := readArrivals(r)
	if err != nil {
		return err
	}
	if slices.Contains(tokens, token) {
		return errTakenBefore
	}
	added, err := line(arrival{token})
	if err != nil {
		return err
	}
	f, err := fs.File(r, ArrivalsFile, os.O_WRONLY|os.O_APPEND)
	if err != nil {
		return err
	}
	_, err = f.Write(added)
	if err = errors.Join(err, f.Sync(), f.Close()); err != nil {
		return err
	}
	return sealArrivals(r, append(log, added...))
}

func sealArrivals(r *os.Root, log []byte) error {
	raw, err := json.Marshal(arrivalsSeal{len(log), fs.Hash(log)})
	if err != nil {
		return err
	}
	return replaceFile(r, SealFile, raw)
}

func line(v any) ([]byte, error) {
	raw, err := json.Marshal(v)
	return append(raw, '\n'), err
}

func readFile(r *os.Root, name string) ([]byte, error) {
	f, err := fs.File(r, name, os.O_RDONLY)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	return io.ReadAll(f)
}

func replaceFile(r *os.Root, name string, data []byte) error {
	tmp := ".tmp-" + name
	f, err := fs.File(r, tmp, os.O_CREATE|os.O_TRUNC|os.O_WRONLY)
	if err != nil {
		return err
	}
	_, err = f.Write(data)
	if err = errors.Join(err, f.Sync(), f.Close()); err != nil {
		return err
	}
	if err = r.Rename(tmp, name); err != nil {
		return err
	}
	return fs.Sync(r, ".")
}
