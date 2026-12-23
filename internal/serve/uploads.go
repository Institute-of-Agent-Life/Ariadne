package serve

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"slices"
	"strconv"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/library"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/lineage"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/refs"
)

// A request body has to stay small, so an original comes in chunks.
const (
	maxChunk  = 4 << 20
	maxUpload = 128 << 20 // what the library reads at most
	maxChunks = 4096
)

// upload is a file on its way into the library of a study.
type upload struct {
	Study  refs.Study `json:"study"`
	Name   string     `json:"name"`
	Size   int64      `json:"size"`
	SHA256 string     `json:"sha256"`
}

type uploadRequest struct {
	RequestID string `json:"request_id"`
	Name      string `json:"name"`
	Size      int64  `json:"size"`
	SHA256    string `json:"sha256"`
}

type uploadState struct {
	ID       string `json:"upload_id"`
	Received []int  `json:"received"`
	Bytes    int64  `json:"bytes"`
	Size     int64  `json:"size"`
}

// incomplete refuses to finish an upload that lacks something.
type incomplete struct {
	State   uploadState
	Missing []int // a chunk that must exist, because a later one does
}

func (e *incomplete) Error() string {
	return fmt.Sprintf("文件还没有传完：已收 %d / %d 字节", e.State.Bytes, e.State.Size)
}

func (c *visit) startUpload(study refs.Study, q uploadRequest) (any, error) {
	if q.Name == "" || q.Size < 1 || !hashPattern.MatchString(q.SHA256) || !plainID.MatchString(q.RequestID) {
		return nil, lineage.ErrBadRequest
	}
	if q.Size > maxUpload {
		return nil, library.ErrTooLarge
	}
	id := "upload-" + hashed([]byte(study.Dir() + "\n" + q.RequestID))[:32]
	want := upload{study, q.Name, q.Size, q.SHA256}
	c.uploads.Lock()
	defer c.uploads.Unlock()
	if old, e := c.upload(id); e == nil {
		if old != want {
			return nil, refs.ErrConflict
		}
		return c.uploaded(id, old)
	} else if !errors.Is(e, os.ErrNotExist) {
		return nil, e
	}
	raw, e := json.Marshal(want)
	if e != nil {
		return nil, e
	}
	if e = c.work.MkdirAll(uploadDir(id), 0700); e != nil {
		return nil, e
	}
	if e = c.place(id, "upload.json", raw); e != nil {
		return nil, e
	}
	return c.uploaded(id, want)
}

func uploadDir(id string) string { return "library-uploads/" + id }

// place replaces a file as a whole. It need not survive a crash: an upload is
// checked against its digest at the end.
func (d *desk) place(id, name string, data []byte) error {
	file := uploadDir(id) + "/" + name
	if e := d.work.WriteFile(file+".tmp", data, 0600); e != nil {
		return e
	}
	return d.work.Rename(file+".tmp", file)
}

func (d *desk) upload(id string) (u upload, e error) {
	raw, e := d.work.ReadFile(uploadDir(id) + "/upload.json")
	if e == nil && json.Unmarshal(raw, &u) != nil {
		e = refs.ErrDamaged
	}
	return u, e
}

func (d *desk) uploaded(id string, u upload) (uploadState, error) {
	s := uploadState{ID: id, Received: []int{}, Size: u.Size}
	names, e := entriesOf(d.work, uploadDir(id))
	for _, name := range names {
		n, bad := strconv.Atoi(name)
		if bad != nil {
			continue
		}
		info, e := d.work.Stat(uploadDir(id) + "/" + name)
		if e != nil {
			return s, e
		}
		s.Received, s.Bytes = append(s.Received, n), s.Bytes+info.Size()
	}
	slices.Sort(s.Received)
	return s, e
}

// addChunk takes the chunks in any order. The same chunk may come again.
func (c *visit) addChunk() (any, error) {
	var q struct {
		Index *int   `json:"index"`
		Data  []byte `json:"data"`
	}
	if e := refs.Parse(c.body, &q); e != nil {
		return nil, e
	}
	if q.Index == nil || *q.Index < 0 || *q.Index >= maxChunks || len(q.Data) == 0 || len(q.Data) > maxChunk {
		return nil, lineage.ErrBadRequest
	}
	c.uploads.Lock()
	defer c.uploads.Unlock()
	u, e := c.upload(c.id)
	if e != nil {
		return nil, e
	}
	s, e := c.uploaded(c.id, u)
	if e != nil {
		return nil, e
	}
	name := strconv.Itoa(*q.Index)
	if slices.Contains(s.Received, *q.Index) {
		old, e := c.work.ReadFile(uploadDir(c.id) + "/" + name)
		if e == nil && hashed(old) != hashed(q.Data) {
			e = refs.ErrConflict
		}
		return s, e
	}
	if s.Bytes+int64(len(q.Data)) > u.Size {
		return nil, lineage.ErrBadRequest
	}
	if e = c.place(c.id, name, q.Data); e != nil {
		return nil, e
	}
	return c.uploaded(c.id, u)
}

// finishUpload puts the chunks together. If they are not the file that was
// announced, they are dropped, and all of them can be sent again.
func (c *visit) finishUpload() (any, error) {
	if len(c.body) > 0 {
		if e := refs.Parse(c.body, &nothing{}); e != nil {
			return nil, e
		}
	}
	c.uploads.Lock()
	defer c.uploads.Unlock()
	u, e := c.upload(c.id)
	if e != nil {
		return nil, e
	}
	s, e := c.uploaded(c.id, u)
	if e != nil {
		return nil, e
	}
	done := map[string]any{"sha256": u.SHA256, "name": u.Name}
	if _, e = c.bench.Journal.Kept(u.Study, "files/"+u.SHA256); !errors.Is(e, refs.ErrNotFound) {
		if e != nil {
			return nil, e
		}
		return done, c.drop(s)
	}
	missing := []int{}
	if n := len(s.Received); n > 0 {
		for i := range s.Received[n-1] {
			if !slices.Contains(s.Received, i) {
				missing = append(missing, i)
			}
		}
	}
	if s.Bytes < u.Size || len(missing) > 0 {
		return nil, &incomplete{s, missing}
	}
	data := make([]byte, 0, u.Size)
	for _, i := range s.Received {
		part, e := c.work.ReadFile(uploadDir(c.id) + "/" + strconv.Itoa(i))
		if e != nil {
			return nil, e
		}
		data = append(data, part...)
	}
	if hashed(data) != u.SHA256 {
		return nil, errors.Join(refs.ErrDigest, c.drop(s))
	}
	if _, e = c.bench.Library.AddFile(u.Study, refs.Researcher(), data); e != nil {
		return nil, e
	}
	return done, c.drop(s)
}

func (d *desk) drop(s uploadState) (e error) {
	for _, i := range s.Received {
		e = errors.Join(e, d.work.Remove(uploadDir(s.ID)+"/"+strconv.Itoa(i)))
	}
	return e
}
