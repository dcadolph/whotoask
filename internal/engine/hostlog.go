package engine

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"time"

	"github.com/dcadolph/whotoask/internal/httputil"
	"github.com/dcadolph/whotoask/internal/util"
	"github.com/dcadolph/whotoask/internal/vault"
)

// Hosts returns the host log path: the hosts each run of a source contacted.
func (d Dir) Hosts() string { return filepath.Join(string(d), "hosts.json") }

// MaxHostRuns caps how many runs of each source the host log keeps. A save keeps the newest.
const MaxHostRuns = 30

// HostLog is the hosts each run of a source contacted, oldest run first. It holds host names,
// run times, and whether a host failed, and never a path, a query, a port, a credential, a
// scope, or anything a host sent back.
type HostLog struct {
	// Runs are the kept runs, oldest first.
	Runs []HostRun `json:"runs"`
}

// HostRun is one run of one source and the hosts it contacted.
type HostRun struct {
	// Source is the registry name of the source the run read.
	Source string `json:"source"`
	// At is when the run started on the indexer's clock, in UTC to the second.
	At time.Time `json:"at"`
	// Hosts are the hosts the run sent a request to, each once, by name.
	Hosts []HostContact `json:"hosts"`
}

// HostContact is one host a run contacted.
type HostContact struct {
	// Host is the host name in lower case, with no scheme, port, path, or query.
	Host string `json:"host"`
	// Failed reports a host no request in the run got an answer from: every request to it
	// was refused with a status of 400 or above or got no response, and not all were stopped
	// by a cancel.
	Failed bool `json:"failed,omitempty"`
}

// ContactedHost is one host a source contacted, as status shows it.
type ContactedHost struct {
	// Host is the host name.
	Host string `json:"host"`
	// Source is the registry name of the source that contacted it.
	Source string `json:"source"`
	// LastAt is when the newest kept run of Source that contacted Host started.
	LastAt time.Time `json:"last_at"`
	// Failed reports whether Host failed in that run.
	Failed bool `json:"failed"`
}

// Contacted returns each host and source pair the log holds, ordered by host then source,
// with the newest run that contacted it. It never returns nil, so JSON shows an empty list.
func (l *HostLog) Contacted() []ContactedHost {
	type pair struct{ host, source string }
	seen := map[pair]ContactedHost{}
	for _, run := range l.Runs {
		for _, h := range run.Hosts {
			seen[pair{h.Host, run.Source}] = ContactedHost{
				Host: h.Host, Source: run.Source, LastAt: run.At, Failed: h.Failed,
			}
		}
	}
	out := make([]ContactedHost, 0, len(seen))
	for _, c := range seen {
		out = append(out, c)
	}
	slices.SortFunc(out, func(a, b ContactedHost) int {
		return cmp.Or(cmp.Compare(a.Host, b.Host), cmp.Compare(a.Source, b.Source))
	})
	return out
}

// readHosts reads the host log at path under codec. A missing file is an empty log. With a nil
// codec a sealed file returns an error matching vault.ErrEncrypted, so the caller can point at
// the key.
func readHosts(path string, codec vault.Codec) (*HostLog, error) {
	raw, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return &HostLog{}, nil
	}
	if err != nil {
		return nil, fmt.Errorf("host log: read %s: %w", path, err)
	}
	if codec == nil {
		codec = vault.Plain{}
	}
	if raw, err = codec.Decode(raw); err != nil {
		return nil, fmt.Errorf("host log: decode %s: %w", path, err)
	}
	var l HostLog
	if err := json.Unmarshal(raw, &l); err != nil {
		return nil, fmt.Errorf("host log: parse %s: %w", path, err)
	}
	return &l, nil
}

// writeHosts writes l to path atomically with mode 0600, sealed under codec when it is set,
// keeping the newest MaxHostRuns runs of each source. It creates the directory with mode 0700.
func writeHosts(path string, l *HostLog, codec vault.Codec) error {
	raw, err := json.Marshal(&HostLog{Runs: keepNewest(l.Runs)})
	if err != nil {
		return fmt.Errorf("host log: encode: %w", err)
	}
	if codec != nil {
		if raw, err = codec.Encode(raw); err != nil {
			return fmt.Errorf("host log: seal: %w", err)
		}
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return fmt.Errorf("host log: %w", err)
	}
	if err := util.WriteFileAtomic(path, raw, 0o600); err != nil {
		return fmt.Errorf("host log: write %s: %w", path, err)
	}
	return nil
}

