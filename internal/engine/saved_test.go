package engine

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"
	"github.com/google/go-cmp/cmp/cmpopts"

	"github.com/dcadolph/whotoask/internal/vault"
)

// subjectPin returns a subject pin keyed and named by key.
func subjectPin(key string) Pin { return Pin{Kind: PinSubject, Key: key, Name: key} }

// pinGroups returns groups holding n subject pins each, named by names, with keys unique
// across every group.
func pinGroups(n int, names ...string) []PinGroup {
	groups := make([]PinGroup, 0, len(names))
	for gi, name := range names {
		g := PinGroup{Name: name}
		for i := range n {
			g.Pins = append(g.Pins, subjectPin(fmt.Sprintf("s%d-%d", gi, i)))
		}
		groups = append(groups, g)
	}
	return groups
}

// groupNames returns n group names.
func groupNames(n int) []string {
	names := make([]string, 0, n)
	for i := range n {
		names = append(names, fmt.Sprintf("g%d", i))
	}
	return names
}

// TestSavedPins verifies pins land in the default group, a second pin of the same thing
// changes nothing, moves and renames keep the order and drop an emptied group, a rename into
// an existing group merges, and every limit and bad name refuses without changing anything.
func TestSavedPins(t *testing.T) {
	t.Parallel()
	infra, ledger := subjectPin("infra"), subjectPin("ledger")
	channel := Pin{Kind: PinChannel, Key: "C024", Name: "infra"}
	tests := []struct {
		Want       error
		Start      []PinGroup
		Edit       func(r *SavedRecord) error
		WantGroups []PinGroup
	}{{ // Test 0: A pin with no group lands in the default group.
		Edit:       func(r *SavedRecord) error { return r.AddPin(infra, "") },
		WantGroups: []PinGroup{{Name: DefaultGroup, Pins: []Pin{infra}}},
	}, { // Test 1: The same pin twice, even into another group, is held once.
		Start:      []PinGroup{{Name: DefaultGroup, Pins: []Pin{infra}}},
		Edit:       func(r *SavedRecord) error { return r.AddPin(infra, "Work") },
		WantGroups: []PinGroup{{Name: DefaultGroup, Pins: []Pin{infra}}},
	}, { // Test 2: A channel name loses its "#" and a blank name reads as the key.
		Edit: func(r *SavedRecord) error {
			if err := r.AddPin(Pin{Kind: PinChannel, Key: "C024", Name: "#infra"}, ""); err != nil {
				return err
			}
			return r.AddPin(Pin{Kind: PinSubject, Key: "ledger"}, "pinned")
		},
		WantGroups: []PinGroup{{Name: DefaultGroup, Pins: []Pin{channel, ledger}}},
	}, { // Test 3: A subject and a channel with the same key are two pins.
		Start: []PinGroup{{Name: DefaultGroup, Pins: []Pin{infra}}},
		Edit:  func(r *SavedRecord) error { return r.AddPin(Pin{Kind: PinChannel, Key: "infra"}, "") },
		WantGroups: []PinGroup{{
			Name: DefaultGroup, Pins: []Pin{infra, {Kind: PinChannel, Key: "infra", Name: "infra"}},
		}},
	}, { // Test 4: A move to a new group makes it after the others.
		Start: []PinGroup{{Name: DefaultGroup, Pins: []Pin{infra, ledger}}},
		Edit:  func(r *SavedRecord) error { return r.MovePin(PinSubject, "infra", "Work") },
		WantGroups: []PinGroup{
			{Name: DefaultGroup, Pins: []Pin{ledger}}, {Name: "Work", Pins: []Pin{infra}},
		},
	}, { // Test 5: A move that empties a group drops it, and into an existing group appends.
		Start:      []PinGroup{{Name: DefaultGroup, Pins: []Pin{infra}}, {Name: "Work", Pins: []Pin{ledger}}},
		Edit:       func(r *SavedRecord) error { return r.MovePin(PinSubject, "infra", "work") },
		WantGroups: []PinGroup{{Name: "Work", Pins: []Pin{ledger, infra}}},
	}, { // Test 6: A move of a pin the record does not hold refuses.
		Start:      []PinGroup{{Name: DefaultGroup, Pins: []Pin{infra}}},
		Edit:       func(r *SavedRecord) error { return r.MovePin(PinChannel, "infra", "Work") },
		Want:       ErrBadArgs,
		WantGroups: []PinGroup{{Name: DefaultGroup, Pins: []Pin{infra}}},
	}, { // Test 7: A rename into an existing group merges onto its end.
		Start:      []PinGroup{{Name: DefaultGroup, Pins: []Pin{infra}}, {Name: "Work", Pins: []Pin{ledger}}},
		Edit:       func(r *SavedRecord) error { return r.RenameGroup("work", "PINNED") },
		WantGroups: []PinGroup{{Name: DefaultGroup, Pins: []Pin{infra, ledger}}},
	}, { // Test 8: A plain rename keeps the place and the pins.
		Start: []PinGroup{{Name: DefaultGroup, Pins: []Pin{infra}}, {Name: "Work", Pins: []Pin{ledger}}},
		Edit:  func(r *SavedRecord) error { return r.RenameGroup("Work", "  On call ") },
		WantGroups: []PinGroup{
			{Name: DefaultGroup, Pins: []Pin{infra}}, {Name: "On call", Pins: []Pin{ledger}},
		},
	}, { // Test 9: A rename of a group the record does not hold refuses.
		Start:      []PinGroup{{Name: DefaultGroup, Pins: []Pin{infra}}},
		Edit:       func(r *SavedRecord) error { return r.RenameGroup("Work", "Ops") },
		Want:       ErrBadArgs,
		WantGroups: []PinGroup{{Name: DefaultGroup, Pins: []Pin{infra}}},
	}, { // Test 10: A group name of 41 characters refuses.
		Edit: func(r *SavedRecord) error { return r.AddPin(infra, strings.Repeat("a", MaxGroupName+1)) },
		Want: ErrGroupName,
	}, { // Test 11: A group name with a line break refuses a rename.
		Start:      []PinGroup{{Name: DefaultGroup, Pins: []Pin{infra}}},
		Edit:       func(r *SavedRecord) error { return r.RenameGroup(DefaultGroup, "On\ncall") },
		Want:       ErrGroupName,
		WantGroups: []PinGroup{{Name: DefaultGroup, Pins: []Pin{infra}}},
	}, { // Test 12: Unpinning the last pin of a group drops the group.
		Start: []PinGroup{{Name: DefaultGroup, Pins: []Pin{infra}}},
		Edit: func(r *SavedRecord) error {
			if !r.RemovePin(PinSubject, "infra") || r.RemovePin(PinSubject, "infra") {
				return errors.New("RemovePin reported the wrong thing")
			}
			return nil
		},
	}, { // Test 13: A pin past the pin limit refuses.
		Start:      pinGroups(MaxPins/10, groupNames(10)...),
		Edit:       func(r *SavedRecord) error { return r.AddPin(infra, "") },
		Want:       ErrSavedLimit,
		WantGroups: pinGroups(MaxPins/10, groupNames(10)...),
	}, { // Test 14: A pin that would make a group past the group limit refuses.
		Start:      pinGroups(1, groupNames(MaxGroups)...),
		Edit:       func(r *SavedRecord) error { return r.AddPin(infra, "One more") },
		Want:       ErrSavedLimit,
		WantGroups: pinGroups(1, groupNames(MaxGroups)...),
	}, { // Test 15: A move into a new group past the group limit refuses.
		Start:      pinGroups(2, groupNames(MaxGroups)...),
		Edit:       func(r *SavedRecord) error { return r.MovePin(PinSubject, "s0-0", "One more") },
		Want:       ErrSavedLimit,
		WantGroups: pinGroups(2, groupNames(MaxGroups)...),
	}, { // Test 16: A move that empties its group may make a new one at the group limit.
		Start: pinGroups(1, groupNames(MaxGroups)...),
		Edit:  func(r *SavedRecord) error { return r.MovePin(PinSubject, "s0-0", "One more") },
		WantGroups: append(pinGroups(1, groupNames(MaxGroups)...)[1:],
			PinGroup{Name: "One more", Pins: []Pin{subjectPin("s0-0")}}),
	}, { // Test 17: A pin of a person refuses.
		Edit: func(r *SavedRecord) error { return r.AddPin(Pin{Kind: "person", Key: "a@x.com"}, "") },
		Want: ErrBadArgs,
	}}
	for testNum, test := range tests {
		t.Run(fmt.Sprintf("test %d", testNum), func(t *testing.T) {
			t.Parallel()
			r := &SavedRecord{Groups: test.Start}
			if err := test.Edit(r); !errors.Is(err, test.Want) {
				t.Fatalf("edit error = %v, want %v", err, test.Want)
			}
			if diff := cmp.Diff(test.WantGroups, r.Groups, cmpopts.EquateEmpty()); diff != "" {
				t.Errorf("groups mismatch (-want +got):\n%s", diff)
			}
		})
	}
}

