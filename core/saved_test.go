package core

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"

	"github.com/dcadolph/whotoask/internal/connector"
	"github.com/dcadolph/whotoask/internal/engine"
	"github.com/dcadolph/whotoask/internal/index"
	"github.com/dcadolph/whotoask/internal/model"
	"github.com/dcadolph/whotoask/internal/resolve"
)

// openDemo opens a plain data directory holding the simulated company and returns the handle
// and the directory.
func openDemo(t *testing.T) (*Handle, string) {
	t.Helper()
	dir := newTestDataDir(t, nil)
	h, err := Open(dir, "")
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	return h, dir
}

// foldedSubject returns a scored subject of h's index with at least one name folded into it.
func foldedSubject(t *testing.T, h *Handle) resolve.TopicRisk {
	t.Helper()
	for _, tr := range resolve.Risk(h.current().eng.Index(), 0) {
		if len(tr.Includes) > 0 {
			return tr
		}
	}
	t.Fatal("the sample holds no subject with a folded name")
	return resolve.TopicRisk{}
}

// channelID returns the id of the channel named name in h's index.
func channelID(t *testing.T, h *Handle, name string) string {
	t.Helper()
	for _, ch := range sortedChannels(h.current().eng.Index()) {
		if ch.Name == name {
			return string(ch.ID)
		}
	}
	t.Fatalf("the sample holds no channel named %s", name)
	return ""
}

// decodeSaved decodes raw as Saved returns it.
func decodeSaved(t *testing.T, raw string) savedView {
	t.Helper()
	var v savedView
	decodeStrict(t, raw, &v)
	return v
}

// decodePage decodes raw as Page returns it.
func decodePage(t *testing.T, raw string) pageView {
	t.Helper()
	var v pageView
	decodeStrict(t, raw, &v)
	return v
}

// wantNoSavedFile fails when the saved record exists in dir.
func wantNoSavedFile(t *testing.T, dir string) {
	t.Helper()
	if _, err := os.Stat(engine.Dir(dir).Saved()); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("a refused write left %s: %v", engine.Dir(dir).Saved(), err)
	}
}

// newPersonSubjectDataDir saves an index where a person's id, a plain handle, is also a subject
// somebody else is on record for, so a pin or page item of that subject would name the person.
func newPersonSubjectDataDir(t *testing.T) string {
	t.Helper()
	ix := index.New()
	ix.Build([]connector.Record{
		{Kind: connector.KindPerson, Source: "json", PersonID: "jroe", Name: "Jo Roe", Topics: []string{"billing"}},
		{Kind: connector.KindPerson, Source: "git", Name: "Bo Ray", Email: "bo@x.com",
			Topics: []string{"jroe", "jroe", "billing"}},
	})
	ix.Canonicalize()
	dir := t.TempDir()
	if err := engine.NewStore(engine.Dir(dir), nil).SaveIndex(ix); err != nil {
		t.Fatalf("SaveIndex: %v", err)
	}
	return dir
}

