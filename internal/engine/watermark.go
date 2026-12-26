package engine

import (
	"errors"
	"maps"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/dcadolph/whotoask/internal/connector"
	"github.com/dcadolph/whotoask/internal/state"
	"github.com/dcadolph/whotoask/internal/util"
	"github.com/dcadolph/whotoask/internal/vault"
)

// loadState reads the watermarks, calling Unlock when they are sealed under a key
// the store does not have, since a run reads them before it loads the index.
func (x *Indexer) loadState() (*state.State, error) {
	st, err := x.store()
	if err != nil {
		return nil, err
	}
	wm, err := st.LoadState()
	if !errors.Is(err, vault.ErrEncrypted) || x.Unlock == nil {
		return wm, err
	}
	c, err := x.Unlock(IndexPassphrase, func(c vault.Codec) error {
		var lerr error
		wm, lerr = st.WithCodec(c).LoadState()
		return lerr
	})
	if err != nil {
		return nil, err
	}
	x.unlocked = c
	return wm, nil
}

// incrementalCapable reports whether a source supports incremental
// re-indexing, fetching only what changed since a watermark. Other sources
// read in full.
func incrementalCapable(source string) bool {
	spec, ok := SourceByName(source)
	return ok && spec.Incremental
}

// fullEvery is how long a source goes between full reads. An incremental read
// counts an item again each time it is edited, and only a full read replaces
// what the source holds with one clean count, so one is forced on this
// schedule to keep that drift bounded.
const fullEvery = 7 * 24 * time.Hour

// heldRetry is how long after a full read was held back the next one is tried.
// The runs in between resume from the saved positions, so a repository that is
// out of reach for days does not cost a full read of the others every time.
const heldRetry = 24 * time.Hour

// start is what one run of a source begins from.
type start struct {
	// saved holds the watermarks the run depends on, by state key, as they were
	// when it began. A run that adds to the index compares them again once it
	// holds the lock, since another run may have added the same work meanwhile.
	saved map[string]state.Watermark
	// positions is where each unit resumes, nil for a full read.
	positions map[string]connector.Position
	// marks is where each git repository resumes, by path, nil for a full read.
	marks map[string]string
	// incremental reports whether the run reads only what changed.
	incremental bool
}

// startOf decides what a run begins from. canInc says whether the source and its
// flags allow an incremental read at all, and scope keys its positions.
func (x *Indexer) startOf(req *IndexRequest, canInc bool, scope string) (start, error) {
	saved, err := x.savedFor(req, scope)
	if err != nil {
		return start{}, err
	}
	from := start{saved: saved}
	// Git keeps a position per repository rather than one time for the whole
	// source, so its incremental state is decided separately. Getting this wrong
	// is not a slow read but a wrong index: an increment that is not folded
	// replaces everything git contributed with just the newest commits, and the
	// shrink guard is the only thing that catches it.
	if req.Source == "git" {
		// A window that ends before today saves no position, so a run over one
		// has nowhere to resume from, whatever another run saved.
		from.marks = x.gitMarks(req.Merge && !req.Full && req.GitUntilDays == 0, req.RepoPaths)
		from.incremental = len(from.marks) > 0
		return from, nil
	}
	from.positions, from.incremental, err = x.resume(req, canInc, scope)
	return from, err
}

// savedFor returns the watermarks a run of req depends on, by state key: the one
// of its scope, or for git one for each repository it reads.
func (x *Indexer) savedFor(req *IndexRequest, scope string) (map[string]state.Watermark, error) {
	st, err := x.loadState()
	switch {
	case err != nil && req.Source == "git":
		// A git run reads in full when its positions cannot be read.
		st = state.New()
	case err != nil:
		return nil, err
	}
	if req.Source == "git" {
		return gitSaved(st, req.RepoPaths), nil
	}
	saved := make(map[string]state.Watermark)
	if wm, ok := st.Get(req.Source, scope); ok {
		saved[state.Key(req.Source, scope)] = wm
	}
	return saved, nil
}

