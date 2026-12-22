package policy

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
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
	x, err := Measure(x, device)
	if err != nil {
		return Identity{}, err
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
	var r string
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
	if e != nil || old[0] != w || r != "" && old[1] != "" && old[1] != r {
		return jobs.ErrUnverified
	}
	if r != "" && old[1] == "" {
		return s.SaveLocked(file, now)
	}
	return nil
}

// Measure refreshes only locally observable fields. The adapter is responsible
// for comparing the requested model to the eventual provider response.
func Measure(x Executor, device func() (string, error)) (Executor, error) {
	if x.Kind == "" || x.Kind == "yuki" || !filepath.IsAbs(x.Tool.Path) || !filepath.IsAbs(x.Workdir) {
		return Executor{}, ErrDenied
	}
	if device == nil {
		device = DeviceID
	}
	id, e := device()
	if e != nil || id == "" {
		return Executor{}, ErrDenied
	}
	tool, e := filepath.EvalSymlinks(x.Tool.Path)
	if e != nil {
		return Executor{}, ErrDenied
	}
	if f, e := os.Stat(tool); e != nil || !f.Mode().IsRegular() {
		return Executor{}, ErrDenied
	}
	if f, e := os.Stat(x.Workdir); e != nil || !f.IsDir() {
		return Executor{}, ErrDenied
	}
	data, e := os.ReadFile(tool)
	if e != nil {
		return Executor{}, ErrDenied
	}
	x.DeviceID = id
	x.InstanceID = tool + "#" + digest(data)
	return x, nil
}
func executorFile(fp string) string { return "policy/executors/" + fp + ".json" }
func recorded(s *jobs.Store, fp string) (Executor, error) {
	var v Executor
	if !sha.MatchString(fp) || load(s, executorFile(fp), &v) != nil || v.Fingerprint() != fp {
		return Executor{}, ErrDenied
	}
	return v, nil
}
func ConfirmExecutor(s *jobs.Store, x Executor, confirmed bool) error {
	if !confirmed || x.Kind == "" || x.InstanceID == "" || x.DeviceID == "" || x.Tool.Path == "" || x.Workdir == "" {
		return ErrDenied
	}
	return s.Locked(func() error {
		fp := x.Fingerprint()
		if e := s.CreateLocked(executorFile(fp), x); !errors.Is(e, os.ErrExist) {
			return e
		}
		_, e := recorded(s, fp)
		return e
	})
}
func Remeasure(s *jobs.Store, fp string, device func() (string, error)) (Executor, error) {
	v, e := recorded(s, fp)
	if e != nil {
		return Executor{}, e
	}
	v, e = Measure(v, device)
	if e != nil || v.Fingerprint() != fp {
		return Executor{}, ErrDenied
	}
	return v, nil
}