// TestSavedAsks verifies a saved ask is kept in normal form, newest first, once ignoring
// case, and that the length and count limits refuse without changing anything.
func TestSavedAsks(t *testing.T) {
	t.Parallel()
	full := make([]string, 0, MaxAsks)
	for i := range MaxAsks {
		full = append(full, fmt.Sprintf("question %d", i))
	}
	long := strings.Repeat("a", MaxAskLen)
	tests := []struct {
		Want     error
		Start    []string
		Edit     func(r *SavedRecord) error
		WantAsks []string
	}{{ // Test 0: White space folds to the normal form.
		Edit:     func(r *SavedRecord) error { return r.AddAsk("  who   runs\tterraform \n") },
		WantAsks: []string{"who runs terraform"},
	}, { // Test 1: The same question ignoring case changes nothing.
		Start:    []string{"who runs terraform"},
		Edit:     func(r *SavedRecord) error { return r.AddAsk("Who Runs  TERRAFORM") },
		WantAsks: []string{"who runs terraform"},
	}, { // Test 2: The newest goes first.
		Start:    []string{"who runs terraform"},
		Edit:     func(r *SavedRecord) error { return r.AddAsk("who owns ledger") },
		WantAsks: []string{"who owns ledger", "who runs terraform"},
	}, { // Test 3: A question of 300 characters is kept.
		Edit:     func(r *SavedRecord) error { return r.AddAsk(long) },
		WantAsks: []string{long},
	}, { // Test 4: A question of 301 characters refuses.
		Edit: func(r *SavedRecord) error { return r.AddAsk(long + "a") },
		Want: ErrAskText,
	}, { // Test 5: A blank question refuses.
		Edit: func(r *SavedRecord) error { return r.AddAsk(" \t ") },
		Want: ErrAskText,
	}, { // Test 6: A question past the limit refuses.
		Start:    full,
		Edit:     func(r *SavedRecord) error { return r.AddAsk("one more") },
		Want:     ErrSavedLimit,
		WantAsks: full,
	}, { // Test 7: A question already held is not refused at the limit.
		Start:    full,
		Edit:     func(r *SavedRecord) error { return r.AddAsk("QUESTION 7") },
		WantAsks: full,
	}, { // Test 8: Removing ignores case and white space and reports what went.
		Start: []string{"who owns ledger", "who runs terraform"},
		Edit: func(r *SavedRecord) error {
			if !r.RemoveAsk(" WHO runs terraform") || r.RemoveAsk("who runs terraform") {
				return errors.New("RemoveAsk reported the wrong thing")
			}
			return nil
		},
		WantAsks: []string{"who owns ledger"},
	}}
	for testNum, test := range tests {
		t.Run(fmt.Sprintf("test %d", testNum), func(t *testing.T) {
			t.Parallel()
			r := &SavedRecord{Asks: append([]string(nil), test.Start...)}
			if err := test.Edit(r); !errors.Is(err, test.Want) {
				t.Fatalf("edit error = %v, want %v", err, test.Want)
			}
			if diff := cmp.Diff(test.WantAsks, r.Asks, cmpopts.EquateEmpty()); diff != "" {
				t.Errorf("asks mismatch (-want +got):\n%s", diff)
			}
		})
	}
}