// keepNewest returns runs with only the newest MaxHostRuns of each source, in their order.
// Newest means latest written, never latest At, since a host's clock can step back.
func keepNewest(runs []HostRun) []HostRun {
	kept := make([]bool, len(runs))
	counts := map[string]int{}
	for i := len(runs) - 1; i >= 0; i-- {
		counts[runs[i].Source]++
		kept[i] = counts[runs[i].Source] <= MaxHostRuns
	}
	out := make([]HostRun, 0, len(runs))
	for i, run := range runs {
		if kept[i] {
			out = append(out, run)
		}
	}
	return out
}

// LoadHosts reads the host log. A missing file is an empty log. It is sealed with the same
// codec as the index, since a host name such as a company's Atlassian site says where its
// owner works.
func (s *Store) LoadHosts() (*HostLog, error) {
	return readHosts(s.dir.Hosts(), s.codec)
}

// RecordHosts appends run to the host log and keeps the newest MaxHostRuns runs of each
// source. The read-modify-write runs under the log's own lock, so a command line run and the
// app writing at once keep each other's runs. A run with no host writes nothing. At is stored
// in UTC to the second.
func (s *Store) RecordHosts(run HostRun) error { return s.recordHosts(run, nil) }

// recordHosts is RecordHosts, and writes nothing when still reports false once the
// lock is held. A wipe holds the same lock, so a run that outlived one cannot bring
// the log back.
func (s *Store) recordHosts(run HostRun, still func() bool) error {
	if len(run.Hosts) == 0 || still != nil && !still() {
		return nil
	}
	run.At = run.At.UTC().Truncate(time.Second)
	unlock, err := util.LockFile(s.dir.Hosts() + util.LockSuffix)
	if err != nil {
		return err
	}
	defer unlock()
	if still != nil && !still() {
		s.dir.dropLock(s.dir.Hosts())
		return nil
	}
	l, err := s.LoadHosts()
	if err != nil {
		return err
	}
	l.Runs = append(l.Runs, run)
	return writeHosts(s.dir.Hosts(), l, s.codec)
}

// RewriteHosts re-persists an existing host log under c, reading it with the store's codec, so
// a vault encrypt seals it and a decrypt opens it. A missing log is left missing.
func (s *Store) RewriteHosts(c vault.Codec) error {
	if _, err := os.Stat(s.dir.Hosts()); errors.Is(err, os.ErrNotExist) {
		return nil
	}
	l, err := s.LoadHosts()
	if err != nil {
		return err
	}
	return writeHosts(s.dir.Hosts(), l, c)
}

// hostSet collects the hosts one run contacted. Connectors read in parallel, so it is safe for
// concurrent use.
type hostSet struct {
	// mu guards marks.
	mu sync.Mutex
	// marks holds what is known about each host, by name.
	marks map[string]hostMark
}

// hostMark is what one run learned about one host.
type hostMark struct {
	// answered reports a request to the host that got a status below 400.
	answered bool
	// failed reports a request to the host that was refused or got no response.
	failed bool
}

// Contacted notes one request to host and how it ended.
func (s *hostSet) Contacted(host string, reply httputil.Reply) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.marks == nil {
		s.marks = map[string]hostMark{}
	}
	m := s.marks[host]
	switch reply {
	case httputil.Answered:
		m.answered = true
	case httputil.Refused, httputil.Unreached:
		m.failed = true
	case httputil.Stopped:
	}
	s.marks[host] = m
}

// contacts returns each host the run contacted, by name, failed when no request to it was
// answered and one was refused or unreached.
func (s *hostSet) contacts() []HostContact {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]HostContact, 0, len(s.marks))
	for host, m := range s.marks {
		out = append(out, HostContact{Host: host, Failed: m.failed && !m.answered})
	}
	slices.SortFunc(out, func(a, b HostContact) int { return cmp.Compare(a.Host, b.Host) })
	return out
}

// TrackHosts returns ctx carrying a fresh host set for one run of source, and a function that
// saves the hosts the run contacted to the host log, stamped with the indexer's clock at the
// time TrackHosts was called. The save writes nothing when no host was contacted, and on
// failure it warns on the log and does not fail the run.
func (x *Indexer) TrackHosts(ctx context.Context, source string) (context.Context, func()) {
	return x.trackHosts(ctx, source, nil)
}

// trackHosts is TrackHosts for a run whose hosts are only worth keeping while still
// reports true.
func (x *Indexer) trackHosts(ctx context.Context, source string, still func() bool) (context.Context, func()) {
	at := x.now()
	set := &hostSet{}
	save := func() {
		hosts := set.contacts()
		if len(hosts) == 0 {
			return
		}
		st, err := x.store()
		if err == nil {
			err = st.recordHosts(HostRun{Source: source, At: at, Hosts: hosts}, still)
		}
		if err != nil {
			fmt.Fprintf(x.log(), "warning: could not save the hosts %s contacted: %v\n", source, err)
		}
	}
	return httputil.WithRecorder(ctx, set), save
}
