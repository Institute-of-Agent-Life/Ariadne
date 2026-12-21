package policy

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"regexp"
	"strings"
	"time"

	"github.com/Institute-of-Agent-Life/Ariadne/internal/jobs"
)

type Tool struct {
	Name    string `json:"name"`
	Version string `json:"version"`
	Path    string `json:"path"`
}

type Model struct {
	Vendor  string `json:"vendor"`
	Name    string `json:"name"`
	Version string `json:"version"`
}

type Executor struct {
	Kind         string   `json:"kind"`
	Tool         Tool     `json:"tool"`
	Model        Model    `json:"model"`
	DeviceID     string   `json:"device_id"`
	InstanceID   string   `json:"instance_id"`
	Workdir      string   `json:"workdir"`
	Destinations []string `json:"destinations"`
}

type Identity struct {
	Executor    Executor `json:"executor"`
	Requested   Model    `json:"requested"`
	Reported    Model    `json:"reported"`
	Fingerprint string   `json:"fingerprint"`
}

func (x Executor) Fingerprint() string {
	b, _ := json.Marshal(x)
	var canonical map[string]any
	json.Unmarshal(b, &canonical)
	b, _ = json.Marshal(canonical)
	return digest(b)
}

func system(name string, args ...string) (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	data, e := exec.CommandContext(ctx, name, args...).Output()
	if e != nil {
		return "", e
	}
	return string(data), nil
}

func DeviceID() (string, error) {
	out, e := system("/usr/sbin/ioreg", "-rd1", "-c", "IOPlatformExpertDevice")
	if e != nil {
		return "", e
	}
	match := regexp.MustCompile(`"IOPlatformUUID"\s*=\s*"([^"]+)"`).FindStringSubmatch(out)
	if len(match) != 2 {
		return "", jobs.ErrUnverified
	}
	return match[1], nil
}

func Identify(x Executor, actual Model, device func() (string, error)) (Identity, error) {
	if x.Kind != "yuki" {
		if device == nil {
			device = DeviceID
		}
		id, e := device()
		if e != nil {
			return Identity{}, e
		}
		x.DeviceID = id
	}
	if x.DeviceID == "" || x.InstanceID == "" || x.Kind == "" {
		return Identity{}, jobs.ErrUnverified
	}
	requested := x.Model
	if requested != actual || requested.Name == "" || requested.Vendor == "" || requested.Version == "" {
		x.Model = Model{"unknown", "unknown", "unknown"}
	}
	return Identity{x, requested, actual, x.Fingerprint()}, nil
}

func VolumeUUID(path string) (string, error) {
	mount, e := mountPoint(path)
	if e != nil {
		return "", e
	}
	out, e := system("/usr/sbin/diskutil", "info", "-plist", mount)
	if e != nil {
		return "", e
	}
	match := regexp.MustCompile(`<key>VolumeUUID</key>\s*<string>([^<]+)</string>`).FindStringSubmatch(out)
	if len(match) != 2 {
		return "", jobs.ErrUnverified
	}
	return strings.TrimSpace(match[1]), nil
}

// CheckVolumes runs with dispatch.lock held. A missing device is never a
// reason to replace a previously pinned volume.
func CheckVolumes(s *jobs.Store, runs string, uuid func(string) (string, error)) error {
	if uuid == nil {
		var mount, volume string
		uuid = func(path string) (string, error) {
			m, e := mountPoint(path)
			if e != nil {
				return "", e
			}
			if m == mount && volume != "" {
				return volume, nil
			}
			mount = m
			volume, e = VolumeUUID(path)
			return volume, e
		}
	}
	w, e := uuid(s.Root.Name())
	if e != nil || w == "" {
		return jobs.ErrUnverified
	}
	r := w
	if runs != "" {
		r, e = uuid(runs)
		if e != nil || r == "" {
			return jobs.ErrUnverified
		}
	}
	file := "policy/volumes.json"
	var old [2]string
	now := [2]string{w, r}
	e = load(s, file, &old)
	if errors.Is(e, os.ErrNotExist) {
		return s.SaveLocked(file, now)
	}
	if e != nil || old[0] != w || runs != "" && old[1] != r {
		return jobs.ErrUnverified
	}
	return nil
}