// TestHandleSaved verifies Saved on an unopened handle, on a directory with no index, where
// every pin reads as not present, and on the demo company, where a pin by a folded name reads
// as its subject, a channel gone keeps its name, and pages list by name ignoring case.
func TestHandleSaved(t *testing.T) {
	t.Parallel()
	if _, err := (&Handle{}).Saved(); !errors.Is(err, errNotOpen) {
		t.Errorf("Saved on an unopened handle error = %v, want %v", err, errNotOpen)
	}
	bare, err := Open(filepath.Join(t.TempDir(), "data"), "")
	if err != nil {
		t.Fatalf("Open with no index: %v", err)
	}
	raw, err := bare.Saved()
	if err != nil {
		t.Fatalf("Saved with no index: %v", err)
	}
	if raw != `{"groups":[],"asks":[],"pages":[]}` {
		t.Errorf("Saved with nothing saved = %s, want every list present and empty", raw)
	}
	if _, err := bare.store.UpdateSaved(func(r *engine.SavedRecord) error {
		return r.AddPin(engine.Pin{Kind: engine.PinSubject, Key: "infra"}, "")
	}); err != nil {
		t.Fatalf("plant: %v", err)
	}
	if raw, err = bare.Saved(); err != nil {
		t.Fatalf("Saved with no index: %v", err)
	}
	want := savedView{
		Groups: []pinGroupView{{
			Name: engine.DefaultGroup, Pins: []pinRow{{Kind: engine.PinSubject, Key: "infra", Name: "infra"}},
		}},
		Asks: []string{}, Pages: []pageRef{},
	}
	if diff := cmp.Diff(want, decodeSaved(t, raw)); diff != "" {
		t.Errorf("Saved with no index mismatch (-want +got):\n%s", diff)
	}

	h, _ := openDemo(t)
	folded := foldedSubject(t, h)
	if _, err := h.store.UpdateSaved(func(r *engine.SavedRecord) error {
		for _, pin := range []engine.Pin{
			{Kind: engine.PinSubject, Key: folded.Includes[0]},
			{Kind: engine.PinChannel, Key: "C-GONE", Name: "retired"},
		} {
			if err := r.AddPin(pin, ""); err != nil {
				return err
			}
		}
		for i, name := range []string{"beta", "Alpha", "gamma"} {
			if err := r.AddPage(engine.Page{ID: fmt.Sprintf("%016x", 3-i), Name: name}); err != nil {
				return err
			}
		}
		return r.AddAsk("who runs terraform")
	}); err != nil {
		t.Fatalf("plant: %v", err)
	}
	if raw, err = h.Saved(); err != nil {
		t.Fatalf("Saved: %v", err)
	}
	want = savedView{
		Groups: []pinGroupView{{Name: engine.DefaultGroup, Pins: []pinRow{
			{Kind: engine.PinSubject, Key: folded.Includes[0], Name: folded.Topic, Present: true},
			{Kind: engine.PinChannel, Key: "C-GONE", Name: "retired"},
		}}},
		Asks: []string{"who runs terraform"},
		Pages: []pageRef{
			{ID: "0000000000000002", Name: "Alpha"}, {ID: "0000000000000003", Name: "beta"},
			{ID: "0000000000000001", Name: "gamma"},
		},
	}
	if diff := cmp.Diff(want, decodeSaved(t, raw)); diff != "" {
		t.Errorf("Saved mismatch (-want +got):\n%s", diff)
	}
}

