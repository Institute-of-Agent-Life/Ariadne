package hostprobe

import (
	"encoding/binary"
	"errors"
	"strings"
	"testing"
	"time"
)

func timeval(sec int64, usec uint32) []byte {
	b := binary.LittleEndian.AppendUint64(nil, uint64(sec))
	return append(binary.LittleEndian.AppendUint32(b, usec), 0, 0, 0, 0)
}

func TestTimeval(t *testing.T) {
	want := time.Unix(1_700_000_000, 250_000_000)
	full := timeval(1_700_000_000, 250_000)
	for _, b := range [][]byte{full, full[:15]} {
		if v, e := parseTimeval(b); e != nil || !v.Equal(want) {
			t.Error(v, e)
		}
	}
	if v, e := parseTimeval(timeval(0, 0)); e != nil || !v.IsZero() {
		t.Error("no sleep yet", v, e)
	}
	for _, b := range [][]byte{nil, full[:8], append(full, 0), timeval(-1, 0), timeval(1, 1_000_000)} {
		if v, e := parseTimeval(b); e == nil {
			t.Error("accepted", b, v)
		}
	}
}

// Invented outputs with documentation addresses.
func TestNetwork(t *testing.T) {
	const head = "Network information\n\nIPv4 network interface information\n"
	entry := func(name, reach string) string {
		return "     " + name + " : flags      : 0x5 (IPv4,DNS)\n           address    : 192.0.2.7\n           reach      : " + reach + "\n"
	}
	const none = "   No IPv4 states found\n\n   REACH : flags 0x00000000 (Not Reachable)\n"
	const good = "0x00000002 (Reachable)"
	for name, c := range map[string]struct {
		out    string
		online bool
	}{
		"no interface":        {head + none + "\nIPv6 network interface information\n   No IPv6 states found\n\nNetwork interfaces:\n", false},
		"loopback":            {head + entry("lo0", good), false},
		"reachable":           {head + entry("en0", good) + "\n   REACH : flags 0x00000002 (Reachable)\n\nNetwork interfaces: en0\n", true},
		"second interface":    {head + entry("en0", "0x00000000 (Not Reachable)") + entry("en7", good), true},
		"both families":       {head + none + "\nIPv6 network interface information\n" + entry("en0", good), true},
		"needs connection":    {head + entry("ppp0", "0x00000006 (Reachable,Transient Connection,Connection Required)"), false},
		"transient connected": {head + entry("utun3", "0x00000003 (Reachable,Transient Connection)"), true},
	} {
		if online, e := parseNetwork(c.out); e != nil || online != c.online {
			t.Error(name, online, e)
		}
	}
	for name, reach := range map[string]string{
		"reachable without its bit": "0x00000000 (Reachable)", "connection not named": "0x00000006 (Reachable)", "bit without its word": "0x00000002 (Not Reachable)",
		"both words": "0x00000002 (Reachable,Not Reachable)", "no number": "(Reachable)", "short number": "0x2 (Reachable)", "no words": "0x00000002",
		"twice": good + "\n           reach      : 0x00000000 (Not Reachable)",
	} {
		if online, e := parseNetwork(head + entry("en0", reach)); e == nil {
			t.Error("accepted", name, online)
		}
	}
	unclosed := head + "     en0 : flags      : 0x5 (IPv4,DNS)\n           address    : 192.0.2.7\n"
	for name, out := range map[string]string{"empty": "", "other": "command not found", "no reach": unclosed, "two without reach": unclosed + entry("en1", good)} {
		if online, e := parseNetwork(out); e == nil {
			t.Error("accepted", name, online)
		} else if strings.Contains(e.Error(), "192.0.2") {
			t.Error("address in error", e)
		}
	}
}

func TestIdle(t *testing.T) {
	line := func(v string) string { return "  | |   \"HIDIdleTime\" = " + v + "\n" }
	for out, want := range map[string]int64{
		line("0"):                                0,
		line("999999999"):                        0,
		line("61000000000"):                      61,
		line("9223372036854775808"):              9223372036, // one more than int64
		line("18446744073709551615"):             18446744073,
		line("90000000000") + line("5000000000"): 5,
		line("5000000000") + line("90000000000"): 5,
		"\"HIDIdleTimeout\" = 3\n" + line("2"+strings.Repeat("0", 9)): 2,
	} {
		if n, e := parseIdle(out); e != nil || n != want {
			t.Errorf("%q: %d %v", out, n, e)
		}
	}
	for _, out := range []string{"", "\"HIDIdleTimeout\" = 3\n", line("-1"), line("x"), line("18446744073709551616"), line("5000000000") + line("x"),
		line("800000000000") + line(""), line("") + line("800000000000"), line("800000000000") + "  | |   \"HIDIdleTime\" =", line("800000000000") + "\"HIDIdleTime\""} {
		if n, e := parseIdle(out); e == nil {
			t.Errorf("accepted %q as %d", out, n)
		}
	}
}

func TestVolume(t *testing.T) {
	const id = "00000000-0000-4000-8000-000000000001"
	key := "<key>VolumeUUID</key>\n\t<string>" + id + "</string>\n"
	other := strings.Replace(key, "0001", "0002", 1)
	const head = `<?xml version="1.0" encoding="UTF-8"?>` + "\n" + `<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">` + "\n<plist version=\"1.0\">\n"
	list := func(body string) string { return head + "<dict>" + body + "</dict>\n</plist>\n" }
	for _, out := range []string{list(key), list(key + key), list("<key>Inner</key><dict>" + other + "</dict><key>All</key><array><dict>" + other + "</dict></array><key>Bootable</key><true/>" + key)} {
		if v, e := parseVolume(out); e != nil || v != id {
			t.Error(v, e)
		}
	}
	for name, out := range map[string]string{
		"missing":   list("<key>DiskUUID</key><string>" + id + "</string>"),
		"empty":     list("<key>VolumeUUID</key><string></string>"),
		"other":     list("<key>VolumeUUID</key><integer>1</integer>"),
		"unknown":   list("<key>VolumeUUID</key><string>unknown</string>"),
		"no value":  list("<key>VolumeUUID</key><key>Name</key><string>" + id + "</string>"),
		"two":       list(key + other),
		"inner":     list("<key>Inner</key><dict>" + key + "</dict>"),
		"truncated": strings.TrimSuffix(list(key), "</plist>\n"),
		"cut value": head + "<dict>" + key[:len(key)-12],
		"no list":   key,
	} {
		if v, e := parseVolume(out); e == nil {
			t.Error("accepted", name, v)
		}
	}
}

// steps is a probe whose monotonic clock follows a list of readings.
type steps struct {
	Probe
	mono   []time.Duration
	failed string
	calls  int
}

var errStep = errors.New("step")

func (s *steps) fail(name string) error {
	if s.failed == name {
		return errStep
	}
	return nil
}

func (s *steps) Now() time.Time { return time.Unix(int64(s.calls), 0) }
func (s *steps) Mono() (time.Duration, error) {
	v := s.mono[min(s.calls, len(s.mono)-1)]
	s.calls++
	return v, s.fail("mono")
}
func (s *steps) BootSession() (string, error) { return "a", s.fail("boot") }
func (s *steps) SleepWake() (Sleep, error)    { return Sleep{}, s.fail("sleep") }
