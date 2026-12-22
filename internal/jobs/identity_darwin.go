package jobs

import (
	"bytes"
	"encoding/binary"
	"os"
	"syscall"
	"unsafe"
)

// Darwin KERN_PROCARGS2 returns argc, executable path, argv, then envp.
// Match only a complete environment entry, never an argv substring.
func hasJob(pid int, id, execution string) bool {
	mib := [3]int32{1, 49, int32(pid)}
	buf := make([]byte, 1024*1024)
	n := uintptr(len(buf))
	_, _, errno := syscall.Syscall6(syscall.SYS___SYSCTL, uintptr(unsafe.Pointer(&mib[0])), 3, uintptr(unsafe.Pointer(&buf[0])), uintptr(unsafe.Pointer(&n)), 0, 0)
	if errno != 0 || n < 4 || n > uintptr(len(buf)) {
		return false
	}
	argc := binary.NativeEndian.Uint32(buf)
	_, rest, ok := bytes.Cut(buf[4:n], []byte{0})
	if !ok {
		return false
	}
	rest = bytes.TrimLeft(rest, "\x00")
	for range argc {
		_, rest, ok = bytes.Cut(rest, []byte{0})
		if !ok {
			return false
		}
	}
	job, tag := false, false
	for _, entry := range bytes.Split(rest, []byte{0}) {
		if len(entry) == 0 {
			break
		}
		job = job || string(entry) == "ARIADNE_JOB_ID="+id
		tag = tag || string(entry) == "ARIADNE_EXECUTION_ID="+execution
	}
	return job && tag && execution != ""
}

func ownSession(pid int) bool {
	id, _, errno := syscall.Syscall(syscall.SYS_GETSID, uintptr(pid), 0, 0)
	return errno == 0 && int(id) == os.Getpid()
}
