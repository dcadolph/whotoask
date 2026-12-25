package engine

import (
	"errors"
	"fmt"
	"os"
	"slices"

	"github.com/dcadolph/whotoask/internal/util"
)

// PlanWipe lists the files present now that a wipe of dir removes: each file
// whotoask keeps, its lock, and any temporary file an interrupted atomic write
// left beside it. Anything at those paths that is not a regular file, such as
// a symlink, stops the plan, so a wipe never follows a link out of dir.
func PlanWipe(dir Dir) ([]string, error) {
	var files []string
	for _, path := range dir.Files() {
		candidates := []string{path, path + util.LockSuffix}
		found, err := temps(path)
		if err != nil {
			return nil, fmt.Errorf("wipe: %w", err)
		}
		candidates = append(candidates, found...)
		for _, c := range candidates {
			info, err := os.Lstat(c)
			if err != nil {
				continue
			}
			if !info.Mode().IsRegular() {
				return nil, fmt.Errorf("%w: %s is not a regular file; remove it yourself", ErrBadArgs, c)
			}
			files = append(files, c)
		}
	}
	return files, nil
}

// Wipe removes every file whotoask keeps in dir, as PlanWipe lists them, then dir
// itself when nothing else is left in it, and returns the files it removed. It
// holds the index lock, so a fold that is writing finishes first and what it wrote
// goes too. It removes everything it can before reporting, so one stuck file does
// not leave the rest behind. A missing dir is nothing to wipe and stays missing.
func Wipe(dir Dir) ([]string, error) {
	return wipe(dir, func() string { return "" })
}

// ClearIndex wipes the store's directory as Wipe does, except for the list of
// people forget removed, which stays as it is under its key, so nobody on it comes
// back with the next index. It returns the files it removed and how many people the
// kept list holds. A list the store's codec cannot open could not keep anybody out
// and would stop every later index, so it goes with the rest, and lost says so.
func (s *Store) ClearIndex() (removed []string, listed int, lost bool, err error) {
	removed, err = wipe(s.dir, func() string {
		e, err := s.LoadExclusions()
		if err != nil {
			lost = true
			return ""
		}
		if listed = e.Len(); listed == 0 {
			return ""
		}
		return s.dir.Excluded()
	})
	return removed, listed, lost, err
}

// wipe removes the files Wipe removes except the one keep names, which it asks for
// once it holds the lock.
func wipe(dir Dir, keep func() string) ([]string, error) {
	// Taking the lock creates the directory, and creates the lock file through a
	// link, so nothing to wipe and nothing safe to wipe are both settled first.
	if _, err := os.Stat(string(dir)); errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if _, err := PlanWipe(dir); err != nil {
		return nil, err
	}
	lock := dir.Index() + util.LockSuffix
	_, err := os.Lstat(lock)
	made := errors.Is(err, os.ErrNotExist)
	unlock, err := util.LockFile(lock)
	if err != nil {
		return nil, fmt.Errorf("wipe: %w", err)
	}
	defer unlock()
	// What was there before the lock was held may not be all there is now.
	files, err := PlanWipe(dir)
	if err != nil {
		return nil, err
	}
	kept := keep()
	// The lock file goes last, since the next run to want it makes a new one.
	files = slices.DeleteFunc(files, func(f string) bool { return f == lock || f == kept })
	var errs []error
	var removed []string
	for _, f := range append(files, lock) {
		err := os.Remove(f)
		switch {
		case err == nil && (f != lock || !made):
			removed = append(removed, f)
		case err != nil && !errors.Is(err, os.ErrNotExist):
			errs = append(errs, fmt.Errorf("wipe: remove %s: %w", f, err))
		}
	}
	// os.Remove refuses a directory that still holds anything, which is the
	// point: only a directory whotoask emptied goes.
	_ = os.Remove(string(dir)) //nolint:errcheck // A non-empty or missing directory stays as it is.
	return removed, errors.Join(errs...)
}
