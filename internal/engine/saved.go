package engine

import (
	"bytes"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/dcadolph/whotoask/internal/index"
	"github.com/dcadolph/whotoask/internal/util"
	"github.com/dcadolph/whotoask/internal/vault"
)

// Saved returns the path of the pins, saved asks, and pages the user keeps in the app.
func (d Dir) Saved() string { return filepath.Join(string(d), "saved.json") }

// PinKind is what a pin points at: a subject or a channel. There is no person pin.
type PinKind string

// The kinds a pin can be.
const (
	// PinSubject pins a subject by its name as the index holds it.
	PinSubject PinKind = "subject"
	// PinChannel pins a channel by its id.
	PinChannel PinKind = "channel"
)

// PageItemKind is what one item on a page is.
type PageItemKind string

// The kinds an item on a page can be.
const (
	// ItemSubject is a subject by its name as the index holds it.
	ItemSubject PageItemKind = "subject"
	// ItemChannel is a channel by its id and name.
	ItemChannel PageItemKind = "channel"
	// ItemAsk is a question, as normalized.
	ItemAsk PageItemKind = "ask"
)

// DefaultGroup is the group a pin goes in when it names none.
const DefaultGroup = "Pinned"

// The limits on what the saved record holds.
const (
	// MaxPins is the most pins the record holds across every group.
	MaxPins = 200
	// MaxGroups is the most pin groups the record holds.
	MaxGroups = 20
	// MaxGroupName is the longest group name, in characters.
	MaxGroupName = 40
	// MaxAsks is the most saved asks the record holds.
	MaxAsks = 100
	// MaxAskLen is the longest question a saved ask, a page, or history keeps, in characters.
	MaxAskLen = 300
	// MaxPages is the most pages the record holds.
	MaxPages = 100
	// MaxPageName is the longest page name, in characters.
	MaxPageName = 80
	// MaxNote is the longest page note, in characters.
	MaxNote = 2000
	// MaxPageItems is the most subjects, channels, and asks one page holds together.
	MaxPageItems = 300
)

// pageIDBytes is how many random bytes a page id is made from.
const pageIDBytes = 8

// Pin is one subject or channel pinned to Home and the owl.
type Pin struct {
	// Kind is a subject or a channel.
	Kind PinKind `json:"kind"`
	// Key is the subject's name as the index holds it, or the channel's id.
	Key string `json:"key"`
	// Name is the text the pin shows, kept so a pin still reads when its subject or channel is gone.
	Name string `json:"name"`
}

// PinGroup is a named run of pins in the order they were pinned.
type PinGroup struct {
	// Name is the group's name, unique among groups ignoring case.
	Name string `json:"name"`
	// Pins are the group's pins in the order they were pinned.
	Pins []Pin `json:"pins"`
}

// PageChannel is a channel on a page.
type PageChannel struct {
	// ID is the channel's id.
	ID string `json:"id"`
	// Name is the channel's name without "#".
	Name string `json:"name"`
}

// Page keeps subjects, channels, and asks together under a name the user picked.
type Page struct {
	// ID is 16 lowercase hex characters, the page's link.
	ID string `json:"id"`
	// Name is the page's name, unique among pages ignoring case.
	Name string `json:"name"`
	// Note says what the page is for.
	Note string `json:"note,omitempty"`
	// Subjects are subject names in the order they were added.
	Subjects []string `json:"subjects,omitempty"`
	// Channels are channels in the order they were added.
	Channels []PageChannel `json:"channels,omitempty"`
	// Asks are questions in the order they were added.
	Asks []string `json:"asks,omitempty"`
}

// SavedRecord holds the pins, saved asks, and pages the user keeps in the app. It holds
// subject and channel names and questions only, never a person, and no time. No ranking,
// count, or export reads it.
type SavedRecord struct {
	// Groups are the pin groups in the order they were made.
	Groups []PinGroup `json:"groups,omitempty"`
	// Asks are the saved questions, newest first.
	Asks []string `json:"asks,omitempty"`
	// Pages are the pages in the order they were made.
	Pages []Page `json:"pages,omitempty"`
}

// NormalizeAsk folds every run of white space in q to one space and trims the ends.
func NormalizeAsk(q string) string {
	return strings.Join(strings.Fields(q), " ")
}

// NewPageID returns a fresh page id: 16 lowercase hex characters from 8 random bytes.
func NewPageID() (string, error) {
	b := make([]byte, pageIDBytes)
	if _, err := rand.Read(b); err != nil {
		return "", fmt.Errorf("saved: page id: %w", err)
	}
	return hex.EncodeToString(b), nil
}

