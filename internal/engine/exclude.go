package engine

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/dcadolph/whotoask/internal/index"
	"github.com/dcadolph/whotoask/internal/util"
	"github.com/dcadolph/whotoask/internal/vault"
)

// excludeSaltLen is how many random bytes key the hashes on the exclusion list.
const excludeSaltLen = 32

// Excluded returns the exclusion list path: the people forget removed, kept
// as salted hashes so a later index leaves them out.
func (d Dir) Excluded() string { return filepath.Join(string(d), "excluded.json") }

// Exclusions is the lasting exclusion list. It holds one group of hashes per
// person forget removed, each an HMAC-SHA256 of one identifier or full name under
// a random per-install salt, so the file names nobody in the clear.
type Exclusions struct {
	// salt keys every hash. It is empty until the first person is listed.
	salt []byte
	// people holds one sorted group of hex hashes per listed person.
	people [][]string
}

// exclusionsFile is the JSON shape of the exclusion list on disk.
type exclusionsFile struct {
	// Salt is the base64 salt every hash is keyed with.
	Salt string `json:"salt"`
	// People holds one sorted group of hex hashes per listed person.
	People [][]string `json:"people"`
}

// Len returns how many people are on the list.
func (e *Exclusions) Len() int {
	if e == nil {
		return 0
	}
	return len(e.people)
}

// Add lists one person under every identifier in ids. When any of them is
// already listed, the new hashes join that person's group rather than start a
// second one, so the count stays a count of people. Blank identifiers are
// skipped, and a call with none changes nothing. The person's full names in names
// are listed too, in the form index.NameKey gives, so a manager column that gives
// them by name is recognized. A shared name never joins two people into one.
func (e *Exclusions) Add(ids []string, names ...string) error {
	if len(e.salt) == 0 {
		e.salt = make([]byte, excludeSaltLen)
		if _, err := rand.Read(e.salt); err != nil {
			return fmt.Errorf("exclusion list: salt: %w", err)
		}
	}
	var hashes []string
	for _, id := range ids {
		hashes = append(hashes, e.hashes(id)...)
	}
	if len(hashes) == 0 {
		return nil
	}
	// Only what was passed in matches. A group taken in brings its name along, and
	// matching on that would join a namesake who is listed on their own.
	given := slices.Clone(hashes)
	kept := make([][]string, 0, len(e.people)+1)
	for _, group := range e.people {
		if slices.ContainsFunc(group, func(h string) bool { return slices.Contains(given, h) }) {
			hashes = append(hashes, group...)
			continue
		}
		kept = append(kept, group)
	}
	for _, name := range names {
		hashes = append(hashes, e.hashes(index.NameKey(name))...)
	}
	slices.Sort(hashes)
	e.people = append(kept, slices.Compact(hashes))
	slices.SortFunc(e.people, func(a, b []string) int { return strings.Compare(a[0], b[0]) })
	return nil
}

// Allow takes the person id names off the list, every identifier they were
// listed under with it, and reports whether anyone was listed under it.
func (e *Exclusions) Allow(id string) bool {
	hashes := e.hashes(id)
	if len(hashes) == 0 {
		return false
	}
	for i, group := range e.people {
		if slices.ContainsFunc(group, func(h string) bool { return slices.Contains(hashes, h) }) {
			e.people = slices.Delete(e.people, i, i+1)
			return true
		}
	}
	return false
}

// Matcher returns a function reporting whether an identifier is on the list.
// It folds the identifier as a purge does, trimmed and lowercased and, for an
// address, normalized as an email, and remembers each answer, since one channel
// can name the same members many times over. It returns nil when nobody is
// listed, so a caller skips the filter entirely.
func (e *Exclusions) Matcher() func(string) bool {
	if e.Len() == 0 {
		return nil
	}
	listed := make(map[string]bool)
	for _, group := range e.people {
		for _, h := range group {
			listed[h] = true
		}
	}
	seen := make(map[string]bool)
	return func(id string) bool {
		if hit, ok := seen[id]; ok {
			return hit
		}
		hit := slices.ContainsFunc(e.hashes(id), func(h string) bool { return listed[h] })
		seen[id] = hit
		return hit
	}
}

// hashes returns the hex hashes of every folded form of id under the salt:
// trimmed and lowercased, and normalized as an email when it holds an @. A
// blank id, or a list with no salt yet, has none.
func (e *Exclusions) hashes(id string) []string {
	id = strings.ToLower(strings.TrimSpace(id))
	if id == "" || len(e.salt) == 0 {
		return nil
	}
	forms := []string{id}
	if strings.Contains(id, "@") {
		if norm := util.NormalizeEmail(id); norm != "" && norm != id {
			forms = append(forms, norm)
		}
	}
	out := make([]string, 0, len(forms))
	for _, f := range forms {
		mac := hmac.New(sha256.New, e.salt)
		mac.Write([]byte(f))
		out = append(out, hex.EncodeToString(mac.Sum(nil)))
	}
	return out
}

