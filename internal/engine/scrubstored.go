// Taking credentials out of what an earlier version stored. The scrubber runs
// when text comes in, so a shape it learned since is still in the index, the
// source records, and the conversations until something looks at them again.

package engine

import (
	"errors"
	"fmt"
	"maps"
	"os"
	"slices"
	"time"

	"github.com/dcadolph/whotoask/internal/episode"
	"github.com/dcadolph/whotoask/internal/index"
	"github.com/dcadolph/whotoask/internal/state"
	"github.com/dcadolph/whotoask/internal/util"
)

// scrubShape is the version of the scrubber the stored text was last looked
// over with. Raise it, and textShape with it, whenever text.Scrub learns a
// shape that stored text may hold.
const scrubShape = 1

// textShape is the shape of the text a chat, tracker, wiki, or code host read
// leaves behind, as gitShape is for git. Shape 1 has no credentials in topics
// or search terms. A password that was split from its label before it was
// stored is a word like any other, so only reading its source again takes it
// out, and a position saved under an older shape is not resumed from.
const textShape = 1

// scrubStored looks over what an earlier version stored, once for each version
// of the scrubber, and writes back what changed under the codec it was read
// with. It runs before a source is read, so a source that cannot be reached
// does not keep a stored credential in place. A file that will not open is left
// to the run itself, which opens the same files next and says what is wrong,
// and the look is tried again on the run after. The index lock is held
// throughout. When another run holds it, wait says whether to wait for it or to
// leave the look for later. It reports whether anything was stored at all.
func (x *Indexer) scrubStored(wait bool) (stored bool) {
	stored = x.indexExists() || x.episodesExist()
	if !stored || x.scrubbed() {
		return stored
	}
	unlock, ok, err := x.lockStored(wait)
	if err != nil {
		x.scrubFailed(err)
		return stored
	}
	if !ok {
		return stored
	}
	defer unlock()
	// Another run may have looked while this one waited.
	if x.scrubbed() {
		return stored
	}
	records, indexErr := x.scrubStoredIndex()
	episodes, episodesErr := x.scrubStoredEpisodes()
	if records.found || episodes.found {
		fmt.Fprintln(x.log(), "took out passwords and keys an earlier version had stored")
	}
	if err := errors.Join(indexErr, episodesErr); err != nil {
		x.scrubFailed(err)
		return stored
	}
	if !records.held && !episodes.held {
		return stored
	}
	if err := x.markScrubbed(); err != nil {
		x.scrubFailed(err)
	}
	return stored
}

// ScrubStored takes the credentials an earlier version stored out of the data
// directory, once for each version of the scrubber. A host that keeps the
// directory open calls it before it loads anything. It never waits for another
// run: when one holds the index, such as one making embeddings, the look is left
// for the next run or the next open, and Store.CleanIndex and
// Store.CleanEpisodes keep what is loaded meanwhile clean. A file that will not
// open is left for the load after it to report.
func (x *Indexer) ScrubStored() { x.scrubStored(false) }

// CleanIndex takes the credentials an earlier version stored out of a loaded
// index, in memory only, when nothing has cleaned the files yet. Whoever shows an
// index or sends any of it calls it first. It rebuilds from the source records
// when they can be read, and otherwise takes them out of the index as it stands.
func (s *Store) CleanIndex(ix *index.Index) {
	if s.scrubbed() {
		return
	}
	if err := s.LoadSources(ix); err != nil {
		ix.StripStored()
		return
	}
	if ix.ScrubStored() {
		ix.AutoJoin()
		ix.Canonicalize()
	}
	ix.DropSources()
}

// CleanEpisodes is CleanIndex for the stored conversations.
func (s *Store) CleanEpisodes(eps *episode.Store) {
	if !s.scrubbed() {
		eps.ScrubStored()
	}
}

// scrubbed reports whether the files were looked over with this version of the
// scrubber.
func (s *Store) scrubbed() bool {
	st, err := s.LoadState()
	return err == nil && st.Scrubbed >= scrubShape
}

// scrubbed is Store.scrubbed, asking for a key when the state needs one. A state
// that will not open counts as looked over, since the files beside it will not
// open either and the run reports that.
func (x *Indexer) scrubbed() bool {
	st, err := x.loadState()
	return err != nil || st.Scrubbed >= scrubShape
}

