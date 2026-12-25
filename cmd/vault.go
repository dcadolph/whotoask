package cmd

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"

	"github.com/spf13/cobra"

	"github.com/dcadolph/whotoask/internal/index"
	"github.com/dcadolph/whotoask/internal/keyring"
	"github.com/dcadolph/whotoask/internal/util"
	"github.com/dcadolph/whotoask/internal/vault"
)

// newVaultCmd builds the vault command group for index encryption at rest.
func newVaultCmd(opts *options) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "vault",
		Short: "Encrypt whotoask's on-disk stores at rest",
		Long: `Encrypt what is on disk so a stolen laptop or a stray backup cannot read your
people graph or what whotoask kept beside it. Every store is covered: the index
and the source records it was built from, the conversation store holding retained
message text, the recorded facts, the feedback votes, the change log, the refresh
config and where each source was read up to, the list of people forgotten, the
record tied to you, the log of sites contacted, and the app's marks, saved items,
and history. "whotoask vault status" lists each one. The attestation signing key
and the marker of a loaded sample stay plain. Encryption turns on whenever a key
is configured:

  WHOTOASK_INDEX_KEY         a base64 32-byte key, best for automation
  WHOTOASK_INDEX_PASSPHRASE  a passphrase, prompted if unset on a terminal

Generate a key with "whotoask vault keygen". With a key set, every write is
encrypted and every read decrypts. Reading an encrypted file without the key
fails rather than exposing anything.`,
	}
	cmd.AddCommand(
		newVaultStatusCmd(opts), newVaultKeygenCmd(), newVaultEncryptCmd(opts), newVaultDecryptCmd(opts))
	return cmd
}

// newVaultStatusCmd reports whether a key is configured and whether each store
// on disk is encrypted, without decrypting anything.
func newVaultStatusCmd(opts *options) *cobra.Command {
	return &cobra.Command{
		Use:   "status",
		Short: "Report the key and encryption state",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			// Every store is reported, not just the index: the conversation
			// store holds retained message text, facts hold typed statements
			// about people, and votes hold the questions asked. A status that
			// spoke only for the index would call an install encrypted while
			// the sensitive files beside it sat in plain JSON.
			status := vaultStatus{Key: keyring.Source(), Stores: []storeState{}}
			for _, store := range vaultStores(opts) {
				state, err := diskState(store.path)
				if err != nil {
					return err
				}
				status.Stores = append(status.Stores, storeState{
					Store: store.label, State: state, Path: store.path, absent: store.absent,
				})
			}
			return opts.render(cmd.OutOrStdout(), status, func(w io.Writer, _ style) {
				renderVaultStatus(w, status)
			})
		},
	}
}

// newVaultKeygenCmd prints a fresh key as an export line for the user to save.
func newVaultKeygenCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "keygen",
		Short: "Print a new encryption key",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			key, err := keyring.GenerateKey()
			if err != nil {
				return err
			}
			fmt.Fprintf(cmd.OutOrStdout(), "export %s=%s\n", keyring.EnvKey, key)
			fmt.Fprintln(cmd.ErrOrStderr(),
				"Add this to your shell profile. Anyone with this key can read your index, "+
					"and losing it makes an encrypted index unrecoverable, so store it safely.")
			return nil
		},
	}
}

// vaultStore names one on-disk store vault status reports on.
type vaultStore struct {
	// label is the display name, e.g. "index".
	label string
	// path is the store's file path.
	path string
	// absent is what to say when the file does not exist yet.
	absent string
}

// vaultStores lists every store the vault commands cover, in report order.
func vaultStores(opts *options) []vaultStore {
	return []vaultStore{
		{label: "index", path: opts.indexPath(), absent: "no index yet"},
		{label: "sources", path: opts.dir().Sources(), absent: "no index yet"},
		{label: "conversations", path: opts.episodePath(), absent: "none kept yet"},
		{label: "facts", path: opts.factsPath(), absent: "none recorded yet"},
		{label: "feedback", path: opts.feedbackPath(), absent: "none recorded yet"},
		{label: "changes", path: opts.changesPath(), absent: "none logged yet"},
		{label: "refresh", path: opts.dir().Refresh(), absent: "none recorded yet"},
		{label: "watermarks", path: opts.dir().State(), absent: "none recorded yet"},
		{label: "exclusions", path: opts.dir().Excluded(), absent: "nobody excluded yet"},
		{label: "self", path: opts.dir().Self(), absent: "no record tied to you yet"},
		{label: "marks", path: opts.dir().Stale(), absent: "no subject marked yet"},
		{label: "saved", path: opts.dir().Saved(), absent: "nothing saved yet"},
		{label: "history", path: opts.dir().History(), absent: "no question kept yet"},
		{label: "hosts", path: opts.dir().Hosts(), absent: "no host contacted yet"},
	}
}