// TestSavedPages verifies page ids, the name and note rules, edit and delete, adding and
// removing each kind of item, and the page and item limits.
func TestSavedPages(t *testing.T) {
	t.Parallel()
	first, err := NewPageID()
	if err != nil {
		t.Fatalf("NewPageID: %v", err)
	}
	second, err := NewPageID()
	if err != nil {
		t.Fatalf("NewPageID: %v", err)
	}
	if !validPageID(first) || first == second {
		t.Fatalf("page ids %q and %q are not two ids of 16 lowercase hex characters", first, second)
	}
	const id, other = "9f2c41d07a3be815", "0123456789abcdef"
	platform := Page{ID: id, Name: "Platform on call"}
	full := make([]Page, 0, MaxPages)
	for i := range MaxPages {
		full = append(full, Page{ID: fmt.Sprintf("%016x", i), Name: fmt.Sprintf("page %d", i)})
	}
	fullItems := Page{ID: id, Name: "Platform on call"}
	for i := range MaxPageItems {
		fullItems.Subjects = append(fullItems.Subjects, fmt.Sprintf("s%d", i))
	}
	tests := []struct {
		Want      error
		Start     []Page
		Edit      func(r *SavedRecord) error
		WantPages []Page
	}{{ // Test 0: A page is added with its name and note trimmed.
		Edit: func(r *SavedRecord) error {
			return r.AddPage(Page{ID: id, Name: " Platform on call ", Note: " What to read first. "})
		},
		WantPages: []Page{{ID: id, Name: "Platform on call", Note: "What to read first."}},
	}, { // Test 1: A blank name refuses.
		Edit: func(r *SavedRecord) error { return r.AddPage(Page{ID: id, Name: "  "}) },
		Want: ErrPageName,
	}, { // Test 2: A name of 81 characters refuses.
		Edit: func(r *SavedRecord) error {
			return r.AddPage(Page{ID: id, Name: strings.Repeat("a", MaxPageName+1)})
		},
		Want: ErrPageName,
	}, { // Test 3: A name with a line break refuses.
		Edit: func(r *SavedRecord) error { return r.AddPage(Page{ID: id, Name: "Platform\non call"}) },
		Want: ErrPageName,
	}, { // Test 4: A name another page holds, ignoring case, refuses.
		Start: []Page{platform},
		Edit: func(r *SavedRecord) error {
			return r.AddPage(Page{ID: other, Name: "PLATFORM ON CALL"})
		},
		Want:      ErrPageName,
		WantPages: []Page{platform},
	}, { // Test 5: A note of 2,001 characters refuses.
		Edit: func(r *SavedRecord) error {
			return r.AddPage(Page{ID: id, Name: "Platform", Note: strings.Repeat("a", MaxNote+1)})
		},
		Want: ErrBadArgs,
	}, { // Test 6: An id not of the page form refuses.
		Edit: func(r *SavedRecord) error { return r.AddPage(Page{ID: "XYZ", Name: "Platform"}) },
		Want: ErrBadArgs,
	}, { // Test 7: A page past the limit refuses.
		Start:     full,
		Edit:      func(r *SavedRecord) error { return r.AddPage(Page{ID: id, Name: "one more"}) },
		Want:      ErrSavedLimit,
		WantPages: full,
	}, { // Test 8: An edit renames the page and sets its note, and may keep its own name.
		Start: []Page{platform},
		Edit: func(r *SavedRecord) error {
			if err := r.EditPage(id, "PLATFORM on call", "Read this."); err != nil {
				return err
			}
			return r.EditPage(id, "Platform", "Read this first.")
		},
		WantPages: []Page{{ID: id, Name: "Platform", Note: "Read this first."}},
	}, { // Test 9: An edit to a name another page holds refuses.
		Start:     []Page{platform, {ID: other, Name: "Ledger"}},
		Edit:      func(r *SavedRecord) error { return r.EditPage(other, "platform on call", "") },
		Want:      ErrPageName,
		WantPages: []Page{platform, {ID: other, Name: "Ledger"}},
	}, { // Test 10: An edit of a page the record does not hold refuses.
		Edit: func(r *SavedRecord) error { return r.EditPage(id, "Platform", "") },
		Want: ErrUnknownPage,
	}, { // Test 11: A delete removes only that page and reports it.
		Start: []Page{platform, {ID: other, Name: "Ledger"}},
		Edit: func(r *SavedRecord) error {
			if !r.RemovePage(id) || r.RemovePage(id) {
				return errors.New("RemovePage reported the wrong thing")
			}
			return nil
		},
		WantPages: []Page{{ID: other, Name: "Ledger"}},
	}, { // Test 12: Each kind is added once in order, a channel losing its "#".
		Start: []Page{platform},
		Edit: func(r *SavedRecord) error {
			p, _ := r.Page(id)
			for _, it := range []struct {
				kind      PageItemKind
				key, name string
			}{
				{ItemSubject, "infra", ""}, {ItemSubject, "infra", ""}, {ItemSubject, "ledger", ""},
				{ItemChannel, "C024", "#infra"}, {ItemChannel, "C024", "infra"},
				{ItemAsk, " who  runs terraform", ""}, {ItemAsk, "WHO RUNS TERRAFORM", ""},
			} {
				if err := p.AddItem(it.kind, it.key, it.name); err != nil {
					return err
				}
			}
			return nil
		},
		WantPages: []Page{{
			ID: id, Name: "Platform on call", Subjects: []string{"infra", "ledger"},
			Channels: []PageChannel{{ID: "C024", Name: "infra"}}, Asks: []string{"who runs terraform"},
		}},
	}, { // Test 13: Each kind is removed and reports what went.
		Start: []Page{{
			ID: id, Name: "Platform on call", Subjects: []string{"infra", "ledger"},
			Channels: []PageChannel{{ID: "C024", Name: "infra"}}, Asks: []string{"who runs terraform"},
		}},
		Edit: func(r *SavedRecord) error {
			p, _ := r.Page(id)
			if !p.RemoveItem(ItemSubject, "infra") || !p.RemoveItem(ItemChannel, "C024") ||
				!p.RemoveItem(ItemAsk, "Who runs terraform") || p.RemoveItem(ItemSubject, "infra") ||
				p.RemoveItem("person", "ledger") {
				return errors.New("RemoveItem reported the wrong thing")
			}
			return nil
		},
		WantPages: []Page{{ID: id, Name: "Platform on call", Subjects: []string{"ledger"}}},
	}, { // Test 14: An unknown kind refuses.
		Start: []Page{platform},
		Edit: func(r *SavedRecord) error {
			p, _ := r.Page(id)
			return p.AddItem("person", "a@x.com", "")
		},
		Want:      ErrBadArgs,
		WantPages: []Page{platform},
	}, { // Test 15: An ask too long for a page refuses.
		Start: []Page{platform},
		Edit: func(r *SavedRecord) error {
			p, _ := r.Page(id)
			return p.AddItem(ItemAsk, strings.Repeat("a", MaxAskLen+1), "")
		},
		Want:      ErrAskText,
		WantPages: []Page{platform},
	}, { // Test 16: An item past the item limit refuses.
		Start: []Page{fullItems},
		Edit: func(r *SavedRecord) error {
			p, _ := r.Page(id)
			return p.AddItem(ItemChannel, "C024", "infra")
		},
		Want:      ErrSavedLimit,
		WantPages: []Page{fullItems},
	}}
	for testNum, test := range tests {
		t.Run(fmt.Sprintf("test %d", testNum), func(t *testing.T) {
			t.Parallel()
			r := &SavedRecord{}
			for _, p := range test.Start {
				p.Subjects = append([]string(nil), p.Subjects...)
				p.Channels = append([]PageChannel(nil), p.Channels...)
				p.Asks = append([]string(nil), p.Asks...)
				r.Pages = append(r.Pages, p)
			}
			if err := test.Edit(r); !errors.Is(err, test.Want) {
				t.Fatalf("edit error = %v, want %v", err, test.Want)
			}
			if diff := cmp.Diff(test.WantPages, r.Pages, cmpopts.EquateEmpty()); diff != "" {
				t.Errorf("pages mismatch (-want +got):\n%s", diff)
			}
		})
	}
}

