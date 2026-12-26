package library

import (
	"path/filepath"
	"slices"
	"strings"
	"unicode"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/refs"
)

// Question keeps five parts that may all be missing at first.
type Question struct {
	Subject            *string `json:"subject"`
	Comparison         *string `json:"comparison"`
	ExpectedDifference *string `json:"expected_difference"`
	TimeOrder          *string `json:"time_order"`
	MissingEvidence    *string `json:"missing_evidence"`
}

// Observed is what somebody saw. Falsifiers are observations that would speak
// against the first explanation.
type Observed struct {
	Scene       string   `json:"scene"`
	Observation string   `json:"observation"`
	Falsifiers  []string `json:"falsifiers"`
}

const (
	Note     = "note"
	Complete = "complete"
)

type Phenomenon struct {
	Observed
	State string `json:"state"`
}

type Reading struct {
	Ref refs.Ref `json:"ref"`
}

type Named struct {
	Name   string `json:"name"`
	Bytes  int64  `json:"bytes"`
	SHA256 string `json:"sha256"`
}

// DataFile is registered by name and digest only. Nothing has read it yet.
type DataFile struct {
	Named
	Status string `json:"status"`
}

// Wording is another way to put the question. It stands beside the original.
type Wording struct {
	Text string `json:"text"`
	Origin
}

// Start is where a study begins. Its first version is the root of the study.
type Start struct {
	Kind       string      `json:"kind"`
	Original   string      `json:"original"`
	Question   *Question   `json:"question"`
	Phenomenon *Phenomenon `json:"phenomenon"`
	Literature []Reading   `json:"literature"`
	Data       []DataFile  `json:"data"`
	Wordings   []Wording   `json:"wordings"`
}

// StartRequest writes the start of a study. One sentence is enough.
type StartRequest struct {
	RequestID   string    `json:"request_id"`
	BaseVersion int       `json:"base_version"`
	Kind        string    `json:"kind"`
	Original    string    `json:"original"`
	Question    *Question `json:"question"`
	Phenomenon  *Observed `json:"phenomenon"`
	Literature  []Reading `json:"literature"`
	Data        []Named   `json:"data"`
}

func (s *Store) SaveStart(study refs.Study, by refs.Actor, q StartRequest) (refs.Object, error) {
	h := Head{q.RequestID, refs.Sole, q.BaseVersion}
	return s.put(study, by, h, "start", q, func(r *Reader) (any, error) { return r.start(q) })
}

func (r *Reader) start(q StartRequest) (Start, error) {
	x := Start{Kind: q.Kind, Original: q.Original, Question: q.Question, Literature: q.Literature, Wordings: []Wording{}}
	if q.BaseVersion > 0 {
		o, err := r.base("start", Head{ID: refs.Sole, BaseVersion: q.BaseVersion})
		if err != nil {
			return x, err
		}
		old, err := read[Start](o.Content)
		if err != nil {
			return x, err
		}
		if old.Original != x.Original || old.Kind != x.Kind {
			return x, refuse("original_changed")
		}
		x.Wordings = old.Wordings
	}
	if p := q.Phenomenon; p != nil || q.Kind == "phenomenon" {
		x.Phenomenon = &Phenomenon{State: Note}
		if p != nil {
			x.Phenomenon.Observed = *p
		}
		if q.Kind == "phenomenon" && blank(x.Phenomenon.Observation) {
			x.Phenomenon.Observation = q.Original
		}
		x.Phenomenon.settle()
	}
	for _, f := range q.Data {
		if err := f.check(); err != nil {
			return x, err
		}
		x.Data = append(x.Data, DataFile{f, "not_parsed"})
	}
	for _, l := range q.Literature {
		if !one(l.Ref.Kind, "source", "passage") {
			return x, invalid("literature")
		}
		if _, err := r.Resolve(l.Ref); err != nil {
			return x, err
		}
	}
	ok := false
	switch q.Kind {
	case "question", "phenomenon":
		ok = !blank(q.Original)
	case "literature":
		ok = len(x.Literature) > 0
	case "data":
		ok = len(x.Data) > 0
	default:
		return x, invalid("kind")
	}
	if !ok {
		return x, invalid(map[bool]string{true: "original", false: q.Kind}[one(q.Kind, "question", "phenomenon")])
	}
	return x, nil
}

// settle calls a phenomenon complete once somebody saw something that could turn
// out to be wrong. A question is no observation.
func (p *Phenomenon) settle() {
	p.Falsifiers = slices.DeleteFunc(append([]string{}, p.Falsifiers...), blank)
	if p.explainable() {
		p.State = Complete
	}
}

// explainable says whether everything is there that an explanation needs. What
// was stored as complete has to have it as well.
func (p Observed) explainable() bool {
	return !blank(p.Scene) && !blank(p.Observation) && slices.ContainsFunc(p.Falsifiers, func(s string) bool { return !blank(s) })
}

func (f Named) check() error {
	if !filepath.IsLocal(f.Name) || strings.ContainsFunc(f.Name, unicode.IsControl) || f.Bytes < 0 || !digest(f.SHA256) {
		return invalid("data")
	}
	return nil
}

