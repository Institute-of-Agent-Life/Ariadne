package session

import (
	"bytes"
	"errors"
	"os"
	"reflect"
	"strings"
	"testing"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/lineage"
)

func contextPlace(field string) Place {
	p := testPlace("base")
	p.Context.Time = &lineage.TimeRange{From: "2025-03", To: "2025-02"}
	p.Context.Anchor = &lineage.Anchor{Term: "ad:post"}
	p.Context.Sample = []string{"02-2025-03", "a:/b|c.d"}
	p.Object.Version = "v1:a.b/c|d"
	const sentence = "草稿 哨兵，不能保存。"
	switch field {
	case "from":
		p.Context.Time.From = sentence
	case "to":
		p.Context.Time.To = sentence
	case "sample":
		p.Context.Sample[0] = sentence
	case "null":
		p.Context.Sample = nil
	case "id":
		p.Object.ID = sentence
		p.Context.Object.ID = sentence
	case "version":
		p.Object.Version = sentence
	case "term":
		p.Context.Anchor.Term = sentence
	}
	return p
}

// F5 揭露缺陷。附帶事件的位置與版本同步變更，避免被引用一致性檢查誤擋。
func TestPlacePrivacy(t *testing.T) {
	for _, field := range []string{"from", "to", "sample", "null", "id", "version", "term"} {
		t.Run(field, func(t *testing.T) {
			t.Parallel()
			for _, route := range []string{"view", "decide", "attached", "standalone", "replay"} {
				t.Run(route, func(t *testing.T) {
					s := fresh(t)
					original := post(t, s, event("open", "open_study"))
					file := sessionPath(s, "activity.jsonl")
					before := disk(t, s)
					submit := func(p Place) error {
						switch route {
						case "view", "replay":
							e := viewWith("kept", []byte("true"))
							e.Pos.Place = p
							if route == "replay" {
								e.Seq = 1
								e.At = original.At
								e.Study = t01
								must(t, os.WriteFile(file, append(marshal(t, e), '\n'), 0600))
								_, err := s.ReadState()
								return err
							}
							_, err := s.Append(e)
							return err
						case "decide":
							e := event("decide", "decide")
							e.Place = &p
							e.Ref = "decision"
							_, err := s.Append(e)
							return err
						default:
							w := edit("edit", "base", 1)
							w.Place = p
							w.Event.Pos.Place = p
							if route == "standalone" {
								w.Event = nil
							}
							_, _, err := s.WriteBreakpoint(w)
							return err
						}
					}
					err := submit(contextPlace(field))
					want := ErrInvalid
					if route == "replay" {
						want = ErrDamaged
					} else {
						if bytes.Contains(data(t, file), []byte("哨兵")) {
							t.Error("sentinel persisted in log")
						}
						unchanged(t, s, before)
					}
					if !errors.Is(err, want) {
						t.Errorf("%s accepted invalid %s", route, field)
					}
					if err != nil && strings.Contains(err.Error(), "哨兵") {
						t.Error("sentinel in error")
					}
					good := contextPlace("")
					control := fresh(t)
					s = control
					original = post(t, s, event("open", "open_study"))
					file = sessionPath(s, "activity.jsonl")
					must(t, submit(good))
					log, err := s.Events()
					must(t, err)
					var got Place
					switch route {
					case "decide":
						got = *log[1].Place
					case "standalone", "attached":
						v, err := s.ReadBreakpoint("bp", 1)
						must(t, err)
						got = v.Place
						if route == "attached" && !reflect.DeepEqual(log[1].Pos.Place, good) {
							t.Error("event changed")
						}
					default:
						got = log[len(log)-1].Pos.Place
					}
					if !reflect.DeepEqual(good, got) {
						t.Fatal("context changed")
					}
				})
			}
		})
	}
}

// F5 成功對照和邊界。係數名允許空格，識別碼允許英文標點。
func TestPlaceLimits(t *testing.T) {
	t.Parallel()
	for _, field := range []string{"id", "version", "sample", "term", "time"} {
		check := func(value string, want bool) {
			p := contextPlace("")
			switch field {
			case "id":
				p.Object.ID = value
				p.Context.Object.ID = value
			case "version":
				p.Object.Version = value
			case "sample":
				p.Context.Sample[0] = value
			case "term":
				p.Context.Anchor.Term = value
			case "time":
				p.Context.Time.To = value
			}
			if p.valid(t01) != want {
				t.Errorf("wrong %s validation, want %t", field, want)
			}
		}
		if field == "time" {
			check("2025-13", false)
			check("2025-03", true)
			continue
		}
		check(strings.Repeat("字", 200), true)
		check(strings.Repeat("字", 201), false)
		check("ad:post / x", field == "term")
		check("ad:post/x|z.1", true)
		for _, bad := range []string{"", "a\nb", "a\x00b", "甲、乙", "甲：乙"} {
			check(bad, false)
		}
	}
}
