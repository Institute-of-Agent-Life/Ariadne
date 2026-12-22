//go:build !darwin

package policy

import "errors"

func mountPoint(string) (string, error) {
	return "", errors.New("volume identification requires diskutil")
}