// TestSavedSealed verifies the saved record is sealed under a codec and plain without one,
// that a rewrite seals and opens it, and that an update that changes nothing writes nothing.
func TestSavedSealed(t *testing.T) {
	t.Parallel()
	codec, err := vault.NewKeyCipher(bytes.Repeat([]byte{7}, 32))
	if err != nil {
		t.Fatalf("NewKeyCipher: %v", err)
	}
	dir := Dir(t.TempDir())
	plain := NewStore(dir, nil)
	if _, err := plain.UpdateSaved(func(r *SavedRecord) error {
		return r.AddPin(Pin{Kind: PinSubject, Key: "infra"}, "")
	}); err != nil {
		t.Fatalf("UpdateSaved: %v", err)
	}
	if _, err := plain.UpdateSaved(func(r *SavedRecord) error {
		r.RemoveAsk("nothing saved")
		return nil
	}); err != nil {
		t.Fatalf("no-op UpdateSaved: %v", err)
	}
	raw, _ := os.ReadFile(dir.Saved())
	if vault.IsEncrypted(raw) || !bytes.Contains(raw, []byte("infra")) {
		t.Fatalf("plain store wrote a sealed file: %s", raw)
	}
	if err := plain.RewriteSaved(codec); err != nil {
		t.Fatalf("RewriteSaved seal: %v", err)
	}
	raw, _ = os.ReadFile(dir.Saved())
	if !vault.IsEncrypted(raw) || bytes.Contains(raw, []byte("infra")) {
		t.Fatalf("rewrite did not seal: %s", raw)
	}
	if _, err := plain.LoadSaved(); !errors.Is(err, vault.ErrEncrypted) {
		t.Errorf("plain load of a sealed record error = %v, want %v", err, vault.ErrEncrypted)
	}
	sealed := plain.WithCodec(codec)
	if _, err := sealed.UpdateSaved(func(r *SavedRecord) error {
		return r.AddAsk("who runs plantedquestion")
	}); err != nil {
		t.Fatalf("sealed UpdateSaved: %v", err)
	}
	raw, _ = os.ReadFile(dir.Saved())
	if !vault.IsEncrypted(raw) || bytes.Contains(raw, []byte("plantedquestion")) {
		t.Fatalf("sealed update wrote plain text: %s", raw)
	}
	if err := sealed.RewriteSaved(nil); err != nil {
		t.Fatalf("RewriteSaved open: %v", err)
	}
	got, err := plain.LoadSaved()
	if err != nil {
		t.Fatalf("LoadSaved after open: %v", err)
	}
	want := &SavedRecord{
		Groups: []PinGroup{{Name: DefaultGroup, Pins: []Pin{subjectPin("infra")}}},
		Asks:   []string{"who runs plantedquestion"},
	}
	if diff := cmp.Diff(want, got, cmpopts.EquateEmpty()); diff != "" {
		t.Errorf("record mismatch (-want +got):\n%s", diff)
	}

	empty := NewStore(Dir(t.TempDir()), nil)
	if _, err := empty.UpdateSaved(func(r *SavedRecord) error {
		r.RemovePin(PinSubject, "infra")
		return nil
	}); err != nil {
		t.Fatalf("no-op UpdateSaved on an empty directory: %v", err)
	}
	if _, err := empty.UpdateSaved(func(r *SavedRecord) error {
		if err := r.AddAsk("who runs infra"); err != nil {
			return err
		}
		return ErrSavedLimit
	}); !errors.Is(err, ErrSavedLimit) {
		t.Fatalf("refused UpdateSaved error = %v, want %v", err, ErrSavedLimit)
	}
	if err := empty.RewriteSaved(codec); err != nil {
		t.Fatalf("RewriteSaved of a missing file: %v", err)
	}
	if _, err := os.Stat(empty.Dir().Saved()); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("an update that changed nothing created %s: %v", empty.Dir().Saved(), err)
	}
}

