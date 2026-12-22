// Package hostprobe reads the clock, sleep, network, idle and volume facts of
// this computer. It only runs read-only system commands and never contacts a
// remote host. Raw command output names local addresses and devices, so it is
// neither stored nor copied into errors.
package hostprobe

import (
	"encoding/binary"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"regexp"
	"strconv"
	"strings"
	"time"
)

var ErrUnsupported = errors.New("hostprobe: unsupported platform")

// Sleep is the most recent sleep on the system wall clock. Both times are zero
// when this boot has not slept. Wake can precede Sleep while the computer is
// going to sleep, or when the clock was set back during it.
type Sleep struct{ Sleep, Wake time.Time }

// Sample holds everything one clock decision needs, read at one moment.
type Sample struct {
	Wall        time.Time
	Mono        time.Duration
	BootSession string
	Sleep       Sleep
}

type Probe interface {
	Now() time.Time // wall clock without Go's monotonic reading
	// Mono counts from boot, includes sleep, ignores clock changes and is
	// comparable between processes of the same boot session.
	Mono() (time.Duration, error)
	BootSession() (string, error)
	SleepWake() (Sleep, error)
	Network() (online bool, err error)
	IdleSeconds() (int64, error)
	VolumeUUID(path string) (string, error)
	Sample() (Sample, error)
}

func malformed(what string) error { return fmt.Errorf("hostprobe: unexpected %s", what) }

// parseTimeval reads a kernel timeval. syscall.Sysctl drops one trailing zero
// byte, which is always padding here.
func parseTimeval(b []byte) (time.Time, error) {
	if len(b) != 15 && len(b) != 16 {
		return time.Time{}, malformed("timeval size")
	}
	b = append(append([]byte{}, b...), 0)
	sec, usec := int64(binary.LittleEndian.Uint64(b)), int32(binary.LittleEndian.Uint32(b[8:]))
	if sec < 0 || usec < 0 || usec >= 1e6 {
		return time.Time{}, malformed("timeval")
	}
	if sec == 0 && usec == 0 {
		return time.Time{}, nil
	}
	return time.Unix(sec, int64(usec)*1000).UTC(), nil
}

var (
	nwiInterface = regexp.MustCompile(`^\s*(\S+)\s+:\s+flags\s`)
	nwiReach     = regexp.MustCompile(`^\s*reach\s+:\s+0x([0-9a-fA-F]{8})\s+\((.*)\)\s*$`)
	idleTime     = regexp.MustCompile(`"HIDIdleTime"[ \t]*=[ \t]*([^\s,}]*)`)
	uuid         = regexp.MustCompile(`^[0-9A-Fa-f]{8}(-[0-9A-Fa-f]{4}){3}-[0-9A-Fa-f]{12}$`)
)

// Reachability bits of SCNetworkReachabilityFlags.
const (
	flagReachable  = 1 << 1
	flagConnection = 1 << 2
)

// parseNetwork reports whether any interface other than loopback is reachable
// without a further connection step.
func parseNetwork(out string) (bool, error) {
	if !strings.HasPrefix(strings.TrimSpace(out), "Network information") {
		return false, malformed("network output")
	}
	online, open := false, ""
	for _, line := range strings.Split(out, "\n") {
		if m := nwiInterface.FindStringSubmatch(line); m != nil {
			if open != "" {
				return false, malformed("network output")
			}
			// The section summary "REACH : flags" is not an interface.
			if m[1] != "REACH" {
				open = m[1]
			}
			continue
		}
		if !strings.HasPrefix(strings.TrimSpace(line), "reach ") {
			continue
		}
		// Each interface has exactly one such line, and its number and its
		// words say the same.
		m := nwiReach.FindStringSubmatch(line)
		if m == nil || open == "" {
			return false, malformed("network output")
		}
		flags, e := strconv.ParseUint(m[1], 16, 32)
		if e != nil {
			return false, malformed("network output")
		}
		words := map[string]bool{}
		for _, word := range strings.Split(m[2], ",") {
			words[strings.TrimSpace(word)] = true
		}
		reachable, connect := flags&flagReachable != 0, flags&flagConnection != 0
		if words["Reachable"] != reachable || words["Connection Required"] != connect || words["Not Reachable"] && reachable {
			return false, malformed("network output")
		}
		online = online || reachable && !connect && !strings.HasPrefix(open, "lo")
		open = ""
	}
	if open != "" {
		return false, malformed("network output")
	}
	return online, nil
}

// parseIdle uses the most recently used input device when several report.
func parseIdle(out string) (int64, error) {
	found := idleTime.FindAllStringSubmatch(out, -1)
	if len(found) == 0 {
		return 0, malformed("idle output")
	}
	if len(found) != strings.Count(out, `"HIDIdleTime"`) {
		return 0, malformed("idle output")
	}
	least := ^uint64(0)
	for _, m := range found {
		n, e := strconv.ParseUint(m[1], 10, 64)
		if e != nil {
			return 0, malformed("idle time")
		}
		least = min(least, n)
	}
	return int64(least / uint64(time.Second)), nil
}

// parseVolume reads VolumeUUID from the outer dictionary of a property list.
// Inner dictionaries describe other volumes and disks.
func parseVolume(out string) (string, error) {
	bad := malformed("volume identity")
	d := xml.NewDecoder(strings.NewReader(out))
	id, key, open := "", "", []string{}
	for {
		token, e := d.Token()
		if e == io.EOF {
			break
		}
		if e != nil {
			return "", bad
		}
		switch x := token.(type) {
		case xml.EndElement:
			open = open[:len(open)-1]
		case xml.StartElement:
			if strings.Join(open, "/") != "plist/dict" {
				open = append(open, x.Name.Local)
				continue
			}
			if x.Name.Local != "key" {
				if key == "VolumeUUID" && x.Name.Local != "string" {
					return "", bad
				}
				if key != "VolumeUUID" {
					key = ""
					if e = d.Skip(); e != nil {
						return "", bad
					}
					continue
				}
			}
			var text string
			if e = d.DecodeElement(&text, &x); e != nil {
				return "", bad
			}
			if x.Name.Local == "key" {
				key = text
				continue
			}
			key = ""
			if !uuid.MatchString(text) || id != "" && text != id {
				return "", bad
			}
			id = text
		}
	}
	if id == "" {
		return "", bad
	}
	return id, nil
}