// newVaultEncryptCmd rewrites the existing plain stores in their encrypted
// form. It covers everything beside the index too: the conversation store is
// where retained message text lives, and facts and votes name people and
// questions.
func newVaultEncryptCmd(opts *options) *cobra.Command {
	return &cobra.Command{
		Use:   "encrypt",
		Short: "Encrypt the existing plain stores in place",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			c, err := opts.codec()
			if err != nil {
				return err
			}
			if c == nil {
				return fmt.Errorf(
					"%w: no key configured; run `whotoask vault keygen` and set %s", ErrBadArgs, keyring.EnvKey)
			}
			w := cmd.ErrOrStderr()
			unlock, err := lockVault(opts)
			if err != nil {
				return err
			}
			defer unlock()
			if err := rewriteIndex(cmd, opts, w, c, "index is already encrypted"); err != nil {
				return err
			}
			if err := sealEpisodes(cmd, opts, w); err != nil {
				return err
			}
			if err := rewriteFacts(opts, w, c, "facts are already encrypted"); err != nil {
				return err
			}
			if err := rewriteFeedback(opts, w, c, "feedback is already encrypted"); err != nil {
				return err
			}
			if err := rewriteChanges(opts, w, c, "change log is already encrypted"); err != nil {
				return err
			}
			return rewriteRecords(opts, w, c, "already encrypted")
		},
	}
}

// newVaultDecryptCmd rewrites the encrypted stores back to plain JSON, needing
// the key that encrypted them.
func newVaultDecryptCmd(opts *options) *cobra.Command {
	return &cobra.Command{
		Use:   "decrypt",
		Short: "Decrypt the stores back to plain JSON",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			w := cmd.ErrOrStderr()
			unlock, err := lockVault(opts)
			if err != nil {
				return err
			}
			defer unlock()
			if err := rewriteIndex(cmd, opts, w, nil, "index is already plain JSON"); err != nil {
				return err
			}
			if err := openEpisodes(cmd, opts, w); err != nil {
				return err
			}
			if err := rewriteFacts(opts, w, nil, "facts are already plain JSON"); err != nil {
				return err
			}
			if err := rewriteFeedback(opts, w, nil, "feedback is already plain JSON"); err != nil {
				return err
			}
			if err := rewriteChanges(opts, w, nil, "change log is already plain JSON"); err != nil {
				return err
			}
			return rewriteRecords(opts, w, nil, "already plain JSON")
		},
	}
}

// lockVault takes the index lock for a whole vault run, so no index, refresh, or
// forget writes a store between the run's read of it and its write, and clears the
// temporary files a killed write left, which would stay as they were sealed or not.
// It refuses with ErrNoIndex, and creates nothing, when there is no index yet. The
// caller must not take the index lock again.
func lockVault(opts *options) (func(), error) {
	if _, err := os.Stat(opts.indexPath()); errors.Is(err, fs.ErrNotExist) {
		return nil, fmt.Errorf("%w: run `whotoask index` first", ErrNoIndex)
	}
	unlock, err := util.LockFile(opts.indexPath() + util.LockSuffix)
	if err != nil {
		return nil, err
	}
	if err := opts.dir().RemoveTemps(); err != nil {
		unlock()
		return nil, err
	}
	return unlock, nil
}

// rewriteIndex re-persists the index and its sources sidecar under codec: sealed
// when a codec is given, plain JSON when nil. The sidecar holds every record the
// index was built from, so both files are checked, and a run that stopped after
// one of them is finished rather than called done.
func rewriteIndex(cmd *cobra.Command, opts *options, w io.Writer, codec vault.Codec, already string) error {
	done := true
	for _, path := range []string{opts.indexPath(), opts.dir().Sources()} {
		enc, err := isEncryptedOnDisk(path)
		if errors.Is(err, fs.ErrNotExist) && path != opts.indexPath() {
			continue
		}
		if err != nil {
			return err
		}
		done = done && enc == (codec != nil)
	}
	if done {
		fmt.Fprintln(w, already)
		return nil
	}
	ix, err := opts.openIndex(cmd)
	if err != nil {
		return err
	}
	if err := unlockSources(cmd, opts, ix); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	if err := ix.Save(opts.indexPath(), index.WithCodec(codec)); err != nil {
		return err
	}
	fmt.Fprintf(w, "%s %s\n", rewriteVerb(codec), opts.indexPath())
	return nil
}