// validPageID reports whether id has the form NewPageID gives.
func validPageID(id string) bool {
	if len(id) != 2*pageIDBytes {
		return false
	}
	for _, r := range id {
		if (r < '0' || r > '9') && (r < 'a' || r > 'f') {
			return false
		}
	}
	return true
}

// savedLimit returns ErrSavedLimit worded for what is full.
func savedLimit(n int, what string) error {
	return fmt.Errorf("%w: WhoToAsk keeps %d %s at most", ErrSavedLimit, n, what)
}

// cleanName trims name and reports whether it is 1 to limit characters with no line break.
func cleanName(name string, limit int) (string, bool) {
	name = strings.TrimSpace(name)
	n := utf8.RuneCountInString(name)
	return name, n >= 1 && n <= limit && !strings.ContainsAny(name, "\r\n")
}

// cleanAsk normalizes q and refuses it with ErrAskText when it is blank or too long.
func cleanAsk(q string) (string, error) {
	q = NormalizeAsk(q)
	if n := utf8.RuneCountInString(q); n < 1 || n > MaxAskLen {
		return "", ErrAskText
	}
	return q, nil
}

// sameAsk reports whether two questions are the same once normalized, ignoring case.
func sameAsk(a, b string) bool {
	return strings.EqualFold(NormalizeAsk(a), NormalizeAsk(b))
}

// validPinKind reports whether kind is a kind a pin can be.
func validPinKind(kind PinKind) bool {
	return kind == PinSubject || kind == PinChannel
}

// pinCount returns how many pins the record holds across every group.
func (r *SavedRecord) pinCount() int {
	n := 0
	for _, g := range r.Groups {
		n += len(g.Pins)
	}
	return n
}

// findPin returns the group and position of the pin of kind and key, or -1 and -1.
func (r *SavedRecord) findPin(kind PinKind, key string) (int, int) {
	for gi, g := range r.Groups {
		for pi, p := range g.Pins {
			if p.Kind == kind && p.Key == key {
				return gi, pi
			}
		}
	}
	return -1, -1
}

// findGroup returns the position of the group named name ignoring case, or -1.
func (r *SavedRecord) findGroup(name string) int {
	return slices.IndexFunc(r.Groups, func(g PinGroup) bool { return strings.EqualFold(g.Name, name) })
}

// groupName cleans a group name, reading a blank one as DefaultGroup.
func groupName(group string) (string, error) {
	if strings.TrimSpace(group) == "" {
		return DefaultGroup, nil
	}
	name, ok := cleanName(group, MaxGroupName)
	if !ok {
		return "", ErrGroupName
	}
	return name, nil
}

// AddPin pins p to group, or to DefaultGroup when group is blank. A pin of the same kind and
// key already held anywhere changes nothing. A group that does not exist yet is made.
func (r *SavedRecord) AddPin(p Pin, group string) error {
	p.Key = strings.TrimSpace(p.Key)
	if !validPinKind(p.Kind) || p.Key == "" {
		return fmt.Errorf("%w: a pin is a subject or a channel", ErrBadArgs)
	}
	if p.Name = strings.TrimPrefix(strings.TrimSpace(p.Name), "#"); p.Name == "" {
		p.Name = p.Key
	}
	name, err := groupName(group)
	if err != nil {
		return err
	}
	if gi, _ := r.findPin(p.Kind, p.Key); gi >= 0 {
		return nil
	}
	if r.pinCount() >= MaxPins {
		return savedLimit(MaxPins, "pins")
	}
	if gi := r.findGroup(name); gi >= 0 {
		r.Groups[gi].Pins = append(r.Groups[gi].Pins, p)
		return nil
	}
	if len(r.Groups) >= MaxGroups {
		return savedLimit(MaxGroups, "pin groups")
	}
	r.Groups = append(r.Groups, PinGroup{Name: name, Pins: []Pin{p}})
	return nil
}

// RemovePin unpins the pin of kind and key from whatever group holds it, drops the group when
// it empties, and reports whether a pin went.
func (r *SavedRecord) RemovePin(kind PinKind, key string) bool {
	gi, pi := r.findPin(kind, strings.TrimSpace(key))
	if gi < 0 {
		return false
	}
	r.Groups[gi].Pins = slices.Delete(r.Groups[gi].Pins, pi, pi+1)
	if len(r.Groups[gi].Pins) == 0 {
		r.Groups = slices.Delete(r.Groups, gi, gi+1)
	}
	return true
}