// TestHandlePin verifies a pin by a folded subject name stores the subject, a channel pins by
// id or name once, moves and renames reach the record, and every refusal writes nothing: a
// person, team, or area kind, an unknown subject or channel, a subject that names a person, a
// bad group name, and a directory with no index.
func TestHandlePin(t *testing.T) {
	t.Parallel()
	bare, err := Open(filepath.Join(t.TempDir(), "data"), "")
	if err != nil {
		t.Fatalf("Open with no index: %v", err)
	}
	if _, err := bare.Pin("subject", "infra", ""); !errors.Is(err, errNoIndex) {
		t.Errorf("Pin with no index error = %v, want %v", err, errNoIndex)
	}

	personDir := newPersonSubjectDataDir(t)
	ph, err := Open(personDir, "")
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	if _, err := ph.Subject("jroe"); err != nil {
		t.Fatalf("the person's handle is not a subject, so the test proves nothing: %v", err)
	}
	if _, err := ph.Pin("subject", "jroe", ""); !errors.Is(err, engine.ErrNamesPerson) {
		t.Errorf("Pin of a subject naming a person error = %v, want %v", err, engine.ErrNamesPerson)
	}

	h, dir := openDemo(t)
	folded := foldedSubject(t, h)
	infra := channelID(t, h, "infra")
	refusals := []struct {
		Kind, Key, Group string
		Want             error
		WantText         string
	}{
		{Kind: "person", Key: "angela@example.com", Want: engine.ErrBadArgs},
		{Kind: "team", Key: "payments", Want: engine.ErrBadArgs},
		{Kind: "area", Key: "infra", Want: engine.ErrBadArgs},
		{Kind: "subject", Key: "nosuchsubject", WantText: "unknown subject"},
		{Kind: "channel", Key: "nosuchchannel", WantText: "unknown channel"},
		{Kind: "subject", Key: folded.Topic, Group: strings.Repeat("a", engine.MaxGroupName+1), Want: engine.ErrGroupName},
		{Kind: "subject", Key: folded.Topic, Group: "On\ncall", Want: engine.ErrGroupName},
	}
	for testNum, test := range refusals {
		_, err := h.Pin(test.Kind, test.Key, test.Group)
		if test.Want != nil && !errors.Is(err, test.Want) || err == nil ||
			test.WantText != "" && !strings.Contains(err.Error(), test.WantText) {
			t.Errorf("test %d: Pin(%q, %q) error = %v, want %v %q", testNum, test.Kind, test.Key, err,
				test.Want, test.WantText)
		}
	}
	wantNoSavedFile(t, dir)
	wantNoSavedFile(t, personDir)

	subject := pinRow{Kind: engine.PinSubject, Key: folded.Topic, Name: folded.Topic, Present: true}
	channel := pinRow{Kind: engine.PinChannel, Key: infra, Name: "infra", Present: true}
	steps := []struct {
		Call       func() (string, error)
		WantGroups []pinGroupView
	}{{ // Test 0: A subject by a folded name pins the subject.
		Call:       func() (string, error) { return h.Pin("subject", folded.Includes[0], "") },
		WantGroups: []pinGroupView{{Name: engine.DefaultGroup, Pins: []pinRow{subject}}},
	}, { // Test 1: A channel by name with a leading #.
		Call:       func() (string, error) { return h.Pin("channel", "#infra", "") },
		WantGroups: []pinGroupView{{Name: engine.DefaultGroup, Pins: []pinRow{subject, channel}}},
	}, { // Test 2: The same channel by id into another group changes nothing.
		Call:       func() (string, error) { return h.Pin("channel", infra, "Work") },
		WantGroups: []pinGroupView{{Name: engine.DefaultGroup, Pins: []pinRow{subject, channel}}},
	}, { // Test 3: A move makes a group.
		Call: func() (string, error) { return h.MovePin("subject", folded.Topic, "Work") },
		WantGroups: []pinGroupView{
			{Name: engine.DefaultGroup, Pins: []pinRow{channel}}, {Name: "Work", Pins: []pinRow{subject}},
		},
	}, { // Test 4: A rename into an existing group merges.
		Call:       func() (string, error) { return h.RenameGroup("work", "pinned") },
		WantGroups: []pinGroupView{{Name: engine.DefaultGroup, Pins: []pinRow{channel, subject}}},
	}, { // Test 5: Unpin takes the pin off.
		Call:       func() (string, error) { return h.Unpin("channel", infra) },
		WantGroups: []pinGroupView{{Name: engine.DefaultGroup, Pins: []pinRow{subject}}},
	}}
	for testNum, step := range steps {
		raw, err := step.Call()
		if err != nil {
			t.Fatalf("test %d: %v", testNum, err)
		}
		if diff := cmp.Diff(step.WantGroups, decodeSaved(t, raw).Groups); diff != "" {
			t.Errorf("test %d: groups mismatch (-want +got):\n%s", testNum, diff)
		}
	}
	for testNum, call := range []func() (string, error){
		func() (string, error) { return h.MovePin("subject", "nosuchsubject", "Work") },
		func() (string, error) { return h.RenameGroup("nosuchgroup", "Work") },
		func() (string, error) { return h.Unpin("person", "angela@example.com") },
		func() (string, error) { return h.MovePin("team", "payments", "Work") },
	} {
		if _, err := call(); !errors.Is(err, engine.ErrBadArgs) {
			t.Errorf("refusal %d error = %v, want %v", testNum, err, engine.ErrBadArgs)
		}
	}
}

