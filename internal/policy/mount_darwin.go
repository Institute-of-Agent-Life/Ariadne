package policy

import "syscall"

func mountPoint(name string) (string, error) {
	var st syscall.Statfs_t
	if e := syscall.Statfs(name, &st); e != nil {
		return "", e
	}
	var b []byte
	for _, c := range st.Mntonname {
		if c == 0 {
			break
		}
		b = append(b, byte(c))
	}
	return string(b), nil
}
