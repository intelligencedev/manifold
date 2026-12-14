package observability

import (
	"io"
	"os"
	"strconv"
)

const (
	logLimit = 5 << 20
	logFiles = 4
)

func logName(path string, generation int) string {
	if generation == 0 {
		return path
	}
	return path + "." + strconv.Itoa(generation)
}

// The logOutputs mutex serializes opens, generation changes and writes.
// Close handles before rename so that rotation also works on Windows.
func (w *logOutputs) open(path string) error {
	if info, err := os.Lstat(path); err == nil && !info.Mode().IsRegular() {
		return os.ErrInvalid
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0600)
	if err != nil {
		return err
	}
	info, err := f.Stat()
	if err != nil {
		f.Close()
		return err
	}
	if !info.Mode().IsRegular() {
		f.Close()
		return os.ErrInvalid
	}
	if w.limit == 0 {
		w.limit = logLimit
	}
	w.file = f
	w.size = info.Size()
	return nil
}

func (w *logOutputs) rotate() error {
	path := w.file.Name()
	err := w.file.Close()
	w.file = nil
	if err != nil {
		return err
	}
	for i := logFiles - 2; i >= 0; i-- {
		src := logName(path, i)
		info, err := os.Lstat(src)
		if i > 0 && os.IsNotExist(err) {
			continue
		}
		if err != nil {
			return err
		}
		if !info.Mode().IsRegular() {
			return os.ErrInvalid
		}
		if err := os.Rename(src, logName(path, i+1)); err != nil {
			return err
		}
	}
	return w.open(path)
}

func (w *logOutputs) appendLine(line []byte) error {
	if w.size > 0 && w.size+int64(len(line)) > w.limit {
		if err := w.rotate(); err != nil {
			return err
		}
	}
	n, err := w.file.Write(line)
	w.size += int64(n)
	if err == nil && n != len(line) {
		return io.ErrShortWrite
	}
	return err
}

// logUsage reports only retained sizes. Ignore absent generations but never
// follow a link or mistake an inaccessible destination for an empty log.
func (w *logOutputs) logUsage() (count int, bytes int64, available bool) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.file == nil || w.unavailable {
		return 0, 0, false
	}
	for i := range logFiles {
		st, err := os.Lstat(logName(w.file.Name(), i))
		if i > 0 && os.IsNotExist(err) {
			continue
		}
		if err != nil || !st.Mode().IsRegular() {
			return 0, 0, false
		}
		count++
		bytes += st.Size()
	}
	return count, bytes, true
}