// MovePin moves the pin of kind and key to the end of group, making the group when it does
// not exist. A group the move empties goes.
func (r *SavedRecord) MovePin(kind PinKind, key, group string) error {
	key = strings.TrimSpace(key)
	gi, pi := r.findPin(kind, key)
	if gi < 0 {
		return fmt.Errorf("%w: no such pin", ErrBadArgs)
	}
	name, err := groupName(group)
	if err != nil {
		return err
	}
	to := r.findGroup(name)
	if to == gi {
		return nil
	}
	if to < 0 {
		after := len(r.Groups)
		if len(r.Groups[gi].Pins) == 1 {
			after--
		}
		if after >= MaxGroups {
			return savedLimit(MaxGroups, "pin groups")
		}
	}
	p := r.Groups[gi].Pins[pi]
	r.RemovePin(kind, key)
	if to = r.findGroup(name); to >= 0 {
		r.Groups[to].Pins = append(r.Groups[to].Pins, p)
		return nil
	}
	r.Groups = append(r.Groups, PinGroup{Name: name, Pins: []Pin{p}})
	return nil
}

// RenameGroup renames the group from to to. Renaming into another group that exists merges
// the pins of from onto the end of it.
func (r *SavedRecord) RenameGroup(from, to string) error {
	gi := r.findGroup(strings.TrimSpace(from))
	if gi < 0 {
		return fmt.Errorf("%w: no such group", ErrBadArgs)
	}
	name, ok := cleanName(to, MaxGroupName)
	if !ok {
		return ErrGroupName
	}
	into := r.findGroup(name)
	if into < 0 || into == gi {
		r.Groups[gi].Name = name
		return nil
	}
	r.Groups[into].Pins = append(r.Groups[into].Pins, r.Groups[gi].Pins...)
	r.Groups = slices.Delete(r.Groups, gi, gi+1)
	return nil
}

// AddAsk saves q, normalized, ahead of every other saved ask. A question already saved,
// ignoring case, changes nothing.
func (r *SavedRecord) AddAsk(q string) error {
	q, err := cleanAsk(q)
	if err != nil {
		return err
	}
	if slices.ContainsFunc(r.Asks, func(a string) bool { return sameAsk(a, q) }) {
		return nil
	}
	if len(r.Asks) >= MaxAsks {
		return savedLimit(MaxAsks, "saved asks")
	}
	r.Asks = slices.Insert(r.Asks, 0, q)
	return nil
}

// RemoveAsk removes the saved ask that is the same as q and reports whether one went.
func (r *SavedRecord) RemoveAsk(q string) bool {
	before := len(r.Asks)
	r.Asks = slices.DeleteFunc(r.Asks, func(a string) bool { return sameAsk(a, q) })
	return len(r.Asks) != before
}

// checkPage cleans a page's name and note for the page with id, refusing a name another page
// holds ignoring case.
func (r *SavedRecord) checkPage(id, name, note string) (string, string, error) {
	name, ok := cleanName(name, MaxPageName)
	if !ok {
		return "", "", ErrPageName
	}
	if slices.ContainsFunc(r.Pages, func(p Page) bool {
		return p.ID != id && strings.EqualFold(p.Name, name)
	}) {
		return "", "", ErrPageName
	}
	note = strings.TrimSpace(note)
	if utf8.RuneCountInString(note) > MaxNote {
		return "", "", fmt.Errorf("%w: a page note holds %d characters at most", ErrBadArgs, MaxNote)
	}
	return name, note, nil
}

// AddPage adds p, whose id the caller made with NewPageID.
func (r *SavedRecord) AddPage(p Page) error {
	if !validPageID(p.ID) {
		return fmt.Errorf("%w: a page id is 16 lowercase hex characters", ErrBadArgs)
	}
	if _, ok := r.Page(p.ID); ok {
		return fmt.Errorf("%w: a page with that id exists", ErrBadArgs)
	}
	name, note, err := r.checkPage(p.ID, p.Name, p.Note)
	if err != nil {
		return err
	}
	if len(r.Pages) >= MaxPages {
		return savedLimit(MaxPages, "pages")
	}
	if len(p.Subjects)+len(p.Channels)+len(p.Asks) > MaxPageItems {
		return savedLimit(MaxPageItems, "items on a page")
	}
	p.Name, p.Note = name, note
	r.Pages = append(r.Pages, p)
	return nil
}

