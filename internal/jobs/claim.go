package jobs

import (
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"strconv"
	"strings"
)

// A preview owns its request before Begin. Keep a reverse lookup so every
// writer can check known requests directly, including during a sweep.
type PreviewClaim struct {
	Request  string          `json:"request_id"`
	Proposal string          `json:"proposal"`
	Content  string          `json:"content_sha256"`
	Owner    json.RawMessage `json:"owner"`
	Version  int             `json:"version"`
}

func (s *Store) PreviewClaim(request string) (*PreviewClaim, error) {
	if !safe.MatchString(request) {
		return nil, ErrConflict
	}
	var claim PreviewClaim
	e := s.load("preview-claims/"+request+".json", &claim)
	if errors.Is(e, os.ErrNotExist) {
		return s.originalOwner(request)
	}
	if e != nil || claim.Request != request || claim.Version < 1 {
		return nil, ErrConflict
	}
	return &claim, nil
}

// Older dispatchers published owner.json before creating the HTTP index.
// This lookup is read-only even during the unlocked conflict precheck.
func (s *Store) originalOwner(request string) (*PreviewClaim, error) {
	root := s.Root.FS()
	proposals, e := fs.ReadDir(root, "proposals")
	if errors.Is(e, os.ErrNotExist) {
		return nil, nil
	}
	if e != nil {
		return nil, e
	}
	var found *PreviewClaim
	for _, entry := range proposals {
		id := entry.Name()
		if !strings.HasPrefix(id, "prop-") || !entry.IsDir() {
			continue
		}
		dir := "proposals/" + id + "/http-previews"
		versions, e := fs.ReadDir(root, dir)
		if errors.Is(e, os.ErrNotExist) {
			continue
		}
		if e != nil {
			return nil, e
		}
		for _, v := range versions {
			n, e := strconv.Atoi(v.Name())
			if e != nil || n < 1 || !v.IsDir() {
				continue
			}
			data, e := s.Root.ReadFile(dir + "/" + v.Name() + "/owner.json")
			var owner map[string]string
			if e != nil || json.Unmarshal(data, &owner) != nil {
				return nil, ErrConflict
			}
			key := owner["request_id"]
			if owner["sweep"] != "" {
				key = "preview-" + sum(raw(owner))[:32]
			}
			if key != request {
				continue
			}
			var p struct {
				Content string `json:"content_sha256"`
			}
			if found != nil || owner["proposal"] != id || s.load("proposals/"+id+"/proposal.json", &p) != nil || p.Content == "" {
				return nil, ErrConflict
			}
			found = &PreviewClaim{request, id, p.Content, data, n}
		}
	}
	return found, nil
}

func (s *Store) ClaimPreview(request, proposal, content string, owner json.RawMessage, n int) error {
	next := PreviewClaim{request, proposal, content, owner, n}
	old, e := s.PreviewClaim(request)
	if e != nil || old != nil && string(raw(old)) != string(raw(next)) {
		return ErrConflict
	}
	name := "preview-claims/" + request + ".json"
	if _, err := s.Root.Lstat(name); err == nil {
		return nil
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return s.write(name, next, false)
}

// A blank proposal denotes a non-preview operation. Only a matching
// preview can continue a partially published allocation.
func (s *Store) CheckPreviewClaim(request, proposal, content string) error {
	if _, err := s.Root.Lstat(conflictDir + ID(request) + ".json"); !errors.Is(err, os.ErrNotExist) {
		return ErrConflict
	}
	c, e := s.PreviewClaim(request)
	if e != nil || c != nil && (proposal == "" || c.Proposal != proposal || c.Content != content) {
		return ErrConflict
	}
	if proposal == "" {
		if _, e := s.Root.Stat("http-requests/preview/" + request + ".json"); !errors.Is(e, os.ErrNotExist) {
			return ErrConflict
		}
	} else {
		var b Binding
		if e := s.load("requests/"+request+".json", &b); e == nil {
			if b.RequestID != request || b.Kind != "preview" || s.PreviewIdentity != nil && !s.PreviewIdentity(b) || b.Proposal != proposal || b.ContentSHA256 != content {
				return ErrConflict
			}
		} else if !errors.Is(e, os.ErrNotExist) {
			return ErrConflict
		}
	}
	return nil
}
