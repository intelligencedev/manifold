package sqlite

import (
	"crypto/rand"
	"errors"
	"os"

	"github.com/ncruces/go-sqlite3"
	"github.com/ncruces/go-sqlite3/vfs"
)

// inspectionVFS exposes a read-only pair of files without the shared
// WAL index. Only for the diagnostic in Inspect. Backup, ownership checks
// and normal reads require SQLite's coordinated, transactional view.
func inspectionVFS() (string, func()) {
	name := "manifold-inspect-" + rand.Text()
	vfs.Register(name, detachedVFS{vfs.Find("os").(vfs.VFSFilename)})
	return name, func() { vfs.Unregister(name) }
}

func unchanged(path string, before os.FileInfo) bool {
	after, err := os.Lstat(path)
	if before == nil {
		return errors.Is(err, os.ErrNotExist)
	}
	return err == nil && os.SameFile(before, after) && before.Size() == after.Size() && before.ModTime().Equal(after.ModTime())
}

type detachedVFS struct{ vfs.VFSFilename }

func (detachedVFS) Delete(string, bool) error { return sqlite3.READONLY }

func (d detachedVFS) OpenFilename(name *vfs.Filename, flags vfs.OpenFlag) (vfs.File, vfs.OpenFlag, error) {
	if name == nil || flags&(vfs.OPEN_MAIN_DB|vfs.OPEN_WAL) == 0 {
		return nil, flags, sqlite3.READONLY
	}
	flags = flags&^(vfs.OPEN_READWRITE|vfs.OPEN_CREATE|vfs.OPEN_DELETEONCLOSE) | vfs.OPEN_READONLY
	f, flags, err := d.VFSFilename.OpenFilename(name, flags)
	if err != nil {
		return nil, flags, err
	}
	return detachedFile{f}, flags, nil
}

// Expose only the base file methods, omitting FileSharedMemory. SQLite
// requests an exclusive lock to build its private index. Both descriptors
// are read-only, so retain an OS shared lock and reject the entire report
// if either file changed while reading.
type detachedFile struct{ vfs.File }

func (f detachedFile) Lock(vfs.LockLevel) error { return f.File.Lock(vfs.LOCK_SHARED) }
