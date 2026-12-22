package rawdata

import (
	"encoding/json"
	"fmt"
	"maps"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/library"
	"github.com/Institute-of-Agent-Life/Ariadne/internal/refs"
)

type script struct {
	Source  string
	Batches []struct {
		ID, File, Mode           string
		Extra                    []string
		Collected_At, Arrived_At time.Time
		Expected_Pages           int
		Received_Pages, Failures []int
		Truncated                bool
	}
	Schemas []struct {
		ID, Quantity  string
		Missing_Codes map[string]Missing
	}
	Frozen struct {
		Batches []string
		Files   map[string]string
		Schema  int
		As_Of   time.Time
	}
	Product []struct{ Name, Platform_ID, Developer string }
}

func readExample(t testing.TB, name string, out any) {
	t.Helper()
	b, err := os.ReadFile(examples + name)
	must(t, err)
	must(t, json.Unmarshal(b, out))
}

func (s script) reading(schema int) Reading {
	x := s.Schemas[schema-1]
	return Reading{Roles: Roles{ID: "id", Text: "text", EventAt: "date"}, Columns: map[string]Field{
		"id": {Type: x.ID}, "text": {Type: "text"}, "date": {Type: "date", Format: "YYYY-MM-DD", TZ: "UTC"},
		"quantity": {Type: x.Quantity, MissingCodes: x.Missing_Codes}}}
}

// scripted imports all batches of the example, each at the time it arrived.
func scripted(t testing.TB) (*lab, script) {
	t.Helper()
	var s script
	readExample(t, "raw.json", &s)
	l := fresh(t)
	var before *refs.Ref
	for _, b := range s.Batches {
		q := ImportRequest{Origin: Origin{Source: s.Source, CollectedAt: b.Collected_At, Mode: b.Mode, Previous: before,
			Window: Period{day("2025-01-01"), b.Collected_At, "UTC"}},
			Targets: []Target{{ExpectedPages: &b.Expected_Pages, ReceivedPages: b.Received_Pages, Truncated: b.Truncated}}}
		for _, p := range b.Failures {
			q.Targets[0].Failures = append(q.Targets[0].Failures, Page{p, "超时"})
		}
		files := []Upload{example(t, b.File)}
		for _, name := range b.Extra {
			files = append(files, example(t, name))
		}
		l.clock = b.Arrived_At
		l.confirm(b.ID, l.load(q, files...), s.reading(1))
		before = new(l.batch[b.ID])
	}
	l.clock = day("2025-12-31")
	return l, s
}

func short(records []string) []string {
	out := []string{}
	for _, r := range records {
		out = append(out, strings.TrimPrefix(r, "store:"))
	}
	return out
}