// TestHandleSaveAsk verifies every way a question can name a person is refused and writes
// nothing, a subject question is kept in normal form once, and UnsaveAsk takes it off.
func TestHandleSaveAsk(t *testing.T) {
	t.Parallel()
	h, dir := openDemo(t)
	refusals := []struct {
		Question string
		Want     error
	}{
		{"Angela Malone", engine.ErrNamesPerson},
		{"is angela around today", engine.ErrNamesPerson},
		{"where does malone sit", engine.ErrNamesPerson},
		{"send it to angela@example.com", engine.ErrNamesPerson},
		{"what is angela's team on", engine.ErrNamesPerson},
		{"ask kevin about retries", engine.ErrNamesPerson},
		{"  ", engine.ErrAskText},
		{strings.Repeat("a", engine.MaxAskLen+1), engine.ErrAskText},
	}
	for testNum, test := range refusals {
		if _, err := h.SaveAsk(test.Question); !errors.Is(err, test.Want) {
			t.Errorf("test %d: SaveAsk(%q) error = %v, want %v", testNum, test.Question, err, test.Want)
		}
	}
	wantNoSavedFile(t, dir)
	if _, err := (&Handle{}).SaveAsk("who runs terraform"); !errors.Is(err, errNotOpen) {
		t.Errorf("SaveAsk on an unopened handle error = %v, want %v", err, errNotOpen)
	}
	for _, q := range []string{"who  runs terraform ", "WHO RUNS TERRAFORM", "who knows billing retries"} {
		if _, err := h.SaveAsk(q); err != nil {
			t.Fatalf("SaveAsk(%q): %v", q, err)
		}
	}
	raw, err := h.Saved()
	if err != nil {
		t.Fatalf("Saved: %v", err)
	}
	if diff := cmp.Diff([]string{"who knows billing retries", "who runs terraform"}, decodeSaved(t, raw).Asks); diff != "" {
		t.Errorf("asks mismatch (-want +got):\n%s", diff)
	}
	if raw, err = h.UnsaveAsk("Who runs terraform"); err != nil {
		t.Fatalf("UnsaveAsk: %v", err)
	}
	if diff := cmp.Diff([]string{"who knows billing retries"}, decodeSaved(t, raw).Asks); diff != "" {
		t.Errorf("asks after UnsaveAsk mismatch (-want +got):\n%s", diff)
	}
}

