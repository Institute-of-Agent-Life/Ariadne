package jobs

import (
	"bytes"
	"encoding/binary"
	"os"
	"syscall"
	"time"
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

// kernel lists processes as the kernel has them: kern.proc.pid or kern.proc.pgrp. No
// other program has to start and answer for that, which a busy machine delays.
func kernel(by, id int) ([]byte, error) {
	mib := [4]int32{1, 14, int32(by), int32(id)}
	for size := 16 * processSize; ; size *= 2 {
		info := make([]byte, size)
		n := uintptr(size)
		_, _, errno := syscall.Syscall6(syscall.SYS___SYSCTL, uintptr(unsafe.Pointer(&mib[0])), 4, uintptr(unsafe.Pointer(&info[0])), uintptr(unsafe.Pointer(&n)), 0, 0)
		if errno == syscall.ENOMEM && size < 1<<26 {
			continue // a larger group
		}
		if errno != 0 {
			return nil, errno
		}
		if n > uintptr(size) || n%processSize != 0 {
			return nil, syscall.EINVAL // not the structure that is known here
		}
		return info[:n], nil
	}
}

const (
	processSize = 648 // struct kinfo_proc
	byPID       = 1
	byGroup     = 2
	stoppedStat = 4 // SSTOP
)

// StartOf asks when a process began, to the microsecond. Running another program
// does not change it.
func StartOf(pid int) (time.Time, error) {
	info, err := kernel(byPID, pid)
	if err != nil {
		return time.Time{}, err
	}
	if len(info) < processSize {
		return time.Time{}, syscall.ESRCH
	}
	sec, micro := binary.NativeEndian.Uint64(info), binary.NativeEndian.Uint32(info[8:])
	return time.Unix(int64(sec), int64(micro)*1000), nil
}

// processStart is written as ps does, for the records of runs that it named.
func processStart(pid int) string {
	at, err := StartOf(pid)
	if err != nil {
		return ""
	}
	return written(at)
}

func written(at time.Time) string { return at.Local().Format("Mon Jan _2 15:04:05 2006") }

// groupMembers lists the processes of a group, and whether each is stopped.
func groupMembers(pg int) map[int]bool {
	info, err := kernel(byGroup, pg)
	if err != nil {
		return nil
	}
	out := map[int]bool{}
	for ; len(info) >= processSize; info = info[processSize:] {
		if pid := int(int32(binary.NativeEndian.Uint32(info[40:]))); pid > 1 {
			out[pid] = info[36] == stoppedStat
		}
	}
	return out
}