// unlockSources reads the sources sidecar into ix, asking for the passphrase when
// the sidecar alone is still sealed, as a decrypt that stopped halfway leaves it.
func unlockSources(cmd *cobra.Command, opts *options, ix *index.Index) error {
	err := opts.loadSources(ix)
	if !errors.Is(err, vault.ErrEncrypted) {
		return err
	}
	if err := refuseKeyModePrompt(opts.dir().Sources()); err != nil {
		return err
	}
	st, err := opts.store()
	if err != nil {
		return err
	}
	_, err = unlockAndLoad(cmd, opts, "Index passphrase", func(pc vault.Codec) (*index.Index, error) {
		return ix, st.WithCodec(pc).LoadSources(ix)
	})
	return err
}

// rewriteFacts re-persists an existing facts file under codec: sealed when a
// codec is given, plain JSON when nil. A decrypt that skipped it would strand
// the facts sealed after the user unsets the key, and an encrypt that skipped
// it would leave typed statements about people in plaintext beside the
// ciphertext index.
func rewriteFacts(opts *options, w io.Writer, codec vault.Codec, already string) error {
	enc, err := isEncryptedOnDisk(opts.factsPath())
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	if enc == (codec != nil) {
		fmt.Fprintln(w, already)
		return nil
	}
	store, err := opts.loadFacts()
	if err != nil {
		return err
	}
	if err := store.Rewrite(codec); err != nil {
		return err
	}
	fmt.Fprintf(w, "%s %s\n", rewriteVerb(codec), opts.factsPath())
	return nil
}

// rewriteFeedback re-persists an existing feedback file under codec, exactly
// as rewriteFacts does for facts. Votes are sealed on normal writes whenever a
// key is set, so leaving the file out of encrypt and decrypt is how they end
// up unreadable: sealed under a key the user has since unset, failing with a
// parse error instead of pointing at the key.
func rewriteFeedback(opts *options, w io.Writer, codec vault.Codec, already string) error {
	enc, err := isEncryptedOnDisk(opts.feedbackPath())
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	if enc == (codec != nil) {
		fmt.Fprintln(w, already)
		return nil
	}
	store, err := opts.loadFeedback()
	if err != nil {
		return err
	}
	if err := store.Rewrite(codec); err != nil {
		return err
	}
	fmt.Fprintf(w, "%s %s\n", rewriteVerb(codec), opts.feedbackPath())
	return nil
}

// rewriteChanges re-persists an existing change log under codec, exactly as
// rewriteFeedback does for votes. The log names everyone who joined or left,
// so an encrypt that skipped it would leave those names in plaintext, and a
// decrypt that skipped it would strand it sealed and fail the next index.
func rewriteChanges(opts *options, w io.Writer, codec vault.Codec, already string) error {
	enc, err := isEncryptedOnDisk(opts.changesPath())
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	if enc == (codec != nil) {
		fmt.Fprintln(w, already)
		return nil
	}
	st, err := opts.store()
	if err != nil {
		return err
	}
	if err := st.RewriteChanges(codec); err != nil {
		return err
	}
	fmt.Fprintf(w, "%s %s\n", rewriteVerb(codec), opts.changesPath())
	return nil
}

// rewriteRecords re-persists the refresh config, the watermarks, the exclusion list,
// the record tied to the user, the out-of-date marks, the pins, saved asks, and pages,
// the kept questions, and the host log under codec, each under the lock its own writes
// take. The first two name the repositories, projects, and sites a person reads, the
// list says who asked to be left out, the record says who sits at this Mac, the marks,
// saved items, and kept questions say what subjects and questions that person reads
// about, and the host log names the sites this Mac reached, so an encrypt that skipped
// them would leave them in plaintext, and a decrypt that skipped them would strand them
// sealed and fail the next index.
func rewriteRecords(opts *options, w io.Writer, codec vault.Codec, already string) error {
	st, err := opts.store()
	if err != nil {
		return err
	}
	// The exclusion list, the own record, and the marks have no lock of their own,
	// since forget and every fold read and write them under the index lock, which the
	// whole run holds.
	for _, rec := range []struct {
		path    string
		lock    string
		rewrite func(vault.Codec) error
	}{
		{opts.dir().Refresh(), opts.dir().Refresh(), st.RewriteInvocations},
		{opts.dir().State(), opts.dir().State(), st.RewriteState},
		{opts.dir().Excluded(), "", st.RewriteExclusions},
		{opts.dir().Self(), "", st.RewriteSelf},
		{opts.dir().Stale(), "", st.RewriteStale},
		{opts.dir().Saved(), opts.dir().Saved(), st.RewriteSaved},
		{opts.dir().History(), opts.dir().History(), st.RewriteHistory},
		{opts.dir().Hosts(), opts.dir().Hosts(), st.RewriteHosts},
	} {
		enc, err := isEncryptedOnDisk(rec.path)
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err != nil {
			return err
		}
		if enc == (codec != nil) {
			fmt.Fprintf(w, "%s is %s\n", filepath.Base(rec.path), already)
			continue
		}
		if err := rewriteLocked(rec.lock, codec, rec.rewrite); err != nil {
			return err
		}
		fmt.Fprintf(w, "%s %s\n", rewriteVerb(codec), rec.path)
	}
	return nil
}