// TestHandlePages verifies a page is made, edited, filled with each kind, emptied, and deleted,
// that a subject or channel the index holds no more reads as not present with no heading,
// topic, or link, and that every refusal leaves the page as it was.
func TestHandlePages(t *testing.T) {
	t.Parallel()
	h, dir := openDemo(t)
	folded := foldedSubject(t, h)
	infra := channelID(t, h, "infra")
	ix := h.current().eng.Index()
	ch := ix.Graph.Channels[model.ID(infra)]
	for testNum, test := range []struct {
		Name, Note string
		Want       error
	}{
		{Name: "  ", Want: engine.ErrPageName},
		{Name: strings.Repeat("a", engine.MaxPageName+1), Want: engine.ErrPageName},
		{Name: "Platform", Note: strings.Repeat("a", engine.MaxNote+1), Want: engine.ErrBadArgs},
	} {
		if _, err := h.CreatePage(test.Name, test.Note); !errors.Is(err, test.Want) {
			t.Errorf("test %d: CreatePage error = %v, want %v", testNum, err, test.Want)
		}
	}
	wantNoSavedFile(t, dir)
	raw, err := h.CreatePage(" Platform on call ", "What to read first.")
	if err != nil {
		t.Fatalf("CreatePage: %v", err)
	}
	pg := decodePage(t, raw)
	empty := pageView{
		ID: pg.ID, Name: "Platform on call", Note: "What to read first.",
		Subjects: []pageSubject{}, Channels: []pageChannel{}, Asks: []string{},
	}
	if diff := cmp.Diff(empty, pg); diff != "" {
		t.Errorf("new page mismatch (-want +got):\n%s", diff)
	}
	if _, err := h.CreatePage("PLATFORM ON CALL", ""); !errors.Is(err, engine.ErrPageName) {
		t.Errorf("CreatePage of a taken name error = %v, want %v", err, engine.ErrPageName)
	}
	for _, item := range [][2]string{
		{"subject", folded.Includes[0]}, {"channel", "#infra"}, {"ask", " who  runs terraform"},
		{"subject", folded.Topic}, {"channel", infra}, {"ask", "Who runs terraform"},
	} {
		if raw, err = h.AddToPage(pg.ID, item[0], item[1]); err != nil {
			t.Fatalf("AddToPage(%s, %s): %v", item[0], item[1], err)
		}
	}
	full := pageView{
		ID: pg.ID, Name: "Platform on call", Note: "What to read first.",
		Subjects: []pageSubject{{Name: folded.Topic, Heading: resolve.HeadingOf(folded), Present: true}},
		Channels: []pageChannel{{ID: infra, Name: "infra", Topic: ch.Topic, URL: ch.URL, Present: true}},
		Asks:     []string{"who runs terraform"},
	}
	if diff := cmp.Diff(full, decodePage(t, raw)); diff != "" {
		t.Errorf("filled page mismatch (-want +got):\n%s", diff)
	}
	refusals := []struct {
		ID, Kind, Key string
		Want          error
	}{
		{ID: pg.ID, Kind: "person", Key: "angela@example.com", Want: engine.ErrBadArgs},
		{ID: pg.ID, Kind: "team", Key: "payments", Want: engine.ErrBadArgs},
		{ID: pg.ID, Kind: "area", Key: "infra", Want: engine.ErrBadArgs},
		{ID: pg.ID, Kind: "ask", Key: "is angela around today", Want: engine.ErrNamesPerson},
		{ID: pg.ID, Kind: "ask", Key: strings.Repeat("a", engine.MaxAskLen+1), Want: engine.ErrAskText},
		{ID: "0123456789abcdef", Kind: "subject", Key: folded.Topic, Want: engine.ErrUnknownPage},
	}
	for testNum, test := range refusals {
		if _, err := h.AddToPage(test.ID, test.Kind, test.Key); !errors.Is(err, test.Want) {
			t.Errorf("test %d: AddToPage(%s, %q) error = %v, want %v",
				testNum, test.Kind, test.Key, err, test.Want)
		}
	}
	if _, err := h.AddToPage(pg.ID, "subject", "nosuchsubject"); err == nil ||
		!strings.Contains(err.Error(), "unknown subject") {
		t.Errorf("AddToPage of an unknown subject error = %v, want unknown subject", err)
	}
	if raw, err = h.Page(pg.ID); err != nil {
		t.Fatalf("Page: %v", err)
	}
	if diff := cmp.Diff(full, decodePage(t, raw)); diff != "" {
		t.Errorf("page after refusals mismatch (-want +got):\n%s", diff)
	}

	if _, err := h.store.UpdateSaved(func(r *engine.SavedRecord) error {
		p, _ := r.Page(pg.ID)
		if err := p.AddItem(engine.ItemSubject, "retired-subject", ""); err != nil {
			return err
		}
		return p.AddItem(engine.ItemChannel, "C-GONE", "retired")
	}); err != nil {
		t.Fatalf("plant: %v", err)
	}
	if raw, err = h.Page(pg.ID); err != nil {
		t.Fatalf("Page: %v", err)
	}
	gone := decodePage(t, raw)
	if diff := cmp.Diff(pageSubject{Name: "retired-subject"}, gone.Subjects[1]); diff != "" {
		t.Errorf("gone subject mismatch (-want +got):\n%s", diff)
	}
	if diff := cmp.Diff(pageChannel{ID: "C-GONE", Name: "retired"}, gone.Channels[1]); diff != "" {
		t.Errorf("gone channel mismatch (-want +got):\n%s", diff)
	}
	if strings.Count(raw, `"heading"`) != 1 || strings.Count(raw, `"url"`) != 1 {
		t.Errorf("an item not present carries a heading or link: %s", raw)
	}

	if raw, err = h.EditPage(pg.ID, "Platform", "Read this."); err != nil {
		t.Fatalf("EditPage: %v", err)
	}
	if got := decodePage(t, raw); got.Name != "Platform" || got.Note != "Read this." {
		t.Errorf("edited page = %q, %q", got.Name, got.Note)
	}
	if _, err := h.EditPage("0123456789abcdef", "Other", ""); !errors.Is(err, engine.ErrUnknownPage) {
		t.Errorf("EditPage of an unknown page error = %v, want %v", err, engine.ErrUnknownPage)
	}
	for _, item := range [][2]string{
		{"subject", folded.Topic}, {"channel", infra}, {"ask", "WHO RUNS TERRAFORM"},
		{"subject", "retired-subject"}, {"channel", "C-GONE"},
	} {
		if raw, err = h.RemoveFromPage(pg.ID, item[0], item[1]); err != nil {
			t.Fatalf("RemoveFromPage(%s, %s): %v", item[0], item[1], err)
		}
	}
	emptied := pageView{
		ID: pg.ID, Name: "Platform", Note: "Read this.",
		Subjects: []pageSubject{}, Channels: []pageChannel{}, Asks: []string{},
	}
	if diff := cmp.Diff(emptied, decodePage(t, raw)); diff != "" {
		t.Errorf("emptied page mismatch (-want +got):\n%s", diff)
	}
	if _, err := h.RemoveFromPage(pg.ID, "person", "x"); !errors.Is(err, engine.ErrBadArgs) {
		t.Errorf("RemoveFromPage of a person error = %v, want %v", err, engine.ErrBadArgs)
	}
	if raw, err = h.Saved(); err != nil {
		t.Fatalf("Saved: %v", err)
	}
	if diff := cmp.Diff([]pageRef{{ID: pg.ID, Name: "Platform"}}, decodeSaved(t, raw).Pages); diff != "" {
		t.Errorf("pages mismatch (-want +got):\n%s", diff)
	}
	if raw, err = h.DeletePage(pg.ID); err != nil {
		t.Fatalf("DeletePage: %v", err)
	}
	if got := decodeSaved(t, raw).Pages; len(got) != 0 {
		t.Errorf("pages after delete = %v", got)
	}
	for testNum, call := range []func() (string, error){
		func() (string, error) { return h.DeletePage(pg.ID) },
		func() (string, error) { return h.Page(pg.ID) },
		func() (string, error) { return h.RemoveFromPage(pg.ID, "ask", "x") },
	} {
		if _, err := call(); !errors.Is(err, engine.ErrUnknownPage) {
			t.Errorf("call %d on a deleted page error = %v, want %v", testNum, err, engine.ErrUnknownPage)
		}
	}
}