// readExclusions reads the exclusion list at path under codec. A missing file
// is an empty list. With a nil codec a sealed file returns an error matching
// vault.ErrEncrypted, so the caller can point at the key.
func readExclusions(path string, codec vault.Codec) (*Exclusions, error) {
	raw, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return &Exclusions{}, nil
	}
	if err != nil {
		return nil, fmt.Errorf("exclusion list: read %s: %w", path, err)
	}
	if codec == nil {
		codec = vault.Plain{}
	}
	if raw, err = codec.Decode(raw); err != nil {
		return nil, fmt.Errorf("exclusion list: decode %s: %w", path, err)
	}
	var f exclusionsFile
	if err := json.Unmarshal(raw, &f); err != nil {
		return nil, fmt.Errorf("exclusion list: parse %s: %w", path, err)
	}
	salt, err := base64.StdEncoding.DecodeString(f.Salt)
	if err != nil {
		return nil, fmt.Errorf("exclusion list: parse %s: salt: %w", path, err)
	}
	if len(f.People) > 0 && len(salt) == 0 {
		return nil, fmt.Errorf("exclusion list: parse %s: hashes with no salt", path)
	}
	return &Exclusions{salt: salt, people: f.People}, nil
}

// writeExclusions writes the exclusion list to path atomically, sealed under
// codec when it is set.
func writeExclusions(path string, e *Exclusions, codec vault.Codec) error {
	people := e.people
	if people == nil {
		people = [][]string{}
	}
	raw, err := json.Marshal(exclusionsFile{Salt: base64.StdEncoding.EncodeToString(e.salt), People: people})
	if err != nil {
		return fmt.Errorf("exclusion list: encode: %w", err)
	}
	if codec != nil {
		if raw, err = codec.Encode(raw); err != nil {
			return fmt.Errorf("exclusion list: seal: %w", err)
		}
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return fmt.Errorf("exclusion list: %w", err)
	}
	if err := util.WriteFileAtomic(path, raw, 0o600); err != nil {
		return fmt.Errorf("exclusion list: write %s: %w", path, err)
	}
	return nil
}

// LoadExclusions reads the exclusion list. A missing file is an empty list. It
// is sealed with the same codec as the index, since even hashed it says who
// asked to be left out.
func (s *Store) LoadExclusions() (*Exclusions, error) {
	return readExclusions(s.dir.Excluded(), s.codec)
}

// SaveExclusions writes the exclusion list under the store's codec.
func (s *Store) SaveExclusions(e *Exclusions) error {
	return writeExclusions(s.dir.Excluded(), e, s.codec)
}

// RewriteExclusions re-persists an existing exclusion list under c, reading it
// with the store's codec, so a vault encrypt seals it and a decrypt opens it. A
// missing list is left missing.
func (s *Store) RewriteExclusions(c vault.Codec) error {
	if _, err := os.Stat(s.dir.Excluded()); errors.Is(err, os.ErrNotExist) {
		return nil
	}
	e, err := s.LoadExclusions()
	if err != nil {
		return err
	}
	return writeExclusions(s.dir.Excluded(), e, c)
}

// Exclude lists one person under every identifier in ids and every full name in
// names, so every later index leaves them out. It refuses with ErrSample when the directory holds sample
// data, as every other write into it does. The caller holds the index lock.
func (s *Store) Exclude(ids []string, names ...string) error {
	loadedAt, err := s.LoadSample()
	if err != nil {
		return err
	}
	if !loadedAt.IsZero() {
		return ErrSample
	}
	e, err := s.LoadExclusions()
	if err != nil {
		return err
	}
	if err := e.Add(ids, names...); err != nil {
		return err
	}
	return s.SaveExclusions(e)
}

// Allow takes the person listed under id off the exclusion list and reports
// whether anyone was. A missing list is left missing. The caller holds the index
// lock.
func (s *Store) Allow(id string) (bool, error) {
	if _, err := os.Stat(s.dir.Excluded()); errors.Is(err, os.ErrNotExist) {
		return false, nil
	}
	e, err := s.LoadExclusions()
	if err != nil {
		return false, err
	}
	if !e.Allow(id) {
		return false, nil
	}
	return true, s.SaveExclusions(e)
}
