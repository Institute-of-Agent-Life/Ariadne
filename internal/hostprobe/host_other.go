//go:build !darwin

package hostprobe

import "time"

type host struct{}

func (host) Now() time.Time                    { return time.Now().Round(0) }
func (host) Mono() (time.Duration, error)      { return 0, ErrUnsupported }
func (host) BootSession() (string, error)      { return "", ErrUnsupported }
func (host) SleepWake() (Sleep, error)         { return Sleep{}, ErrUnsupported }
func (host) Sample() (Sample, error)           { return Sample{}, ErrUnsupported }
func (host) Network() (bool, error)            { return false, ErrUnsupported }
func (host) IdleSeconds() (int64, error)       { return 0, ErrUnsupported }
func (host) VolumeUUID(string) (string, error) { return "", ErrUnsupported }