// TestExample compares every answer about raw data with the independent ones.
func TestExample(t *testing.T) {
	t.Parallel()
	var want struct {
		Raw struct {
			Identifiers, Ambiguous, Missing []string
			Coverage                        map[string]string
			Partial                         struct{ Deleted, Not_Seen []string }
			Segments                        int
			Counts                          []int
			Same_Content                    bool
			Temporary_Count                 int
			Replay_Equal                    bool
			Old_Share, New_Share            string
			Old_Missing, New_Missing        map[string]*Missing
			Month_Added, Alignment          []string
			Latest_Added                    []string
		}
	}
	readExample(t, "expected.json", &want)
	l, s := scripted(t)
	may, june := l.batch["may"], l.batch["june"]
	l.read(func(r *Reader) error {
		keys, unsure, codes := []string{}, []string{}, map[string]int{}
		must(t, r.Findings(may.ID, func(f Finding) error {
			if f.Kind == Unmergeable && f.Column == "id" {
				keys = append(keys, f.Text)
			}
			if f.Kind == AmbiguousDate {
				must(t, r.Captures(may, func(_ refs.Ref, c Capture) error {
					if c.File == f.File && c.Line == f.Line {
						unsure = append(unsure, c.Values["id"])
					}
					return nil
				}))
			}
			return nil
		}))
		p, err := r.Parse(may.ID)
		must(t, err)
		for _, c := range p.Files[0].Columns {
			maps.Copy(codes, c.MissingCodes)
		}
		equal(t, keys, want.Raw.Identifiers)
		equal(t, unsure, want.Raw.Ambiguous)
		equal(t, sorted(codes), want.Raw.Missing)

		cover := map[string]string{}
		for name, ref := range l.batch {
			c, err := r.Coverage(ref.ID)
			must(t, err)
			cover[name] = c[0].Status
		}
		equal(t, cover, want.Raw.Coverage)

		d, err := r.Diff(june)
		must(t, err)
		equal(t, len(d.Deleted), len(want.Raw.Partial.Deleted))
		equal(t, short(d.NotSeen), want.Raw.Partial.Not_Seen)

		track, err := r.Track("store:001", []refs.Ref{may, june, l.batch["edit"]}, day("2025-12-31"))
		must(t, err)
		equal(t, []int{track.Counts.Captures, track.Counts.Versions, track.Counts.Latest}, want.Raw.Counts)
		pairs, err := Align(track.Versions[0].Text, track.Versions[1].Text)
		must(t, err)
		kinds := []string{}
		for _, p := range pairs {
			kinds = append(kinds, p.Kind)
		}
		equal(t, kinds, want.Raw.Alignment)

		twins, err := r.twins(june.ID)
		must(t, err)
		equal(t, slices.Contains(twins, Twin{"june.csv", may.ID}), want.Raw.Same_Content)
		temporary := 0
		for name := range l.asOf2(r, "2025-12-31T00:00:00Z", sorted(l.batch)...) {
			if strings.HasPrefix(name, "tmp:") {
				temporary++
			}
		}
		equal(t, temporary, want.Raw.Temporary_Count)
		return nil
	})

	observed := []Segment{}
	for i, p := range s.Product {
		observed = append(observed, Segment{From: day("2025-01-01").AddDate(0, i, 0), To: new(day("2025-01-01").AddDate(0, i+1, 0)), PlatformID: p.Platform_ID, Developer: p.Developer, Name: p.Name})
	}
	product, err := Divide(observed)
	must(t, err)
	equal(t, len(product.Segments), want.Raw.Segments)

	// The measurement of May, and that after the late batch and a new reading.
	type answer struct {
		share   string
		missing map[string]*Missing
	}
	measure := func(ref refs.Ref) answer {
		out, hits, n := answer{missing: map[string]*Missing{}}, 0, 0
		l.read(func(r *Reader) error {
			return r.Records(ref, func(x Record) error {
				if n++; strings.Contains(x.Text, "閃退") {
					hits++
				}
				name := strings.TrimPrefix(x.Record, "store:")
				if out.missing[name] = nil; x.Values["quantity"].Missing != "" {
					out.missing[name] = new(x.Values["quantity"].Missing)
				}
				return nil
			})
		})
		out.share = fmt.Sprintf("%d/%d", hits, n)
		return out
	}
	frozen := l.dataset(l.pick(s.Frozen.As_Of.Format(time.RFC3339), Latest, "exclude", s.Frozen.Batches...))
	before, old := tree(t, l.dir+"/datasets"), measure(frozen)
	for _, name := range []string{"may", "late"} {
		o, err := l.Confirm(study, me, FieldsRequest{RequestID: l.id(), Batch: l.batch[name].ID, BaseVersion: 1, Reading: s.reading(2)})
		must(t, err)
		l.field[name] = o.Fields.Ref
	}
	revised := measure(l.dataset(l.pick("2025-07-01T00:00:00Z", Latest, "exclude", "may", "late")))
	equal(t, old.share, want.Raw.Old_Share)
	equal(t, old.missing, want.Raw.Old_Missing)
	equal(t, revised.share, want.Raw.New_Share)
	equal(t, revised.missing, want.Raw.New_Missing)
	added := slices.DeleteFunc(sorted(revised.missing), func(k string) bool { _, ok := old.missing[k]; return ok })
	equal(t, added, want.Raw.Latest_Added)
	same := measure(frozen).share == old.share
	for name, content := range before {
		same = same && tree(t, l.dir+"/datasets")[name] == content
	}
	equal(t, same, want.Raw.Replay_Equal)

	// The texts of May are those of the archived measurement.
	var archived struct {
		Records map[string]struct{ Text_SHA256 string }
	}
	readExample(t, "history/measurement-v1.json", &archived)
	l.read(func(r *Reader) error {
		return r.Items(frozen, func(x Item) error {
			c, err := r.Capture(x.Capture)
			must(t, err)
			_, text, err := r.Text(c)
			equal(t, text.SHA256, archived.Records[strings.TrimPrefix(x.Record, "store:")].Text_SHA256)
			return err
		})
	})

	// Collections since May brought one more month.
	months := map[string]bool{}
	for name, ref := range l.batch {
		l.read(func(r *Reader) error {
			b, err := r.Batch(ref)
			if m := b.CollectedAt.Format("2006-01"); name != "may" && m != "2025-05" {
				months[m] = true
			}
			return err
		})
	}
	equal(t, sorted(months), want.Raw.Month_Added)
}

