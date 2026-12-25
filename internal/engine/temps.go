package engine

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/dcadolph/whotoask/internal/util"
)

// tempMark is what an atomic write puts between a file's name and the random
// end of its temporary file's name.
const tempMark = ".tmp-"

// temps returns the temporary files an atomic write of the file at path left
// beside it, sorted. A missing directory holds none.
func temps(path string) ([]string, error) {
	entries, err := os.ReadDir(filepath.Dir(path))
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return nil, fmt.Errorf("list temporary files: %w", err)
	}
	var out []string
	for _, e := range entries {
		if strings.HasPrefix(e.Name(), filepath.Base(path)+tempMark) {
			out = append(out, filepath.Join(filepath.Dir(path), e.Name()))
		}
	}
	return out, nil
}

// RemoveTemps deletes the temporary files a killed write left beside the stores.
// Each holds a whole copy of its store, so one left behind keeps a purged person,
// or the plain text of a store since sealed. A write in progress is safe, since
// each store's own lock is taken before its files go. The caller holds the index
// lock, which guards the stores that have no lock of their own.
func (d Dir) RemoveTemps() error {
	ownLock := d.ownLocks()
	for _, path := range d.Files() {
		found, err := temps(path)
		if err != nil {
			return err
		}
		if len(found) == 0 {
			continue
		}
		if err := removeTemps(path, found, ownLock[path]); err != nil {
			return err
		}
	}
	return nil
}

// ownLocks returns the stores that are written under a lock of their own, which a
// writer takes without the index lock. The index lock guards the rest.
func (d Dir) ownLocks() map[string]bool {
	return map[string]bool{
		d.State(): true, d.Feedback(): true, d.Facts(): true, d.Refresh(): true,
		d.Saved(): true, d.History(): true, d.Hosts(): true,
	}
}

// removeTemps deletes the temporary files found beside path, under path's own
// lock when lock is set.
func removeTemps(path string, found []string, lock bool) error {
	if lock {
		unlock, err := util.LockFile(path + util.LockSuffix)
		if err != nil {
			return err
		}
		defer unlock()
	}
	for _, f := range found {
		if err := os.Remove(f); err != nil && !errors.Is(err, os.ErrNotExist) {
			return fmt.Errorf("remove temporary file: %w", err)
		}
	}
	return nil
}