func digest(s string) bool {
	return len(s) == 64 && !strings.ContainsFunc(s, func(r rune) bool { return !strings.ContainsRune("0123456789abcdef", r) })
}

type FilesRequest struct {
	RequestID   string  `json:"request_id"`
	BaseVersion int     `json:"base_version"`
	Files       []Named `json:"files"`
}

// AddFiles registers the files of a folder that the researcher pointed at. A
// study that has no start yet begins with them.
func (s *Store) AddFiles(study refs.Study, by refs.Actor, q FilesRequest) (refs.Object, error) {
	h := Head{q.RequestID, refs.Sole, q.BaseVersion}
	return s.put(study, by, h, "start", q, func(r *Reader) (any, error) {
		x := Start{Kind: "data", Wordings: []Wording{}}
		if q.BaseVersion > 0 {
			o, err := r.base("start", Head{ID: refs.Sole, BaseVersion: q.BaseVersion})
			if err != nil {
				return nil, err
			}
			if x, err = read[Start](o.Content); err != nil {
				return nil, err
			}
		}
		if len(q.Files) == 0 {
			return nil, invalid("files")
		}
		for _, f := range q.Files {
			if err := f.check(); err != nil {
				return nil, err
			}
			x.Data = slices.DeleteFunc(x.Data, func(old DataFile) bool { return old.Name == f.Name })
			x.Data = append(x.Data, DataFile{f, "not_parsed"})
		}
		return x, nil
	})
}

// Listed is one study in the list of studies.
type Listed struct {
	Study   refs.Study `json:"study"`
	Start   refs.Ref   `json:"start"` // the root, which is the first version
	Text    string     `json:"text"`
	HasRuns bool       `json:"has_runs"`
}

// Unlisted is a study that has a start which cannot be listed, and why.
type Unlisted struct {
	Study refs.Study
	Err   error
}

// Starts lists every study that has a start, whether or not anything ran. What is
// wrong with one of them does not hide the others.
func (s *Store) Starts() ([]Listed, []Unlisted, error) {
	studies, err := s.Journal.Studies("start")
	if err != nil {
		return nil, nil, err
	}
	out, left := []Listed{}, []Unlisted{}
	for _, study := range studies {
		if l, err := s.listed(study); err != nil {
			left = append(left, Unlisted{study, err})
		} else {
			out = append(out, l)
		}
	}
	return out, left, nil
}

func (s *Store) listed(study refs.Study) (Listed, error) {
	l := Listed{Study: study}
	err := s.Read(study, func(r *Reader) error {
		o, err := r.Version("start", refs.Sole, 1)
		if err != nil {
			return err
		}
		l.Start = o.Ref
		if err = Whole(o); err != nil {
			return err
		}
		x, err := read[Start](o.Content)
		if err != nil {
			return err
		}
		l.Text, err = r.title(x)
		return err
	})
	if err == nil && s.HasRuns != nil {
		l.HasRuns, err = s.HasRuns(study)
	}
	return l, err
}

func (r *Reader) title(x Start) (string, error) {
	switch {
	case x.Original != "":
		return x.Original, nil
	case len(x.Data) > 0:
		return x.Data[0].Name, nil
	case len(x.Literature) == 0:
		return "", refs.ErrDamaged // no start is saved with nothing in it
	}
	ref := x.Literature[0].Ref
	if ref.Kind == "passage" {
		p, err := r.Passage(ref)
		return p.Quote, err
	}
	s, err := r.Source(ref)
	return s.Title, err
}

// Idea keeps the words of the researcher next to the version they are about.
// Its kind only says where the researcher wants to take it: nothing starts from
// an idea by itself.
type Idea struct {
	Text   string   `json:"text"`
	Anchor refs.Ref `json:"anchor"`
	Node   string   `json:"node"`
	Kind   string   `json:"kind"`
}

type IdeaRequest struct {
	Head
	Idea
}

func (s *Store) SaveIdea(study refs.Study, by refs.Actor, q IdeaRequest) (refs.Object, error) {
	if q.Kind == "" {
		q.Kind = "unspecified"
	}
	if !one(q.Kind, "unspecified", "note", "ask", "propose", "run") {
		return refs.Object{}, invalid("kind")
	}
	if blank(q.Text) {
		return refs.Object{}, invalid("text")
	}
	// An idea may be about a model, which has its own lock.
	r, err := s.write(study, by, q.RequestID, "idea", q, func(r *Reader, tx *refs.Tx) error {
		if _, err := r.Resolve(q.Anchor); err != nil {
			return err
		}
		if q.BaseVersion > 0 {
			o, err := r.base("idea", q.Head)
			if err != nil {
				return err
			}
			old, err := read[Idea](o.Content)
			if err != nil {
				return err
			}
			if old.Text != q.Text || old.Anchor != q.Anchor {
				return refuse("original_changed")
			}
		}
		return r.put(tx, "idea", q.name("idea"), q.BaseVersion, q.Idea)
	}, refs.Models)
	if err != nil {
		return refs.Object{}, err
	}
	return r.Outputs[0], nil
}
