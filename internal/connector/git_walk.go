// Walking a repository's history: which commits a read takes in, in what
// order, and where the walk may stop.

package connector

import (
	"container/heap"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	git "github.com/go-git/go-git/v5"
	"github.com/go-git/go-git/v5/plumbing"
	"github.com/go-git/go-git/v5/plumbing/object"
	"github.com/go-git/go-git/v5/plumbing/storer"
)

// walkSlack is how many commits in a row may be older than the window before a
// walk stops. Commits come newest first, so the first one outside the window
// is nearly always the end of it, but a commit made under a slow clock can
// stand in front of newer ones. A run of this many costs a few milliseconds to
// look past and no history holds one by accident.
const walkSlack = 1000

// history walks one repository's commits.
type history struct {
	// objects is where the commits are read from.
	objects storer.EncodedObjectStorer
	// since is the start of the window. Commits older than it are still handed
	// to a visitor, which decides what they are worth.
	since time.Time
	// shallow holds the commits a shallow clone ends at. Their parents were
	// never fetched, so the walk treats them as having none.
	shallow map[plumbing.Hash]bool
}

// newHistory returns a walker over repo for a window starting at since.
func newHistory(repo *git.Repository, since time.Time) (*history, error) {
	ends, err := repo.Storer.Shallow()
	if err != nil {
		return nil, err
	}
	h := &history{objects: repo.Storer, since: since, shallow: make(map[plumbing.Hash]bool, len(ends))}
	for _, end := range ends {
		h.shallow[end] = true
	}
	return h, nil
}

// walk visits every commit reachable from the given one, newest committed
// first and each once, leaving out the commits in known and everything reached
// only through them. It ends when the history does, when the window is well
// behind it, or when visit returns storer.ErrStop.
func (h *history) walk(
	ctx context.Context, from plumbing.Hash, known map[plumbing.Hash]bool, visit func(*object.Commit) error,
) error {
	queued := map[plumbing.Hash]bool{from: true}
	if known[from] {
		return nil
	}
	first, err := object.GetCommit(h.objects, from)
	if err != nil {
		return err
	}
	next := &commitQueue{}
	next.add(first)
	older := 0
	for next.Len() > 0 {
		if err := ctx.Err(); err != nil {
			return err
		}
		c := heap.Pop(next).(queuedCommit).commit
		if c.Committer.When.Before(h.since) {
			if older++; older > walkSlack {
				return nil
			}
		} else {
			older = 0
		}
		if err := visit(c); err != nil {
			if errors.Is(err, storer.ErrStop) {
				return nil
			}
			return err
		}
		if h.shallow[c.Hash] {
			continue
		}
		for _, parent := range c.ParentHashes {
			if queued[parent] || known[parent] {
				continue
			}
			queued[parent] = true
			pc, err := object.GetCommit(h.objects, parent)
			if err != nil {
				return err
			}
			next.add(pc)
		}
	}
	return nil
}

// upTo returns every commit in the window reachable from mark, mark included:
// what a read that ended there has already taken in. It returns nil when the
// repository no longer has the commit.
func (h *history) upTo(ctx context.Context, mark string) (map[plumbing.Hash]bool, error) {
	known := make(map[plumbing.Hash]bool)
	err := h.walk(ctx, plumbing.NewHash(mark), nil, func(c *object.Commit) error {
		known[c.Hash] = true
		return nil
	})
	if len(known) == 0 && errors.Is(err, plumbing.ErrObjectNotFound) {
		return nil, nil
	}
	return known, err
}

// queuedCommit is one commit waiting to be visited.
type queuedCommit struct {
	// commit is the commit.
	commit *object.Commit
	// turn is when it was queued, which settles the order of commits made in
	// the same second.
	turn int
}

// commitQueue hands out queued commits newest first.
type commitQueue struct {
	// items is the heap.
	items []queuedCommit
	// turns counts every commit queued so far.
	turns int
}

// add queues a commit.
func (q *commitQueue) add(c *object.Commit) {
	q.turns++
	heap.Push(q, queuedCommit{commit: c, turn: q.turns})
}

// Len returns how many commits are waiting.
func (q *commitQueue) Len() int { return len(q.items) }

// Less puts the newer commit first, and the one queued first on a tie.
func (q *commitQueue) Less(i, j int) bool {
	a, b := q.items[i], q.items[j]
	if at, bt := a.commit.Committer.When, b.commit.Committer.When; !at.Equal(bt) {
		return at.After(bt)
	}
	return a.turn < b.turn
}

// Swap exchanges two waiting commits.
func (q *commitQueue) Swap(i, j int) { q.items[i], q.items[j] = q.items[j], q.items[i] }

// Push appends an item for the heap package.
func (q *commitQueue) Push(x any) { q.items = append(q.items, x.(queuedCommit)) }

// Pop removes the last item for the heap package.
func (q *commitQueue) Pop() any {
	last := q.items[len(q.items)-1]
	q.items = slices.Delete(q.items, len(q.items)-1, len(q.items))
	return last
}

// headOf returns the commit checked out at path. A linked worktree has its own
// HEAD, which the shared repository openRepo reads does not know about.
func headOf(repo *git.Repository, path string) (plumbing.Hash, error) {
	raw, ok := worktreeHead(filepath.Join(path, ".git"))
	if !ok {
		ref, err := repo.Head()
		if err != nil {
			return plumbing.ZeroHash, err
		}
		return ref.Hash(), nil
	}
	name, symbolic := strings.CutPrefix(raw, "ref:")
	if !symbolic {
		return plumbing.NewHash(raw), nil
	}
	ref, err := repo.Reference(plumbing.ReferenceName(strings.TrimSpace(name)), true)
	if err != nil {
		return plumbing.ZeroHash, err
	}
	return ref.Hash(), nil
}

// worktreeHead returns what the HEAD file of a linked worktree says, given the
// worktree's .git, and false when that is not a linked worktree.
func worktreeHead(dot string) (string, bool) {
	fi, err := os.Stat(dot)
	if err != nil || fi.IsDir() {
		return "", false
	}
	dir, err := linkedGitDir(dot)
	if err != nil {
		return "", false
	}
	if _, err := os.Stat(filepath.Join(dir, "commondir")); err != nil {
		return "", false
	}
	raw, err := os.ReadFile(filepath.Join(dir, "HEAD"))
	if err != nil {
		return "", false
	}
	return strings.TrimSpace(string(raw)), true
}

// linkedGitDir returns the directory a .git file names.
func linkedGitDir(dotFile string) (string, error) {
	raw, err := os.ReadFile(dotFile)
	if err != nil {
		return "", fmt.Errorf("git: read %s: %w", dotFile, err)
	}
	dir := strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(string(raw)), "gitdir:"))
	if dir == "" {
		return "", fmt.Errorf("git: %s names no directory", dotFile)
	}
	if !filepath.IsAbs(dir) {
		dir = filepath.Join(filepath.Dir(dotFile), dir)
	}
	return dir, nil
}