// TestForgetPersonDropsSavedAndHistory verifies the shared purge drops every pin, page
// subject, saved ask, page question, and history question that names the person, keeps
// everything else, and counts what went.
func TestForgetPersonDropsSavedAndHistory(t *testing.T) {
	t.Parallel()
	st := NewStore(Dir(t.TempDir()), nil)
	if err := st.SaveIndex(newSelfIndex()); err != nil {
		t.Fatalf("SaveIndex: %v", err)
	}
	const id = "9f2c41d07a3be815"
	channel := Pin{Kind: PinChannel, Key: "C024", Name: "infra"}
	if _, err := st.UpdateSaved(func(r *SavedRecord) error {
		for _, p := range []Pin{subjectPin("billing"), subjectPin("jane-roe"), channel} {
			if err := r.AddPin(p, ""); err != nil {
				return err
			}
		}
		if err := r.AddPin(subjectPin("Jane Roe"), "Work"); err != nil {
			return err
		}
		for _, q := range []string{
			"who runs billing", "ask jane about retries", "loop in jroe", "who knows ledger",
			"ask ann about ledger",
		} {
			if err := r.AddAsk(q); err != nil {
				return err
			}
		}
		if err := r.AddPage(Page{ID: id, Name: "Billing"}); err != nil {
			return err
		}
		p, _ := r.Page(id)
		for _, it := range []struct {
			kind PageItemKind
			key  string
		}{
			{ItemSubject, "billing"}, {ItemSubject, "jane-roe"}, {ItemChannel, "C024"},
			{ItemAsk, "is jane@x.com around"}, {ItemAsk, "where does roe sit"},
			{ItemAsk, "who runs billing"},
		} {
			if err := p.AddItem(it.kind, it.key, "infra"); err != nil {
				return err
			}
		}
		return nil
	}); err != nil {
		t.Fatalf("UpdateSaved: %v", err)
	}
	if _, err := st.UpdateHistory(func(r *HistoryRecord) error {
		for i, q := range []string{
			"who runs billing", "what is jane's team on", "cc jane@x.com on retries", "who knows ledger",
		} {
			r.Add(q, selfAt.Add(time.Duration(i)*time.Minute))
		}
		return nil
	}); err != nil {
		t.Fatalf("UpdateHistory: %v", err)
	}
	ix, err := st.LoadIndex()
	if err != nil {
		t.Fatalf("LoadIndex: %v", err)
	}
	if err := st.LoadSources(ix); err != nil {
		t.Fatalf("LoadSources: %v", err)
	}
	rep, err := st.ForgetPerson(ix, ix.FindPerson("jane@x.com"), nil)
	if err != nil {
		t.Fatalf("ForgetPerson: %v", err)
	}
	if rep.Saved != 7 || rep.History != 2 {
		t.Errorf("ForgetReport saved and history = %d and %d, want 7 and 2", rep.Saved, rep.History)
	}
	got, err := st.LoadSaved()
	if err != nil {
		t.Fatalf("LoadSaved: %v", err)
	}
	want := &SavedRecord{
		Groups: []PinGroup{{Name: DefaultGroup, Pins: []Pin{subjectPin("billing"), channel}}},
		Asks:   []string{"ask ann about ledger", "who knows ledger", "who runs billing"},
		Pages: []Page{{
			ID: id, Name: "Billing", Subjects: []string{"billing"},
			Channels: []PageChannel{{ID: "C024", Name: "infra"}}, Asks: []string{"who runs billing"},
		}},
	}
	if diff := cmp.Diff(want, got, cmpopts.EquateEmpty()); diff != "" {
		t.Errorf("saved mismatch (-want +got):\n%s", diff)
	}
	kept, err := st.LoadHistory()
	if err != nil {
		t.Fatalf("LoadHistory: %v", err)
	}
	wantKept := []HistoryEntry{
		{Question: "who knows ledger", At: selfAt.Add(3 * time.Minute)},
		{Question: "who runs billing", At: selfAt},
	}
	if diff := cmp.Diff(wantKept, kept.Entries); diff != "" {
		t.Errorf("history mismatch (-want +got):\n%s", diff)
	}
}