// TestHandleForgetDropsSaved verifies ForgetPerson drops every saved ask, page question, and pin
// that names the person and keeps the rest.
func TestHandleForgetDropsSaved(t *testing.T) {
	t.Parallel()
	h, _ := openDemo(t)
	const id = "9f2c41d07a3be815"
	if _, err := h.store.UpdateSaved(func(r *engine.SavedRecord) error {
		for _, pin := range []engine.Pin{
			{Kind: engine.PinSubject, Key: "infra"}, {Kind: engine.PinSubject, Key: "angela-malone"},
		} {
			if err := r.AddPin(pin, ""); err != nil {
				return err
			}
		}
		if err := errors.Join(r.AddAsk("who runs terraform"), r.AddAsk("ask angela about billing")); err != nil {
			return err
		}
		if err := r.AddPage(engine.Page{ID: id, Name: "Billing"}); err != nil {
			return err
		}
		p, _ := r.Page(id)
		return errors.Join(p.AddItem(engine.ItemSubject, "infra", ""),
			p.AddItem(engine.ItemAsk, "is angela@example.com around", ""),
			p.AddItem(engine.ItemAsk, "who runs terraform", ""))
	}); err != nil {
		t.Fatalf("plant: %v", err)
	}
	if _, err := h.ForgetPerson("angela@example.com"); err != nil {
		t.Fatalf("ForgetPerson: %v", err)
	}
	raw, err := h.Saved()
	if err != nil {
		t.Fatalf("Saved: %v", err)
	}
	got := decodeSaved(t, raw)
	if diff := cmp.Diff([]string{"who runs terraform"}, got.Asks); diff != "" {
		t.Errorf("asks after forget mismatch (-want +got):\n%s", diff)
	}
	if len(got.Groups) != 1 || len(got.Groups[0].Pins) != 1 || got.Groups[0].Pins[0].Key != "infra" {
		t.Errorf("pins after forget = %+v, want infra alone", got.Groups)
	}
	if raw, err = h.Page(id); err != nil {
		t.Fatalf("Page: %v", err)
	}
	pg := decodePage(t, raw)
	if diff := cmp.Diff([]string{"who runs terraform"}, pg.Asks); diff != "" {
		t.Errorf("page asks after forget mismatch (-want +got):\n%s", diff)
	}
	if len(pg.Subjects) != 1 || pg.Subjects[0].Name != "infra" {
		t.Errorf("page subjects after forget = %+v, want infra", pg.Subjects)
	}
}

// personsIn returns every person id, name, and email of ix that raw holds, ignoring case.
func personsIn(ix *index.Index, raw string) []string {
	lower := strings.ToLower(raw)
	var out []string
	for id, p := range ix.Graph.People {
		if id.IsTeam() {
			continue
		}
		for _, s := range []string{string(id), p.Name, p.Email} {
			if s != "" && strings.Contains(lower, strings.ToLower(s)) {
				out = append(out, s)
			}
		}
	}
	slices.Sort(out)
	return slices.Compact(out)
}