func (l *lab) asOf2(r *Reader, t string, batches ...string) map[string]bool {
	out := map[string]bool{}
	items, err := r.Select(l.pick(t, Latest, "include", batches...))
	must(l.t, err)
	for _, x := range items {
		out[x.Record] = true
	}
	return out
}

// TestWindowExample compares joins, windows and thresholds with the example.
func TestWindowExample(t *testing.T) {
	t.Parallel()
	var in struct {
		Left, Right [][]any
		Exchange    [2]int
		Days        []int
		AsOf, Event time.Time
		TZ          string
		Length_Days int
		Partial     string
		Units       map[string][]int
		Merge       []any
		Threshold   struct {
			Op, Count_Basis, Rounding string
			Value, Precision          int
		}
	}
	var want struct {
		Windows struct {
			Swapped   []string
			Expansion int
			Pairs     []string
			Rolling   struct {
				Start      string
				Days       int
				Missing    []int
				Assumption bool
			}
			Calendar, Full struct{ Start, End string }
			Pre, Post      map[string]int
			Dropped        []string
			Eligible       map[string]bool
			Reasons        map[string]*string
		}
	}
	readExample(t, "windows.json", &in)
	readExample(t, "expected.json", &want)
	w := want.Windows

	l := fresh(t)
	csv := func(head string, rows [][]any) string {
		for _, r := range rows {
			head += strings.Join(strings.Fields(strings.Trim(fmt.Sprint(r), "[]")), ",") + "\n"
		}
		return head
	}
	table := func(name, on, content string, columns ...string) {
		reading := Reading{Columns: map[string]Field{}}
		for _, c := range columns {
			reading.Columns[c] = Field{Type: "text"}
		}
		l.confirm(name, l.load(snapshot(on, nil), upload(name+".csv", content)), reading)
		l.meaning(name)
	}
	table("left", "2025-03-01", csv("key,name\n", in.Left), "key", "name")
	table("right", "2025-03-02", csv("key,name,row\n", in.Right), "key", "name", "row")
	i, j := in.Exchange[0], in.Exchange[1]
	swapped := slices.Clone(in.Right)
	swapped[i], swapped[j] = append([]any{in.Right[i][0]}, in.Right[j][1:]...), append([]any{in.Right[j][0]}, in.Right[i][1:]...)
	table("swapped", "2025-03-03", csv("key,name,row\n", swapped), "key", "name", "row")
	spec := func(right string) JoinSpec {
		return JoinSpec{Left: l.side("left", "key"), Right: l.side(right, "key"), Cardinality: OneMany, Unit: "key", Carry: []string{"name"}}
	}
	l.read(func(r *Reader) error {
		got, err := r.PreviewJoin(spec("right"))
		must(t, err)
		equal(t, got.Expansion, w.Expansion)
		pairs := []string{}
		for _, x := range got.Sample {
			pairs = append(pairs, x.Key[0]+":"+x.Right["row"])
		}
		equal(t, pairs, w.Pairs)
		got, err = r.PreviewJoin(spec("swapped"))
		must(t, err)
		keys := []string{}
		for _, m := range got.Mismatches {
			keys = append(keys, m.Key[0])
		}
		slices.Sort(keys)
		equal(t, slices.Compact(keys), w.Swapped)
		return nil
	})

	// One collection for each covered day.
	for _, d := range in.Days {
		q := snapshot("2025-06-01", nil)
		q.Window = Period{time.Date(2025, 5, d, 0, 0, 0, 0, time.UTC), time.Date(2025, 5, d+1, 0, 0, 0, 0, time.UTC), in.TZ}
		name := fmt.Sprint("day-", d)
		l.clock = day("2025-06-01")
		l.confirm(name, l.load(q, upload(name, fmt.Sprintf("id,text,date\n%d,x,2025-05-%d\n", d, d))), comments("id", "text", "date"))
	}
	days := slices.DeleteFunc(sorted(l.batch), func(n string) bool { return !strings.HasPrefix(n, "day-") })
	ds := l.dataset(l.pick("2025-06-01T00:00:00Z", Latest, "exclude", days...))
	kinds := []WindowSpec{{Kind: Rolling, LengthDays: in.Length_Days}, {Kind: CalendarMonth}, {Kind: FullMonthsAfter}}
	q := ObserveRequest{Dataset: ds, Events: map[string]time.Time{"": in.Event}}
	for _, k := range kinds {
		k.TZ, k.Partial, k.AsOf = in.TZ, in.Partial, in.AsOf
		q.Windows = append(q.Windows, l.window(k))
	}
	l.read(func(r *Reader) error {
		got, err := r.Observe(q)
		must(t, err)
		x := got.Windows[0]
		missing := []int{}
		for _, d := range x.Missing {
			missing = append(missing, day(d).Day())
		}
		equal(t, []any{x.Start.Format(time.DateOnly), x.Days, missing, x.Assumption}, []any{w.Rolling.Start, w.Rolling.Days, w.Rolling.Missing, w.Rolling.Assumption})
		equal(t, len(x.Items), 6)
		for i, want := range []struct{ Start, End string }{w.Calendar, w.Full} {
			y := got.Windows[i+1]
			equal(t, []string{y.Start.Format(time.DateOnly), y.End.Format(time.DateOnly)}, []string{want.Start, want.End})
		}
		return nil
	})

	units := map[string][]string{}
	for u, list := range in.Units {
		for _, n := range list {
			units[u] = append(units[u], fmt.Sprintf("%s:%d", u, n))
		}
	}
	merged := []Step{{"merged", map[string][]string{fmt.Sprint(in.Merge[0]): {fmt.Sprintf("%v:%v", in.Merge[0], in.Merge[2])}}}}
	x := in.Threshold
	got, err := Threshold{x.Op, x.Value, x.Count_Basis, x.Precision, x.Rounding}.Apply(units, merged)
	must(t, err)
	dropped := []string{}
	for _, v := range got.Units {
		equal(t, []any{v.Pre, v.Post, v.Eligible}, []any{w.Pre[v.Unit], w.Post[v.Unit], w.Eligible[v.Unit]})
		why := w.Reasons[v.Unit]
		if v.Dropped != (why != nil && *why == "merged") {
			t.Fatal("why did", v.Unit, "fall below the threshold")
		}
		for _, r := range v.Reasons {
			dropped = append(dropped, r.Item)
		}
	}
	equal(t, dropped, w.Dropped)
}

// meaning says what a row of a batch stands for.
func (l *lab) meaning(name string) refs.Ref {
	l.t.Helper()
	o, err := l.SetMeaning(study, me, MeaningRequest{RequestID: l.id(), Batch: l.batch[name], Meaning: Meaning{Unit: "一条记录", GeneratedBy: "采集程序", Population: "写过评论的人"}})
	must(l.t, err)
	l.field["meaning-"+name] = o.Ref
	return o.Ref
}

func (l *lab) side(name string, keys ...string) Side {
	return Side{l.batch[name], l.field[name], l.field["meaning-"+name], keys}
}

func (l *lab) window(w WindowSpec) refs.Ref {
	l.t.Helper()
	o, err := l.SaveWindow(study, me, WindowRequest{library.Head{RequestID: l.id()}, w})
	must(l.t, err)
	return o.Ref
}