// gitSaved returns the watermarks of every repository at or directly inside
// paths, by state key, since a path can be a folder of repositories.
func gitSaved(st *state.State, paths []string) map[string]state.Watermark {
	out := make(map[string]state.Watermark)
	for key, wm := range st.Watermarks {
		if wm.Source != "git" || wm.Mark == "" {
			continue
		}
		repo := strings.TrimPrefix(wm.Scope, gitScopePrefix)
		if slices.ContainsFunc(paths, func(p string) bool { return repo == p || filepath.Dir(repo) == filepath.Clean(p) }) {
			out[key] = wm
		}
	}
	return out
}

// resume decides whether this run is incremental: a merge into an existing
// index of a source that supports it, with saved positions, a full read recent
// enough, and no --full. A run that records conversations is not incremental
// when the last read recorded none, so it reads the whole window once and finds
// the older ones too. A full read that was held back a short while ago is not
// tried again yet. When incremental it returns where the last read stopped in
// each unit, so the run fetches only what changed since and folds it in rather
// than re-reading the whole source. A position saved under an older textShape
// calls for a full read too.
func (x *Indexer) resume(
	req *IndexRequest, canInc bool, scope string,
) (map[string]connector.Position, bool, error) {
	if !req.Merge || req.Full || !canInc || !x.indexExists() {
		return nil, false, nil
	}
	st, err := x.loadState()
	if err != nil {
		return nil, false, err
	}
	wm, ok := st.Get(req.Source, scope)
	if !ok || wm.Units == nil || wm.Pending {
		return nil, false, nil
	}
	due := x.now().Sub(wm.FullAt) > fullEvery || wm.Shape < textShape || req.recordsEpisodes() && !wm.Episodes
	if due && x.now().Sub(wm.HeldAt) >= heldRetry {
		return nil, false, nil
	}
	return unitPositions(wm), true, nil
}

// unitPositions returns the positions wm holds.
func unitPositions(wm state.Watermark) map[string]connector.Position {
	positions := make(map[string]connector.Position, len(wm.Units))
	for unit, u := range wm.Units {
		positions[unit] = connector.Position{Cursor: u.Cursor, Mark: u.Mark, Seen: u.Seen}
	}
	return positions
}

// missedUnits returns what a full read could not read although an earlier read
// put it in the index, by the name the source gives it. Taking the place of the
// older records would drop what those units gave. It leaves out a unit that no
// full read has reached for longer than fullEvery: a repository that was deleted
// would otherwise keep the source from ever being read in full again. Once full
// reads have been held back for that long in a row it returns nothing, whichever
// units they missed, since a large source can miss a different one every time.
//
// A source says what it skipped by name and keeps its positions by unit, and the
// two need not match, so a skip counts once any unit held before has no position
// now. A source that reads as one query has one position whatever it skipped, so
// there every skip counts.
func (x *Indexer) missedUnits(source string, saved map[string]state.Watermark, src connector.Source) []string {
	skips, ok := src.(interface{ Skipped() []string })
	if !ok || len(skips.Skipped()) == 0 {
		return nil
	}
	for _, wm := range saved {
		if !wm.HeldSince.IsZero() && x.now().Sub(wm.HeldSince) > fullEvery {
			return nil
		}
	}
	fresh := func(wm state.Watermark, name string) bool {
		since, ok := wm.Missed[name]
		return !ok || x.now().Sub(since) <= fullEvery
	}
	var out []string
	if source == "git" {
		for _, path := range skips.Skipped() {
			if wm, ok := saved[state.Key("git", gitScopePrefix+path)]; ok && fresh(wm, path) {
				out = append(out, path)
			}
		}
		return out
	}
	res, ok := src.(connector.Resumable)
	if !ok {
		return nil
	}
	read := res.Positions()
	for _, wm := range saved {
		gone := false
		for unit := range wm.Units {
			_, ok := read[unit]
			gone = gone || !ok || unit == ""
		}
		for _, name := range skips.Skipped() {
			if gone && fresh(wm, name) {
				out = append(out, name)
			}
		}
	}
	return out
}