// TestSavedHoldsNoPerson verifies the Saved, Page, and History answers hold no person's id,
// name, or email after pinning, saving, building a page, and asking on the demo company. A
// question kept past the person check is found by the same scan, so the scan can fail.
func TestSavedHoldsNoPerson(t *testing.T) {
	t.Parallel()
	h, _ := openDemo(t)
	ix := h.current().eng.Index()
	folded := foldedSubject(t, h)
	raw, err := h.CreatePage("Platform on call", "What to read first.")
	if err != nil {
		t.Fatalf("CreatePage: %v", err)
	}
	id := decodePage(t, raw).ID
	for _, call := range []func() (string, error){
		func() (string, error) { return h.Pin("subject", folded.Topic, "") },
		func() (string, error) { return h.Pin("channel", "infra", "Work") },
		func() (string, error) { return h.SaveAsk("who runs terraform") },
		func() (string, error) { return h.AddToPage(id, "subject", folded.Topic) },
		func() (string, error) { return h.AddToPage(id, "channel", "infra") },
		func() (string, error) { return h.AddToPage(id, "ask", "who knows billing retries") },
		func() (string, error) { return h.RecordAsk("who runs terraform", 1000) },
		func() (string, error) { return h.RecordAsk("is angela around today", 1001) },
		func() (string, error) { return h.RecordAsk("Angela Malone", 1002) },
	} {
		if _, err := call(); err != nil {
			t.Fatalf("build: %v", err)
		}
	}
	answers := func() []string {
		t.Helper()
		saved, err := h.Saved()
		if err != nil {
			t.Fatalf("Saved: %v", err)
		}
		page, err := h.Page(id)
		if err != nil {
			t.Fatalf("Page: %v", err)
		}
		kept, err := h.History()
		if err != nil {
			t.Fatalf("History: %v", err)
		}
		return []string{saved, page, kept}
	}
	for _, raw := range answers() {
		if got := personsIn(ix, raw); len(got) != 0 {
			t.Errorf("answer names %v: %s", got, raw)
		}
	}
	if _, err := h.store.UpdateHistory(func(r *engine.HistoryRecord) error {
		r.Add("ask Angela Malone about billing", time.Unix(1003, 0))
		return nil
	}); err != nil {
		t.Fatalf("plant: %v", err)
	}
	if got := personsIn(ix, answers()[2]); !slices.Contains(got, "Angela Malone") {
		t.Errorf("the scan missed a planted name: %v", got)
	}
}

// TestSavedLeavesAnswersAlone verifies no ranking reads the saved or history record: Ask,
// Search, Subjects, Subject, and Person answer byte for byte the same before and after pins,
// saved asks, a page, and kept questions.
func TestSavedLeavesAnswersAlone(t *testing.T) {
	t.Parallel()
	h, _ := openDemo(t)
	answers := func() []string {
		t.Helper()
		var out []string
		for _, call := range []func() (string, error){
			func() (string, error) { return h.Ask("terraform", 5) },
			func() (string, error) { return h.Ask("who runs terraform", 5) },
			func() (string, error) { return h.Search("infra", 5) },
			h.Subjects,
			func() (string, error) { return h.Subject("infra") },
			func() (string, error) { return h.Person("carol@example.com") },
		} {
			raw, err := call()
			if err != nil {
				t.Fatalf("answer: %v", err)
			}
			out = append(out, raw)
		}
		return out
	}
	before := answers()
	raw, err := h.CreatePage("Infra", "")
	if err != nil {
		t.Fatalf("CreatePage: %v", err)
	}
	id := decodePage(t, raw).ID
	for _, call := range []func() (string, error){
		func() (string, error) { return h.Pin("subject", "infra", "") },
		func() (string, error) { return h.Pin("channel", "infra", "") },
		func() (string, error) { return h.SaveAsk("who runs terraform") },
		func() (string, error) { return h.AddToPage(id, "subject", "infra") },
		func() (string, error) { return h.AddToPage(id, "ask", "who runs terraform") },
		func() (string, error) { return h.RecordAsk("who runs terraform", 1000) },
		func() (string, error) { return h.RecordAsk("terraform", 1001) },
	} {
		if _, err := call(); err != nil {
			t.Fatalf("save: %v", err)
		}
	}
	if diff := cmp.Diff(before, answers()); diff != "" {
		t.Errorf("saving changed an answer (-before +after):\n%s", diff)
	}
}

