package dm

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"time"
)

// ---- files that must not get lost: the download list, the settings, the saved logins -------------------------------
//
// A new version is written next to the file, flushed to the disk and only then put in its place; the version before
// it stays as "<file>.bak". A damaged or missing file is replaced by that copy when it is read. A file that exists but
// cannot be read (another program holds it) is never written over: what is in it is not known.

// LoadState tells how SafeLoad got its data.
type LoadState int

const (
	LoadedNone       LoadState = iota // there is no file yet
	LoadedFile                        // read normally
	LoadedBackup                      // the file was damaged or missing; the copy before it was used
	LoadedDamaged                     // the file was damaged and there is no usable copy; it was renamed to .bad
	LoadedUnreadable                  // the file exists but cannot be read now (the copy before it was used if there is one)
)

type safeFile struct {
	mu     sync.Mutex
	unread bool // the last load could not read it: SafeWrite refuses until a load succeeds
}

var (
	safeFilesMu sync.Mutex
	safeFiles   = map[string]*safeFile{}

	errSafeUnread = errors.New("the present file cannot be read, so it is not replaced")
)

func safeFileOf(path string) *safeFile {
	safeFilesMu.Lock()
	defer safeFilesMu.Unlock()
	s := safeFiles[path]
	if s == nil {
		s = &safeFile{}
		safeFiles[path] = s
	}
	return s
}

// safeRetry repeats a step that a virus scanner or a backup program can make fail for a moment on Windows.
func safeRetry(tries int, f func() error) error {
	var err error
	for i := 0; i < tries; i++ {
		if i > 0 {
			time.Sleep(time.Duration(min(25<<i, 200)) * time.Millisecond)
		}
		if err = f(); err == nil || os.IsNotExist(err) {
			return err
		}
	}
	return err
}

func safeRead(path string, tries int) (b []byte, err error) {
	err = safeRetry(tries, func() (e error) { b, e = os.ReadFile(path); return e })
	return b, err
}

func safeRename(from, to string) error {
	return safeRetry(8, func() error { return os.Rename(from, to) })
}

// safeTemp writes b to path+".tmp" and makes sure it is on the disk.
func safeTemp(path string, b []byte, mode os.FileMode) (string, error) {
	tmp := path + ".tmp"
	_ = os.Remove(tmp) // a leftover keeps its own mode otherwise
	f, err := os.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, mode)
	if err != nil {
		return "", err
	}
	_, err = f.Write(b)
	if err == nil {
		err = f.Sync()
	}
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		_ = os.Remove(tmp)
		return "", err
	}
	return tmp, nil
}

// dlWriteFileAtomicMode replaces path in one step (no copy of the version before is kept).
func dlWriteFileAtomicMode(path string, b []byte, mode os.FileMode) error {
	tmp, err := safeTemp(path, b, mode)
	if err != nil {
		return err
	}
	if err := safeRename(tmp, path); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	return nil
}

// SafeWrite saves a JSON file. The mode is never wider than the one the file has now. On an error the file is unchanged.
func SafeWrite(path string, b []byte, mode os.FileMode) error { return safeWrite(path, b, mode, false) }

// safeWrite: clean also renews the .bak, for a change that takes a secret out of the file.
func safeWrite(path string, b []byte, mode os.FileMode, clean bool) error {
	if !json.Valid(b) {
		return errors.New("nothing usable to save")
	}
	s := safeFileOf(path)
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.unread {
		return errSafeUnread
	}
	old, err := safeRead(path, 4)
	if err != nil && !os.IsNotExist(err) {
		return fmt.Errorf("%w: %v", errSafeUnread, err)
	}
	if fi, err := os.Stat(path); err == nil {
		mode &= fi.Mode().Perm()
	} else if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	bak := path + ".bak"
	if len(old) == 0 || !bytes.Equal(old, b) {
		tmp, err := safeTemp(path, b, mode)
		if err != nil {
			return err
		}
		kept := false
		if json.Valid(old) { // only a good version becomes the copy
			if err := safeRename(path, bak); err != nil {
				_ = os.Remove(tmp)
				return err
			}
			kept = true
		}
		if err := safeRename(tmp, path); err != nil {
			if kept {
				_ = safeRename(bak, path)
			}
			_ = os.Remove(tmp)
			return err
		}
	}
	if clean {
		if err := dlWriteFileAtomicMode(bak, b, mode); err != nil {
			_ = os.Remove(bak)
		}
	}
	return nil
}

// SafeLoad reads a file written by SafeWrite. decode is given the contents; when it returns an error the file counts
// as damaged. It must not keep anything from data it refuses.
func SafeLoad(path string, decode func(b []byte) error) LoadState {
	s := safeFileOf(path)
	s.mu.Lock()
	defer s.mu.Unlock()
	tries := 8
	if s.unread { // asked again later: no waiting
		tries = 1
	}
	use := func(b []byte, err error) bool { return err == nil && json.Valid(b) && decode(b) == nil }
	b, err := safeRead(path, tries)
	s.unread = err != nil && !os.IsNotExist(err)
	if use(b, err) {
		return LoadedFile
	}
	if err == nil {
		_ = safeRename(path, path+".bad")
	}
	back := use(safeRead(path+".bak", tries))
	switch {
	case s.unread:
		return LoadedUnreadable
	case back:
		return LoadedBackup
	case err == nil:
		return LoadedDamaged
	}
	return LoadedNone
}

// safeUnread: the last SafeLoad of path could not read it, so another try is worthwhile before a change.
func safeUnread(path string) bool {
	s := safeFileOf(path)
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.unread
}

// SafeLoadNote is a line for the log about a load that did not go normally ("" otherwise).
func SafeLoadNote(name string, st LoadState) string {
	switch st {
	case LoadedBackup:
		return name + " was damaged or missing: the last good copy was loaded"
	case LoadedDamaged:
		return name + " was damaged and there is no good copy: starting without it (kept as " + name + ".bad)"
	case LoadedUnreadable:
		return name + " cannot be read right now (another program may hold it): it is left as it is"
	}
	return ""
}

func safeLoadLog(path string, st LoadState) {
	if n := SafeLoadNote(filepath.Base(path), st); n != "" {
		hLog("%s", n)
		hCount("file.not-loaded")
	}
}