// EditPage gives the page with id a new name and note.
func (r *SavedRecord) EditPage(id, name, note string) error {
	p, ok := r.Page(id)
	if !ok {
		return ErrUnknownPage
	}
	name, note, err := r.checkPage(id, name, note)
	if err != nil {
		return err
	}
	p.Name, p.Note = name, note
	return nil
}

// RemovePage deletes the page with id and reports whether one went.
func (r *SavedRecord) RemovePage(id string) bool {
	before := len(r.Pages)
	r.Pages = slices.DeleteFunc(r.Pages, func(p Page) bool { return p.ID == id })
	return len(r.Pages) != before
}

// Page returns the page with id, for editing in place, and false when the record holds none.
func (r *SavedRecord) Page(id string) (*Page, bool) {
	for i := range r.Pages {
		if r.Pages[i].ID == id {
			return &r.Pages[i], true
		}
	}
	return nil, false
}

// itemCount returns how many subjects, channels, and asks the page holds together.
func (p *Page) itemCount() int {
	return len(p.Subjects) + len(p.Channels) + len(p.Asks)
}

// AddItem adds a subject by its name, a channel by its id and name, or a question to the end
// of the page. An item the page already holds changes nothing.
func (p *Page) AddItem(kind PageItemKind, key, name string) error {
	key = strings.TrimSpace(key)
	if key == "" {
		return fmt.Errorf("%w: a page item needs a key", ErrBadArgs)
	}
	switch kind {
	case ItemSubject:
		if slices.Contains(p.Subjects, key) {
			return nil
		}
	case ItemChannel:
		if slices.ContainsFunc(p.Channels, func(c PageChannel) bool { return c.ID == key }) {
			return nil
		}
	case ItemAsk:
		q, err := cleanAsk(key)
		if err != nil {
			return err
		}
		if slices.ContainsFunc(p.Asks, func(a string) bool { return sameAsk(a, q) }) {
			return nil
		}
		key = q
	default:
		return fmt.Errorf("%w: a page holds subjects, channels, and asks", ErrBadArgs)
	}
	if p.itemCount() >= MaxPageItems {
		return savedLimit(MaxPageItems, "items on a page")
	}
	switch kind {
	case ItemSubject:
		p.Subjects = append(p.Subjects, key)
	case ItemChannel:
		if name = strings.TrimPrefix(strings.TrimSpace(name), "#"); name == "" {
			name = key
		}
		p.Channels = append(p.Channels, PageChannel{ID: key, Name: name})
	case ItemAsk:
		p.Asks = append(p.Asks, key)
	}
	return nil
}

// RemoveItem takes the item of kind and key off the page and reports whether one went.
func (p *Page) RemoveItem(kind PageItemKind, key string) bool {
	key = strings.TrimSpace(key)
	switch kind {
	case ItemSubject:
		before := len(p.Subjects)
		p.Subjects = slices.DeleteFunc(p.Subjects, func(s string) bool { return s == key })
		return len(p.Subjects) != before
	case ItemChannel:
		before := len(p.Channels)
		p.Channels = slices.DeleteFunc(p.Channels, func(c PageChannel) bool { return c.ID == key })
		return len(p.Channels) != before
	case ItemAsk:
		before := len(p.Asks)
		p.Asks = slices.DeleteFunc(p.Asks, func(a string) bool { return sameAsk(a, key) })
		return len(p.Asks) != before
	}
	return false
}

// readSealed reads the record at path under codec into a new T. A missing file is an empty
// record. With a nil codec a sealed file returns an error matching vault.ErrEncrypted. Errors
// start with what.
func readSealed[T any](path string, codec vault.Codec, what string) (*T, error) {
	var r T
	raw, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return &r, nil
	}
	if err != nil {
		return nil, fmt.Errorf("%s: read %s: %w", what, path, err)
	}
	if codec == nil {
		codec = vault.Plain{}
	}
	if raw, err = codec.Decode(raw); err != nil {
		return nil, fmt.Errorf("%s: decode %s: %w", what, path, err)
	}
	if err := json.Unmarshal(raw, &r); err != nil {
		return nil, fmt.Errorf("%s: parse %s: %w", what, path, err)
	}
	return &r, nil
}

