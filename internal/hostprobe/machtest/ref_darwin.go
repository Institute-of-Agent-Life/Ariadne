// Package machtest reads the two reference clocks that tests compare
// hostprobe.Mono against. Production code must not import it.
package machtest

import (
	"syscall"
	"time"
	"unsafe"
)

//go:cgo_import_dynamic ref_mach_absolute_time mach_absolute_time "/usr/lib/libSystem.B.dylib"
//go:cgo_import_dynamic ref_mach_continuous_time mach_continuous_time "/usr/lib/libSystem.B.dylib"
//go:cgo_import_dynamic ref_mach_timebase_info mach_timebase_info "/usr/lib/libSystem.B.dylib"

var absolutePC, continuousPC, timebasePC uintptr

//go:linkname syscall_syscall syscall.syscall
func syscall_syscall(fn, a1, a2, a3 uintptr) (r1, r2 uintptr, err syscall.Errno)

func read(pc uintptr) time.Duration {
	var ratio [2]uint32
	syscall_syscall(timebasePC, uintptr(unsafe.Pointer(&ratio)), 0, 0)
	ticks, _, _ := syscall_syscall(pc, 0, 0, 0)
	return time.Duration(uint64(ticks) * uint64(ratio[0]) / uint64(ratio[1]))
}

// Absolute stops while the computer sleeps. Continuous does not.
func Absolute() time.Duration   { return read(absolutePC) }
func Continuous() time.Duration { return read(continuousPC) }
