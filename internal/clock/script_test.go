//go:build nightsim

package clock

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strconv"
	"testing"
	"time"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/hostprobe"
)

const recorded = "../../examples/p08-night"

// The rows were worked out by hand from the recorded samples and the rules, not
// from this package. A sample without a row is trusted, with At equal to its
// wall time, no drift, no sleep and no jump.
func TestRecordedNights(t *testing.T) {
	type row struct {
		at            string
		trusted, lost bool
		drift, sleep  int64
		jumped        bool
	}
	table := map[string]map[int]row{
		"sleep": {
			4: {"2026-12-22T01:30:00Z", false, false, 3600000, 7200000, true},
			5: {"2026-12-22T01:31:00Z", false, false, 3600000, 0, false},
			6: {"", false, true, 0, 0, false},
		},
		"asleep": {2: {"2026-12-22T07:00:00Z", true, false, 0, 32400000, false}},
		"active": {}, "link": {}, "period": {}, "same": {}, "moved": {},
	}
	for name, rows := range table {
		t.Run(name, func(t *testing.T) {
			data, e := os.ReadFile(filepath.Join(recorded, "probe", name+".json"))
			if e != nil {
				t.Fatal(e)
			}
			var script struct{ Samples []struct{ Wall time.Time } }
			if e = json.Unmarshal(data, &script); e != nil {
				t.Fatal(e)
			}
			path := filepath.Join(t.TempDir(), "script.json")
			if e = os.WriteFile(path, data, 0600); e != nil {
				t.Fatal(e)
			}
			if e = hostprobe.UseScript(path); e != nil {
				t.Fatal(e)
			}
			c := Open(workspace(t), hostprobe.Default())
			for i, s := range script.Samples {
				if e = os.WriteFile(path+".cursor", []byte(strconv.Itoa(i)), 0600); e != nil {
					t.Fatal(e)
				}
				w, listed := rows[i+1]
				if !listed {
					w = row{trusted: true}
				}
				at := s.Wall
				if w.at != "" {
					if at, e = time.Parse(time.RFC3339, w.at); e != nil {
						t.Fatal(e)
					}
				}
				k, e := c.Tick()
				r := k.Reading
				if e != nil || !r.Wall.Equal(s.Wall) || !r.At.Equal(at) || r.Trusted != w.trusted || r.Lost != w.lost || k.Jumped != w.jumped || r.State.OffsetMS != 0 {
					t.Fatalf("sample %d: %+v %v, want %+v", i+1, k, e, w)
				}
				if !w.lost && (r.DriftMS != w.drift || slept(k) != w.sleep || (len(k.Sleeps) > 0) != (w.sleep > 0)) {
					t.Fatalf("sample %d: %+v, want %+v", i+1, k, w)
				}
				if name == "sleep" && i+1 == 4 {
					var known struct {
						Tracks struct {
							Sleep struct {
								Minutes int64 `json:"sleep_minutes"`
								Offset  int64 `json:"offset_ms"`
							}
						}
					}
					data, e := os.ReadFile(filepath.Join(recorded, "expected.json"))
					if e == nil {
						e = json.Unmarshal(data, &known)
					}
					if e != nil || known.Tracks.Sleep.Minutes*minute != slept(k) || known.Tracks.Sleep.Offset != k.JumpMS {
						t.Fatal(known, k, e)
					}
				}
			}
		})
	}
}

// A reading that the state file cannot hold starts no workspace.
func TestScriptLimits(t *testing.T) {
	for ms, ok := range map[int64]bool{century: true, century + 1: false, -1: false, 18446744073710: false} {
		path := filepath.Join(t.TempDir(), "script.json")
		text := `{"samples":[{"wall":"2026-12-21T22:00:00Z","mono_ms":` + strconv.FormatInt(ms, 10) + `,"boot_session":"a","sleep_wake":null}]}`
		if e := os.WriteFile(path, []byte(text), 0600); e != nil {
			t.Fatal(e)
		}
		if e := hostprobe.UseScript(path); e != nil {
			t.Fatal(e)
		}
		c := Open(workspace(t), hostprobe.Default())
		r, e := c.Effective()
		_, stat := c.root.Stat(file)
		if (e == nil) != ok || r.Lost == ok || (stat == nil) != ok {
			t.Error(ms, r, e, stat)
		}
	}
}
