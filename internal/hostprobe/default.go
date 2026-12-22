//go:build !nightsim

package hostprobe

// Default always reads this computer. Only builds tagged nightsim can replace it.
func Default() Probe { return host{} }
