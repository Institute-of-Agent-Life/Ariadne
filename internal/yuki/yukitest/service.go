package yukitest

import (
	"encoding/json"
	"io"
	"net/http"
	"reflect"
	"strings"
	"sync"
	"testing"
)

// Accepted is a submission that the service recorded.
type Accepted struct {
	Operation, Target string
	Submission
}

// View is the answer to a query of the original request. Zero fields take the
// values of a request that ended with a reply.
type View struct {
	Turn, Outcome, Disposition string
	Works                      []map[string]any
	Adopted                    map[string]any
}

// Service keeps submissions by request id, as the real one does.
type Service struct {
	*Server
	mu       sync.Mutex
	accepted map[string]Accepted
	repeats  int
	// View answers a query. Edit may then change any field of that answer.
	View func(id string) View
	Edit func(answer map[string]any)
	// Handle may take a request over. It returns false to decline.
	Handle func(w http.ResponseWriter, r *http.Request, body []byte) bool
	// Taken runs after a submission is recorded and before it is answered.
	Taken func(w http.ResponseWriter) bool
}

func Root(id, state string, revision int, active bool) map[string]any {
	return map[string]any{"work_id": id, "state": state, "revision": revision, "reason": nil, "active": active}
}

func Serve(t testing.TB, token, entry string) *Service {
	t.Helper()
	s := &Service{accepted: map[string]Accepted{}, View: func(string) View { return View{} }}
	s.Server = listen(t, token, entry, s.serve)
	return s
}

// Accepted returns the recorded submissions and the number of repeats.
func (s *Service) Accepted() ([]Accepted, int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var out []Accepted
	for _, a := range s.accepted {
		out = append(out, a)
	}
	return out, s.repeats
}

func (s *Service) serve(w http.ResponseWriter, r *http.Request) {
	body, _ := io.ReadAll(r.Body)
	if s.Handle != nil && s.Handle(w, r, body) {
		return
	}
	path := r.URL.Path
	switch {
	case r.Method == "GET" && path == "/client/v1/me":
		Reply(w, 200, map[string]any{"person_id": "person-1", "request_person_id": "requester-1", "binding_id": s.entry, "conversation_id": "chat-1", "added_later": true})
	case r.Method == "POST" && path == "/client/v1/messages":
		s.submit(w, body, Accepted{Operation: "message"})
	case r.Method == "POST" && strings.HasPrefix(path, "/client/v1/works/") && strings.HasSuffix(path, "/inputs"):
		s.submit(w, body, Accepted{Operation: "work_input", Target: strings.TrimSuffix(strings.TrimPrefix(path, "/client/v1/works/"), "/inputs")})
	case r.Method == "GET" && strings.HasPrefix(path, "/client/v1/requests/"):
		s.query(w, strings.TrimPrefix(path, "/client/v1/requests/"))
	default:
		s.t.Errorf("unlisted request: %s %s", r.Method, path)
		Reply(w, 404, map[string]any{"error": "not_found"})
	}
}
func (s *Service) submit(w http.ResponseWriter, body []byte, a Accepted) {
	if json.Unmarshal(body, &a.Submission) != nil || a.RequestID == "" {
		Reply(w, 400, map[string]any{"error": "invalid"})
		return
	}
	s.mu.Lock()
	old, seen := s.accepted[a.RequestID]
	conflict := seen && !reflect.DeepEqual(old, a)
	if seen {
		s.repeats++
	} else {
		s.accepted[a.RequestID] = a
	}
	s.mu.Unlock()
	if conflict {
		Reply(w, 409, map[string]any{"error": "request_conflict"})
		return
	}
	if s.Taken != nil && s.Taken(w) {
		return
	}
	Reply(w, 200, map[string]any{"event_id": "event-1", "conversation_id": "chat-1", "replay": seen})
}
func (s *Service) query(w http.ResponseWriter, id string) {
	s.mu.Lock()
	a, ok := s.accepted[id]
	s.mu.Unlock()
	if !ok {
		Reply(w, 404, map[string]any{"error": "not_found"})
		return
	}
	v := s.View(id)
	if v.Turn == "" {
		v.Turn, v.Outcome = "ended", "reply"
	}
	if v.Disposition == "" {
		v.Disposition = "open"
	}
	answer := map[string]any{"operation": a.Operation, "target": nil, "agent_target": a.AgentTarget, "payload_hash": Hash(a.Operation, a.Target, a.Text, a.Attachments),
		"turn": map[string]any{"state": v.Turn, "outcome": nil}, "works": append([]map[string]any{}, v.Works...), "input_disposition": v.Disposition, "adopted_work": nil}
	if a.Target != "" {
		answer["target"] = a.Target
	}
	if v.Outcome != "" {
		answer["turn"].(map[string]any)["outcome"] = v.Outcome
	}
	if v.Adopted != nil {
		answer["adopted_work"] = v.Adopted
	}
	if s.Edit != nil {
		s.Edit(answer)
	}
	Reply(w, 200, answer)
}