// resumeAnyway returns the start of the run that takes the place of a full read
// that could not read everything: from the saved positions, however old. It
// reports false when there are none it can trust.
func resumeAnyway(source string, from start) (start, bool) {
	out := start{saved: from.saved, incremental: true}
	for _, wm := range from.saved {
		if wm.Pending {
			return start{}, false
		}
		if source == "git" {
			if out.marks == nil {
				out.marks = make(map[string]string)
			}
			out.marks[strings.TrimPrefix(wm.Scope, gitScopePrefix)] = wm.Mark
			continue
		}
		out.positions = unitPositions(wm)
	}
	return out, len(from.saved) > 0
}

// holdFull records that a full read was held back because it could not read
// names, on each saved watermark that is still there.
func (x *Indexer) holdFull(source string, saved map[string]state.Watermark, names []string) error {
	return x.updateState(func(st *state.State) bool {
		now, changed := x.now(), false
		for key := range saved {
			wm, ok := st.Watermarks[key]
			if !ok {
				continue
			}
			changed = true
			mine := names
			if source == "git" {
				mine = nil
				if path := strings.TrimPrefix(wm.Scope, gitScopePrefix); slices.Contains(names, path) {
					mine = []string{path}
				}
			}
			wm.HeldAt, wm.Missed = now, missedSince(wm.Missed, mine, now)
			if wm.HeldSince.IsZero() {
				wm.HeldSince = now
			}
			st.Watermarks[key] = wm
		}
		return changed
	})
}

// missedSince returns when each of names was first missed: the time in prev when
// it holds one, else now. It returns nil for no names.
func missedSince(prev map[string]time.Time, names []string, now time.Time) map[string]time.Time {
	if len(names) == 0 {
		return nil
	}
	out := make(map[string]time.Time, len(names))
	for _, name := range names {
		out[name] = now
		if since, ok := prev[name]; ok {
			out[name] = since
		}
	}
	return out
}

// setPending marks every watermark in saved as belonging to an index about to be
// written, so a run cut short between the two files is read in full next time
// and not counted twice.
func (x *Indexer) setPending(saved map[string]state.Watermark) error {
	if len(saved) == 0 {
		return nil
	}
	return x.updateState(func(st *state.State) bool {
		for key := range saved {
			if wm, ok := st.Watermarks[key]; ok {
				wm.Pending = true
				st.Watermarks[key] = wm
			}
		}
		return true
	})
}

// updateState applies change to the watermarks under their lock and saves them
// when it reports a change. The lock serializes the read-modify-write, so two
// concurrent index runs against different sources cannot drop each other's
// positions.
func (x *Indexer) updateState(change func(*state.State) bool) error {
	unlock, err := util.LockFile(x.Dir.State() + util.LockSuffix)
	if err != nil {
		return err
	}
	defer unlock()
	st, err := x.loadState()
	if err != nil {
		return err
	}
	if !change(st) {
		return nil
	}
	store, err := x.store()
	if err != nil {
		return err
	}
	return store.SaveState(st)
}

// forgetPositions drops every saved position after a run that replaced the
// index. The replace drops what every other source held, so a position kept for
// one of them would have its next run read only what changed since and leave the
// rest missing.
func (x *Indexer) forgetPositions() error {
	return x.updateState(func(st *state.State) bool {
		held := len(st.Watermarks) > 0
		st.Watermarks = map[string]state.Watermark{}
		return held
	})
}