// rewriteLocked runs rewrite under the lock every write of the file takes, the one
// beside path, so a scheduled refresh cannot change the file between the read and
// the write. A blank path is a file the index lock guards.
func rewriteLocked(path string, codec vault.Codec, rewrite func(vault.Codec) error) error {
	if path == "" {
		return rewrite(codec)
	}
	unlock, err := util.LockFile(path + util.LockSuffix)
	if err != nil {
		return err
	}
	defer unlock()
	return rewrite(codec)
}

// rewriteVerb names what a rewrite under codec did to a file.
func rewriteVerb(codec vault.Codec) string {
	if codec != nil {
		return "encrypted"
	}
	return "decrypted"
}

// sealEpisodes encrypts the conversation store when one exists and is still
// plain. It holds retained message text, so a key covering only the index
// would leave the more sensitive of the two files readable on a stolen disk.
func sealEpisodes(cmd *cobra.Command, opts *options, w io.Writer) error {
	enc, err := isEncryptedOnDisk(opts.episodePath())
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	if enc {
		fmt.Fprintln(w, "conversations are already encrypted")
		return nil
	}
	store, err := opts.openEpisodes(cmd)
	if err != nil {
		return err
	}
	if err := opts.saveEpisodes(store); err != nil {
		return err
	}
	fmt.Fprintf(w, "encrypted %s\n", opts.episodePath())
	return nil
}

// openEpisodes rewrites the conversation store as plain JSON, so decrypt leaves
// nothing sealed behind.
func openEpisodes(cmd *cobra.Command, opts *options, w io.Writer) error {
	enc, err := isEncryptedOnDisk(opts.episodePath())
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	if !enc {
		fmt.Fprintln(w, "conversations are already plain JSON")
		return nil
	}
	store, err := opts.openEpisodes(cmd)
	if err != nil {
		return err
	}
	if err := store.Save(opts.episodePath()); err != nil {
		return err
	}
	fmt.Fprintf(w, "decrypted %s\n", opts.episodePath())
	return nil
}

// diskState reports a store's state on disk for status: stateAbsent,
// stateEncrypted, or statePlain.
func diskState(path string) (string, error) {
	enc, err := isEncryptedOnDisk(path)
	if errors.Is(err, fs.ErrNotExist) {
		return stateAbsent, nil
	}
	if err != nil {
		return "", err
	}
	if enc {
		return stateEncrypted, nil
	}
	return statePlain, nil
}

// States a store can be in on disk, as vault status reports them.
const (
	// stateEncrypted marks a store sealed under the key.
	stateEncrypted = "encrypted"
	// statePlain marks a store written as plain JSON.
	statePlain = "plain"
	// stateAbsent marks a store that does not exist yet.
	stateAbsent = "absent"
)

// vaultStatus is the key and encryption state vault status reports.
type vaultStatus struct {
	// Key names where the key is configured from, and is empty when there is
	// none. It never holds the key itself.
	Key string `json:"key"`
	// Stores is each store's state on disk, in report order.
	Stores []storeState `json:"stores"`
}

// storeState is one store's line in vault status.
type storeState struct {
	// Store is the store's display name, e.g. "index".
	Store string `json:"store"`
	// State is encrypted, plain, or absent.
	State string `json:"state"`
	// Path is the store's file path.
	Path string `json:"path"`
	// absent is what the human report says when the file does not exist yet.
	absent string
}

// renderVaultStatus writes the vault status for a person.
func renderVaultStatus(w io.Writer, s vaultStatus) {
	if s.Key != "" {
		fmt.Fprintf(w, "key:           configured via %s\n", s.Key)
	} else {
		fmt.Fprintln(w, "key:           none (every store is written as plain JSON)")
	}
	for _, st := range s.Stores {
		state := st.State
		switch st.State {
		case statePlain:
			state = "plain JSON"
		case stateAbsent:
			state = st.absent
		}
		fmt.Fprintf(w, "%-14s %s (%s)\n", st.Store+":", state, st.Path)
	}
}

// isEncryptedOnDisk reports whether the file at path carries the vault prefix,
// reading only the prefix rather than the whole index.
func isEncryptedOnDisk(path string) (bool, error) {
	f, err := os.Open(path)
	if err != nil {
		return false, err
	}
	defer func() { _ = f.Close() }()
	buf := make([]byte, vault.MagicLen)
	n, err := io.ReadFull(f, buf)
	if errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	return vault.IsEncrypted(buf[:n]), nil
}
