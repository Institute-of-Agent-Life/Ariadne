package jobs

import (
	"encoding/json"
	"errors"
	"os"
)

// A preview owns its request before Begin. Keep a reverse lookup so every
// writer can check it without walking all proposals during a sweep.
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
		return nil, nil
	}
	if e != nil || claim.Request != request || claim.Version < 1 {
		return nil, ErrConflict
	}
	return &claim, nil
}

func (s *Store) ClaimPreview(request, proposal, content string, owner json.RawMessage, n int) error {
	if old, e := s.PreviewClaim(request); e != nil || old != nil {
		return ErrConflict
	}
	return s.write("preview-claims/"+request+".json", PreviewClaim{request, proposal, content, owner, n}, false)
}

// A blank proposal denotes a non-preview operation. Only a matching
// preview can continue a partially published allocation.
func (s *Store) CheckPreviewClaim(request, proposal, content string) error {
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
			if b.RequestID != request || b.Kind != "preview" || b.Proposal != proposal || b.ContentSHA256 != content {
				return ErrConflict
			}
		} else if !errors.Is(e, os.ErrNotExist) {
			return ErrConflict
		}
	}
	return nil
}