// lockStored takes the index lock, waiting for it only when wait is set, and
// reports whether it got it.
func (x *Indexer) lockStored(wait bool) (unlock func(), ok bool, err error) {
	path := x.Dir.Index() + util.LockSuffix
	if !wait {
		return util.TryLockFile(path)
	}
	unlock, err = util.LockFile(path)
	return unlock, err == nil, err
}

// episodesExist reports whether conversations are stored.
func (x *Indexer) episodesExist() bool {
	_, err := os.Stat(x.Dir.Episodes())
	return err == nil
}

// scrubFailed reports a look that could not be finished, unless it was over a
// file the run itself is about to open and report.
func (x *Indexer) scrubFailed(err error) {
	var write *scrubWriteError
	if errors.As(err, &write) {
		fmt.Fprintf(x.log(), "warning: could not finish taking stored passwords and keys out: %v\n", err)
	}
}

// scrubWriteError is a failure to write a looked-over file back.
type scrubWriteError struct {
	// err is the failure.
	err error
}

// Error returns the failure's text.
func (e *scrubWriteError) Error() string { return e.err.Error() }

// Unwrap returns the failure.
func (e *scrubWriteError) Unwrap() error { return e.err }

// scrubResult says what one look found.
type scrubResult struct {
	// held reports whether there was a file to look over.
	held bool
	// found reports whether it held a credential.
	found bool
}

// scrubStoredIndex looks over the index and the source records behind it. The
// caller holds the index lock.
func (x *Indexer) scrubStoredIndex() (scrubResult, error) {
	if !x.indexExists() {
		return scrubResult{}, nil
	}
	ix, err := x.loadIndex()
	if err != nil {
		return scrubResult{}, err
	}
	if err := x.loadSources(ix); err != nil {
		return scrubResult{}, err
	}
	if _, known := ix.HalfLife(); !known {
		ix.SetHalfLife(x.recordedHalfLife())
	}
	if !ix.ScrubStored() {
		return scrubResult{held: true}, nil
	}
	ix.AutoJoin()
	ix.Canonicalize()
	if err := x.saveIndex(ix); err != nil {
		return scrubResult{}, &scrubWriteError{err}
	}
	return scrubResult{held: true, found: true}, nil
}

// recordedHalfLife returns the half-life an index that does not say was built
// with: the one the newest recorded run was given, else the default.
func (x *Indexer) recordedHalfLife() time.Duration {
	inv, err := x.loadInvocations()
	if err != nil {
		return index.DefaultHalfLife
	}
	halfLife, newest, found := index.DefaultHalfLife, time.Time{}, false
	for _, source := range slices.Sorted(maps.Keys(inv)) {
		for _, scope := range slices.Sorted(maps.Keys(inv[source])) {
			run := inv[source][scope]
			if found && !run.RanAt.After(newest) {
				continue
			}
			parsed, err := IndexFromFlags(source, run.Flags)
			if err != nil {
				continue
			}
			halfLife, newest, found = time.Duration(parsed.Request.HalfLifeDays)*24*time.Hour, run.RanAt, true
		}
	}
	return halfLife
}

// scrubStoredEpisodes looks over the stored conversations. The caller holds the
// index lock.
func (x *Indexer) scrubStoredEpisodes() (scrubResult, error) {
	if !x.episodesExist() {
		return scrubResult{}, nil
	}
	eps, err := x.loadEpisodes()
	if err != nil {
		return scrubResult{}, err
	}
	if !eps.ScrubStored() {
		return scrubResult{held: true}, nil
	}
	st, err := x.store()
	if err != nil {
		return scrubResult{}, err
	}
	if err := st.SaveEpisodes(eps); err != nil {
		return scrubResult{}, &scrubWriteError{err}
	}
	return scrubResult{held: true, found: true}, nil
}

// markScrubbed records that the stored text was looked over with this version
// of the scrubber. A wipe that took the files leaves nothing to say it of.
func (x *Indexer) markScrubbed() error {
	err := x.updateState(func(st *state.State) bool {
		if !x.indexExists() && !x.episodesExist() {
			return false
		}
		st.Scrubbed = scrubShape
		return true
	})
	if err != nil {
		return &scrubWriteError{err}
	}
	return nil
}
