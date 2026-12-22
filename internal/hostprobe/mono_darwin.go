package hostprobe

import (
	"errors"
	"sync"
	"syscall"
	"time"
	"unsafe"
)

// Go exposes no clock that keeps counting while the computer sleeps, so these
// two libSystem functions are called the way the syscall package calls its own.

//go:cgo_import_dynamic libc_mach_continuous_time mach_continuous_time "/usr/lib/libSystem.B.dylib"
//go:cgo_import_dynamic libc_mach_timebase_info mach_timebase_info "/usr/lib/libSystem.B.dylib"

var continuousTrampoline, timebaseTrampoline uintptr

//go:linkname syscall_syscall syscall.syscall
func syscall_syscall(fn, a1, a2, a3 uintptr) (r1, r2 uintptr, err syscall.Errno)

// The struct is two uint32 values, numerator first.
var timebase = sync.OnceValue(func() (ratio [2]uint32) {
	syscall_syscall(timebaseTrampoline, uintptr(unsafe.Pointer(&ratio)), 0, 0)
	return
})

func continuous() (time.Duration, error) {
	ratio := timebase()
	if ratio[0] == 0 || ratio[1] == 0 {
		return 0, errors.New("hostprobe: no monotonic time base")
	}
	ticks, _, _ := syscall_syscall(continuousTrampoline, 0, 0, 0)
	return time.Duration(uint64(ticks) * uint64(ratio[0]) / uint64(ratio[1])), nil
}
