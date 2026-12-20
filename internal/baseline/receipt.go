package baseline

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"os"
	"syscall"
)

const ledgerName = "RECEIPTS.jsonl"

func openLedger(root *os.Root, appendMode bool) (*os.File, error) {
	// Root may resolve an in-tree link itself even with O_NOFOLLOW.
	// Reject it before O_CREATE and recheck the directory entry after open.
	entry, err := root.Lstat(ledgerName)
	if err != nil && !(appendMode && errors.Is(err, os.ErrNotExist)) {
		return nil, err
	}
	if entry != nil && !entry.Mode().IsRegular() {
		return nil, errors.New("RECEIPTS.jsonl is not a regular file")
	}
	flags := readFlags
	if appendMode {
		flags = os.O_RDWR | os.O_APPEND | os.O_CREATE | syscall.O_NOFOLLOW | syscall.O_NONBLOCK
	}
	f, err := root.OpenFile(ledgerName, flags, 0600)
	if err != nil {
		return nil, err
	}
	st, err := syncedStat(f)
	if err == nil {
		entry, err = root.Lstat(ledgerName)
		if err == nil && !os.SameFile(entry, st) {
			err = errors.New("RECEIPTS.jsonl was redirected")
		}
	}
	if err == nil && (!st.Mode().IsRegular() || st.Sys().(*syscall.Stat_t).Nlink != 1) {
		err = errors.New("RECEIPTS.jsonl must be a single-link regular file")
	}
	if err != nil {
		f.Close()
		return nil, err
	}
	return f, nil
}

func (r runner) appendReceipt(root *os.Root, f *os.File, receipt any) error {
	raw, err := json.Marshal(receipt)
	if err != nil {
		return err
	}
	line := append(append([]byte{'\n'}, raw...), '\n')
	write := r.writeReceipt
	if write == nil {
		write = (*os.File).Write
	}
	sync := r.syncReceipt
	if sync == nil {
		sync = (*os.File).Sync
	}
	n, err := write(f, line)
	if err != nil {
		return err
	}
	if n != len(line) {
		return io.ErrShortWrite
	}
	if err = sync(f); err != nil {
		return err
	}
	offset, err := f.Seek(0, io.SeekCurrent)
	if err != nil {
		return err
	}
	reread, err := openLedger(root, false)
	if err != nil {
		return err
	}
	defer reread.Close()
	// Both descriptors have been synced by the append and openLedger.
	a, err := f.Stat()
	if err != nil {
		return err
	}
	b, err := reread.Stat()
	if err != nil {
		return err
	}
	if !os.SameFile(a, b) {
		return errors.New("receipt file changed during run")
	}
	buf := make([]byte, len(line))
	if _, err = reread.ReadAt(buf, offset-int64(n)); err != nil {
		return err
	}
	if !bytes.Equal(buf, line) {
		return errors.New("receipt readback mismatch")
	}
	return nil
}