// TestKeyedDataDirHoldsNoPlainSaved verifies a planted page name, note, group, saved question,
// and kept question appear in no file of a keyed data directory. The same run with no key finds them, so the scan
// can fail.
func TestKeyedDataDirHoldsNoPlainSaved(t *testing.T) {
	t.Parallel()
	tests := []struct {
		Key       string
		WantPlain bool
	}{{ // Test 0: Under a key nothing shows.
		Key: testKeyB64,
	}, { // Test 1: With no key the scan finds the same strings.
		WantPlain: true,
	}}
	for testNum, test := range tests {
		t.Run(fmt.Sprintf("test %d", testNum), func(t *testing.T) {
			t.Parallel()
			codec := testKeyCipher(t)
			if test.Key == "" {
				codec = nil
			}
			dir := newTestDataDir(t, codec)
			h, err := Open(dir, test.Key)
			if err != nil {
				t.Fatalf("Open: %v", err)
			}
			raw, err := h.CreatePage("plantedpage", "plantednote")
			if err != nil {
				t.Fatalf("CreatePage: %v", err)
			}
			id := decodePage(t, raw).ID
			for _, call := range []func() (string, error){
				func() (string, error) { return h.Pin("subject", "infra", "plantedgroup") },
				func() (string, error) { return h.SaveAsk("who runs plantedquestion") },
				func() (string, error) { return h.AddToPage(id, "ask", "who owns plantedpageask") },
				func() (string, error) { return h.RecordAsk("who runs plantedhistory", 1000) },
			} {
				if _, err := call(); err != nil {
					t.Fatalf("save: %v", err)
				}
			}
			for _, path := range []string{engine.Dir(dir).Saved(), engine.Dir(dir).History()} {
				if _, err := os.Stat(path); err != nil {
					t.Fatalf("the run left no %s to scan: %v", filepath.Base(path), err)
				}
			}
			scanFor(t, dir, test.WantPlain, "plantedpage", "plantednote", "plantedgroup",
				"plantedquestion", "plantedpageask", "plantedhistory")
		})
	}
}

// savedReaders lists the non-test Go files under root, outside directories whose names start
// with a dot, that name the saved or history file or load either record, as paths relative to
// root.
func savedReaders(t *testing.T, root string) []string {
	t.Helper()
	var out []string
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			if path != root && strings.HasPrefix(d.Name(), ".") {
				return filepath.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
			return nil
		}
		raw, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		for _, word := range []string{"saved.json", "history.json", "LoadSaved", "LoadHistory"} {
			if strings.Contains(string(raw), word) {
				rel, err := filepath.Rel(root, path)
				if err != nil {
					return err
				}
				out = append(out, filepath.ToSlash(rel))
				break
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return out
}

// savedReaderAllowed reports whether path may name the saved or history file or load either
// record: the engine that keeps them, the core that answers the app, and the vault and forget
// commands that seal and purge them.
func savedReaderAllowed(path string) bool {
	return strings.HasPrefix(path, "internal/engine/") || strings.HasPrefix(path, "core/") ||
		path == "cmd/vault.go" || path == "cmd/forget.go"
}

// TestSavedOnlyReadByCore verifies only the engine, the core, and the vault and forget commands
// name the saved or history file or load either record, so no command, MCP tool, bot, or web
// page reads them. A planted reader under internal/mcp in a scratch tree is caught, so the scan
// can fail.
func TestSavedOnlyReadByCore(t *testing.T) {
	t.Parallel()
	for _, path := range savedReaders(t, "..") {
		if !savedReaderAllowed(path) {
			t.Errorf("%s names the saved or history record", path)
		}
	}
	scratch := t.TempDir()
	planted := filepath.Join(scratch, "internal", "mcp", "tools.go")
	if err := os.MkdirAll(filepath.Dir(planted), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(planted, []byte("package mcp\n\nvar _ = st.LoadSaved\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	got := savedReaders(t, scratch)
	if !slices.Contains(got, "internal/mcp/tools.go") || savedReaderAllowed("internal/mcp/tools.go") {
		t.Errorf("the scan missed a planted reader: %v", got)
	}
}