// savePositions records where a source's read stopped in each unit, after a
// successful index. The source reports its own positions, since only it knows
// which units it read to the end. An incremental run adds the units it finished
// to the saved set, so a unit it skipped keeps its old position and the next
// run resumes it from where it really stopped. A full run replaces the set, so
// a unit it skipped has no position and the next run reads it from the start.
// It does nothing for a source that does not report positions. episodes says
// whether the run recorded conversations.
func (x *Indexer) savePositions(source, scope string, incremental, episodes bool, src connector.Source) error {
	res, ok := src.(connector.Resumable)
	if !ok || !incrementalCapable(source) {
		return nil
	}
	return x.updateState(func(st *state.State) bool {
		now := x.now()
		prev, held := st.Get(source, scope)
		wm := state.Watermark{
			Source: source, Scope: scope, RanAt: now, FullAt: now,
			Complete: len(res.Skipped()) == 0, Units: make(map[string]state.Unit),
			Episodes: episodes, Shape: textShape,
			Missed: missedSince(prev.Missed, res.Skipped(), now),
		}
		if held && incremental {
			wm.FullAt, wm.Shape = prev.FullAt, prev.Shape
			wm.HeldAt, wm.HeldSince, wm.Missed = prev.HeldAt, prev.HeldSince, prev.Missed
			// New messages alone say nothing of the older conversations, so a
			// read that found those is still wanted.
			wm.Episodes = episodes && prev.Episodes
			maps.Copy(wm.Units, prev.Units)
		}
		for unit, p := range res.Positions() {
			wm.Units[unit] = state.Unit{Cursor: p.Cursor, Mark: p.Mark, Seen: p.Seen}
		}
		for _, u := range wm.Units {
			if u.Cursor.After(wm.Cursor) {
				wm.Cursor = u.Cursor
			}
		}
		st.Set(wm)
		return true
	})
}

// gitShape is the shape of the records a git read produces. Shape 1 added the
// folders that state each subject. Shape 2 reads the commits a merge brought
// in, which a resumed read used to step over. Raise it whenever a git read
// starts recording something an incremental read would only record for new
// commits.
const gitShape = 2

// gitMarks returns where a previous run stopped in each repository, so reading
// resumes there. It is empty unless this is a merge, since a full read is meant
// to start over, and empty on the first run, when there is nothing to resume
// from. It is empty too when any repository of the run was last read under an
// older record shape, so the run reads the whole history once and records the
// new shape for every commit rather than for new commits only. The run saves
// its marks under the current shape, so the run after it resumes as usual. A
// folder of repositories that was read before is read in full each time, and so
// is everything read with it: the marks are kept for the repositories inside,
// and reading one of those whole beside an increment would count it twice.
func (x *Indexer) gitMarks(merge bool, paths []string) map[string]string {
	if !merge || !x.indexExists() {
		return nil
	}
	st, err := x.loadState()
	if err != nil {
		return nil
	}
	out := make(map[string]string, len(paths))
	for _, wm := range gitSaved(st, paths) {
		path := strings.TrimPrefix(wm.Scope, gitScopePrefix)
		if wm.Shape < gitShape || wm.Pending || !slices.Contains(paths, path) {
			return nil
		}
		out[path] = wm.Mark
	}
	return out
}

// saveGitMarks records where reading stopped in each repository. Each is its
// own watermark, since one run may cover several repositories and they advance
// independently. saved holds the ones the run began from, which are no longer
// pending. An increment leaves a repository's shape as it was, since only a full
// read records the new shape for every commit, and a full read that took the
// place of the records of a repository in skipped forgets its position, so the
// repository is read whole once it can be.
func (x *Indexer) saveGitMarks(
	marks map[string]string, saved map[string]state.Watermark, incremental bool, skipped []string,
) error {
	if len(marks) == 0 && len(saved) == 0 {
		return nil
	}
	return x.updateState(func(st *state.State) bool {
		for path, mark := range marks {
			wm := state.Watermark{
				Source: "git", Scope: gitScopePrefix + path, Mark: mark,
				Complete: true, RanAt: x.now(), Shape: gitShape,
			}
			if prev, ok := st.Get("git", wm.Scope); ok && incremental {
				wm.Shape = prev.Shape
				wm.HeldAt, wm.HeldSince, wm.Missed = prev.HeldAt, prev.HeldSince, prev.Missed
			}
			st.Set(wm)
		}
		for key := range saved {
			if wm, ok := st.Watermarks[key]; ok {
				wm.Pending = false
				st.Watermarks[key] = wm
			}
		}
		if !incremental {
			for _, path := range skipped {
				st.Delete("git", gitScopePrefix+path)
			}
		}
		return true
	})
}