// writeSealed writes the encoded record raw to path atomically, sealed under codec when it is
// set. Errors start with what.
func writeSealed(path string, raw []byte, codec vault.Codec, what string) error {
	if codec != nil {
		var err error
		if raw, err = codec.Encode(raw); err != nil {
			return fmt.Errorf("%s: seal: %w", what, err)
		}
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return fmt.Errorf("%s: %w", what, err)
	}
	if err := util.WriteFileAtomic(path, raw, 0o600); err != nil {
		return fmt.Errorf("%s: write %s: %w", what, path, err)
	}
	return nil
}

// updateSealed loads the record at path under its own lock, runs edit, and writes the record
// back only when edit returned nil and the encoded bytes changed, so a no-op never creates
// the file. It returns the record as written, or as loaded when nothing changed.
func updateSealed[T any](path string, codec vault.Codec, what string, edit func(*T) error) (*T, error) {
	unlock, err := util.LockFile(path + util.LockSuffix)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", what, err)
	}
	defer unlock()
	r, err := readSealed[T](path, codec, what)
	if err != nil {
		return nil, err
	}
	before, err := json.Marshal(r)
	if err != nil {
		return nil, fmt.Errorf("%s: encode: %w", what, err)
	}
	if err := edit(r); err != nil {
		return nil, err
	}
	after, err := json.Marshal(r)
	if err != nil {
		return nil, fmt.Errorf("%s: encode: %w", what, err)
	}
	if bytes.Equal(before, after) {
		return r, nil
	}
	if err := writeSealed(path, after, codec, what); err != nil {
		return nil, err
	}
	return r, nil
}

// rewriteSealed re-persists the record at path, read under from, sealed under to. A missing
// file is left missing.
func rewriteSealed[T any](path string, from, to vault.Codec, what string) error {
	if _, err := os.Stat(path); errors.Is(err, os.ErrNotExist) {
		return nil
	}
	r, err := readSealed[T](path, from, what)
	if err != nil {
		return err
	}
	raw, err := json.Marshal(r)
	if err != nil {
		return fmt.Errorf("%s: encode: %w", what, err)
	}
	return writeSealed(path, raw, to, what)
}

// LoadSaved reads the pins, saved asks, and pages. A missing file is an empty record. It is
// sealed with the same codec as the index.
func (s *Store) LoadSaved() (*SavedRecord, error) {
	return readSealed[SavedRecord](s.dir.Saved(), s.codec, "saved")
}

// UpdateSaved runs edit on the saved record under the record's own lock and writes it back
// when edit succeeded and changed it. It never takes the index lock, so a long index or
// refresh never holds it up. It returns the record as written, or as loaded when nothing
// changed.
func (s *Store) UpdateSaved(edit func(*SavedRecord) error) (*SavedRecord, error) {
	return updateSealed(s.dir.Saved(), s.codec, "saved", edit)
}

// RewriteSaved re-persists the saved record under c, reading it with the store's codec, so a
// vault encrypt seals it and a decrypt opens it. A missing file is left missing.
func (s *Store) RewriteSaved(c vault.Codec) error {
	return rewriteSealed[SavedRecord](s.dir.Saved(), s.codec, c, "saved")
}

// ForgetSaved drops every pin and page subject keyed by one of a purged person's labels,
// compared in the form the index keys subjects by, and every saved ask and page question that
// names one of the person's terms. It returns how many items went. A missing file is left
// missing.
func (s *Store) ForgetSaved(labels []string, terms map[string]bool) (int, error) {
	set := canonicalLabels(labels)
	byLabel := func(key string) bool { return set[index.CanonicalTopic(key)] }
	byTerm := func(q string) bool { return namesTerms(q, terms) }
	removed := 0
	_, err := s.UpdateSaved(func(r *SavedRecord) error {
		removed = 0
		for gi := range r.Groups {
			before := len(r.Groups[gi].Pins)
			pins := r.Groups[gi].Pins
			r.Groups[gi].Pins = slices.DeleteFunc(pins, func(p Pin) bool { return byLabel(p.Key) })
			removed += before - len(r.Groups[gi].Pins)
		}
		r.Groups = slices.DeleteFunc(r.Groups, func(g PinGroup) bool { return len(g.Pins) == 0 })
		before := len(r.Asks)
		r.Asks = slices.DeleteFunc(r.Asks, byTerm)
		removed += before - len(r.Asks)
		for i := range r.Pages {
			p := &r.Pages[i]
			before := p.itemCount()
			p.Subjects = slices.DeleteFunc(p.Subjects, byLabel)
			p.Asks = slices.DeleteFunc(p.Asks, byTerm)
			removed += before - p.itemCount()
		}
		return nil
	})
	if err != nil {
		return 0, err
	}
	return removed, nil
}
