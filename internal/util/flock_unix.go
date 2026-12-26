//go:build unix

package util

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"syscall"
)

// LockSuffix names the sibling advisory-lock file that guards writes to a
// store. It is locked in place of the data file, whose atomic rename would
// otherwise detach a lock held on it.
const LockSuffix = ".lock"

// LockFile takes an exclusive advisory lock on path, creating it if needed, and
// returns a function that releases the lock and closes the file. A holder may
// delete the lock file, as a wipe does, so a lock won on a file no longer at path
// guards nothing and is taken again on the file that is.
func LockFile(path string) (func(), error) { return lockFile(path, syscall.LOCK_EX) }

// TryLockFile takes the lock LockFile takes without waiting for it, and reports
// false when somebody else holds it.
func TryLockFile(path string) (unlock func(), ok bool, err error) {
	unlock, err = lockFile(path, syscall.LOCK_EX|syscall.LOCK_NB)
	if errors.Is(err, syscall.EWOULDBLOCK) {
		return nil, false, nil
	}
	return unlock, err == nil, err
}

// lockFile takes the lock on path as how says.
func lockFile(path string, how int) (func(), error) {
	for {
		unlock, current, err := lockOnce(path, how)
		if err != nil || current {
			return unlock, err
		}
		unlock()
	}
}

// lockOnce takes the lock on path once and reports whether the file it locked is
// still the one at path.
func lockOnce(path string, how int) (unlock func(), current bool, err error) {
	// The directory has to exist before the lock file can. A lock taken around
	// a store's first write runs before anything has created the data
	// directory, so opening the lock failed and the first index of a fresh
	// install reported "open lock: no such file or directory" and wrote
	// nothing. Same permissions the stores use, since this sits beside them.
	if dir := filepath.Dir(path); dir != "" && dir != "." {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			return nil, false, fmt.Errorf("util: lock directory: %w", err)
		}
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, false, fmt.Errorf("util: open lock: %w", err)
	}
	if err := syscall.Flock(int(f.Fd()), how); err != nil {
		_ = f.Close()
		return nil, false, fmt.Errorf("util: lock: %w", err)
	}
	return func() {
		_ = syscall.Flock(int(f.Fd()), syscall.LOCK_UN)
		_ = f.Close()
	}, atPath(f, path), nil
}

// atPath reports whether f is still the file at path.
func atPath(f *os.File, path string) bool {
	held, err := f.Stat()
	if err != nil {
		return false
	}
	now, err := os.Stat(path)
	return err == nil && os.SameFile(held, now)
}
