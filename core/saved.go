package core

import (
	"cmp"
	"fmt"
	"slices"
	"strings"

	"github.com/dcadolph/whotoask/internal/engine"
	"github.com/dcadolph/whotoask/internal/index"
	"github.com/dcadolph/whotoask/internal/model"
	"github.com/dcadolph/whotoask/internal/resolve"
)

// pinRow is one pin in the JSON Saved returns.
type pinRow struct {
	// Kind is "subject" or "channel".
	Kind engine.PinKind `json:"kind"`
	// Key is the subject's name as it was pinned, or the channel's id, which Unpin takes.
	Key string `json:"key"`
	// Name is the subject's or channel's name now, or as it was pinned when the index holds it no
	// more.
	Name string `json:"name"`
	// Present reports whether the index holds the subject or channel now.
	Present bool `json:"present"`
}

// pinGroupView is one pin group in the JSON Saved returns.
type pinGroupView struct {
	// Name is the group's name.
	Name string `json:"name"`
	// Pins are the group's pins in the order they were pinned.
	Pins []pinRow `json:"pins"`
}

// pageRef names one page in the JSON Saved returns.
type pageRef struct {
	// ID is the page's id, which Page takes.
	ID string `json:"id"`
	// Name is the page's name.
	Name string `json:"name"`
}

// savedView is the JSON shape Saved returns. It holds no person and no count.
type savedView struct {
	// Groups are the pin groups in the order they were made.
	Groups []pinGroupView `json:"groups"`
	// Asks are the saved questions, newest first.
	Asks []string `json:"asks"`
	// Pages are the pages by name ignoring case, then by id.
	Pages []pageRef `json:"pages"`
}

// pageSubject is one subject on a page.
type pageSubject struct {
	// Name is the subject's name now, or as it was added when the index holds it no more.
	Name string `json:"name"`
	// Heading is how many people with an open account are on record for it, absent when the
	// index holds it no more.
	Heading resolve.Heading `json:"heading,omitempty"`
	// Present reports whether the index holds the subject now.
	Present bool `json:"present"`
}

// pageChannel is one channel on a page.
type pageChannel struct {
	// ID is the channel's id, which Channel takes.
	ID string `json:"id"`
	// Name is the channel's name now, or as it was added when the index holds it no more.
	Name string `json:"name"`
	// Topic is the channel's stated topic, absent when it has none or the index holds it no more.
	Topic string `json:"topic,omitempty"`
	// URL opens the channel in its source tool, absent when unknown or the index holds it no
	// more.
	URL string `json:"url,omitempty"`
	// Present reports whether the index holds the channel now.
	Present bool `json:"present"`
}

// pageView is the JSON shape Page, CreatePage, EditPage, AddToPage, and RemoveFromPage return.
// It holds no person and no count.
type pageView struct {
	// ID is the page's id.
	ID string `json:"id"`
	// Name is the page's name.
	Name string `json:"name"`
	// Note says what the page is for, empty when it has none.
	Note string `json:"note"`
	// Subjects are the page's subjects in the order they were added.
	Subjects []pageSubject `json:"subjects"`
	// Channels are the page's channels in the order they were added.
	Channels []pageChannel `json:"channels"`
	// Asks are the page's questions in the order they were added.
	Asks []string `json:"asks"`
}

// presence answers whether a saved subject or channel is in the index now, and what it is
// called there.
type presence struct {
	// ix is the loaded index, nil when there is none yet.
	ix *index.Index
	// alias maps every subject name, its own and each folded into it, to its subject.
	alias map[string]string
	// risk maps each scored subject's name to its record.
	risk map[string]resolve.TopicRisk
}

// presenceOf reads the subjects and channels of the index the handle answers from. With no
// index nothing is present.
func (h *Handle) presenceOf() presence {
	l := h.current()
	if l == nil {
		return presence{}
	}
	ix := l.eng.Index()
	all := resolve.Risk(ix, 0)
	p := presence{ix: ix, alias: subjectAliases(all), risk: make(map[string]resolve.TopicRisk, len(all))}
	for _, t := range all {
		p.risk[t.Topic] = t
	}
	return p
}

// subject returns the subject name names now, and false when the index holds none.
func (p presence) subject(name string) (resolve.TopicRisk, bool) {
	topic, ok := p.alias[index.CanonicalTopic(name)]
	if !ok {
		return resolve.TopicRisk{}, false
	}
	t, ok := p.risk[topic]
	return t, ok
}

// channel returns the channel with id, and false when the index holds none.
func (p presence) channel(id string) (*model.Channel, bool) {
	if p.ix == nil {
		return nil, false
	}
	ch := p.ix.Graph.Channels[model.ID(id)]
	return ch, ch != nil
}

// savedOf builds the JSON shape of r as the index holds its pins now.
func (h *Handle) savedOf(r *engine.SavedRecord) savedView {
	p := h.presenceOf()
	v := savedView{Groups: []pinGroupView{}, Asks: []string{}, Pages: []pageRef{}}
	for _, g := range r.Groups {
		gv := pinGroupView{Name: g.Name, Pins: []pinRow{}}
		for _, pin := range g.Pins {
			row := pinRow{Kind: pin.Kind, Key: pin.Key, Name: pin.Name}
			switch pin.Kind {
			case engine.PinSubject:
				if t, ok := p.subject(pin.Key); ok {
					row.Name, row.Present = t.Topic, true
				}
			case engine.PinChannel:
				if ch, ok := p.channel(pin.Key); ok {
					row.Name, row.Present = ch.Name, true
				}
			}
			gv.Pins = append(gv.Pins, row)
		}
		v.Groups = append(v.Groups, gv)
	}
	v.Asks = append(v.Asks, r.Asks...)
	for _, pg := range r.Pages {
		v.Pages = append(v.Pages, pageRef{ID: pg.ID, Name: pg.Name})
	}
	slices.SortFunc(v.Pages, func(a, b pageRef) int {
		return cmp.Or(strings.Compare(strings.ToLower(a.Name), strings.ToLower(b.Name)), strings.Compare(a.ID, b.ID))
	})
	return v
}

// pageOf builds the JSON shape of pg as the index holds its subjects and channels now.
func (h *Handle) pageOf(pg *engine.Page) pageView {
	p := h.presenceOf()
	v := pageView{
		ID: pg.ID, Name: pg.Name, Note: pg.Note,
		Subjects: []pageSubject{}, Channels: []pageChannel{}, Asks: []string{},
	}
	for _, name := range pg.Subjects {
		row := pageSubject{Name: name}
		if t, ok := p.subject(name); ok {
			row.Name, row.Heading, row.Present = t.Topic, resolve.HeadingOf(t), true
		}
		v.Subjects = append(v.Subjects, row)
	}
	for _, c := range pg.Channels {
		row := pageChannel{ID: c.ID, Name: c.Name}
		if ch, ok := p.channel(c.ID); ok {
			row.Name, row.Topic, row.URL, row.Present = ch.Name, ch.Topic, ch.URL, true
		}
		v.Channels = append(v.Channels, row)
	}
	v.Asks = append(v.Asks, pg.Asks...)
	return v
}

// savedJSON encodes r as Saved returns it.
func (h *Handle) savedJSON(r *engine.SavedRecord) (string, error) {
	return toJSON(h.savedOf(r))
}

// pageJSON encodes the page with id in r as Page returns it.
func (h *Handle) pageJSON(r *engine.SavedRecord, id string) (string, error) {
	pg, ok := r.Page(id)
	if !ok {
		return "", fmt.Errorf("core: %w", engine.ErrUnknownPage)
	}
	return toJSON(h.pageOf(pg))
}

// updateSaved runs edit on the saved record and wraps any refusal for the host.
func (h *Handle) updateSaved(edit func(*engine.SavedRecord) error) (*engine.SavedRecord, error) {
	r, err := h.store.UpdateSaved(edit)
	if err != nil {
		return nil, fmt.Errorf("core: %w", err)
	}
	return r, nil
}

// pinKind parses kind as a pin kind, refusing anything but a subject or a channel.
func pinKind(kind string) (engine.PinKind, error) {
	switch k := engine.PinKind(strings.TrimSpace(kind)); k {
	case engine.PinSubject, engine.PinChannel:
		return k, nil
	}
	return "", fmt.Errorf("core: %w: a pin is a subject or a channel, not %q", engine.ErrBadArgs, kind)
}

// pageItemKind parses kind as a page item kind, refusing anything but a subject, a channel, or
// an ask.
func pageItemKind(kind string) (engine.PageItemKind, error) {
	switch k := engine.PageItemKind(strings.TrimSpace(kind)); k {
	case engine.ItemSubject, engine.ItemChannel, engine.ItemAsk:
		return k, nil
	}
	return "", fmt.Errorf("core: %w: a page holds subjects, channels, and asks, not %q", engine.ErrBadArgs, kind)
}

// savedSubject resolves name to the subject it names, by its own name or any name folded into
// it, refusing one the index does not hold and one whose name names a person.
func savedSubject(ix *index.Index, name string) (string, error) {
	t, _, err := findSubject(ix, name)
	if err != nil {
		return "", err
	}
	if namesPerson(ix, t.Topic) {
		return "", fmt.Errorf("core: %w", engine.ErrNamesPerson)
	}
	return t.Topic, nil
}

// savedChannel resolves idOrName to a channel by id, then by name with or without a leading #,
// as Channel does, and returns its id and name.
func savedChannel(ix *index.Index, idOrName string) (string, string, error) {
	want := strings.TrimSpace(idOrName)
	ch := ix.Graph.Channels[model.ID(want)]
	if ch == nil {
		name := strings.TrimPrefix(want, "#")
		for _, c := range sortedChannels(ix) {
			if strings.EqualFold(c.Name, name) {
				ch = c
				break
			}
		}
	}
	if ch == nil || want == "" {
		return "", "", fmt.Errorf("core: unknown channel: %s", idOrName)
	}
	return string(ch.ID), ch.Name, nil
}

// savedAsk normalizes q and refuses it when it is blank, too long, or names a person in ix.
func savedAsk(ix *index.Index, q string) (string, error) {
	q = engine.NormalizeAsk(q)
	if n := len([]rune(q)); n < 1 || n > engine.MaxAskLen {
		return "", fmt.Errorf("core: %w", engine.ErrAskText)
	}
	if resolve.NamesPerson(ix, q) {
		return "", fmt.Errorf("core: %w", engine.ErrNamesPerson)
	}
	return q, nil
}

// Saved returns the pins in their groups, the saved asks newest first, and the pages by name,
// each pin with whether the index holds it now and its name there. With no index yet every pin
// reads as not present. It holds no person and no count.
func (h *Handle) Saved() (out string, err error) {
	defer rescue("saved", &err)
	if err := h.ready(); err != nil {
		return "", err
	}
	r, err := h.store.LoadSaved()
	if err != nil {
		return "", fmt.Errorf("core: %w", err)
	}
	return h.savedJSON(r)
}

// Pin pins a subject, by its own name or any name folded into it, or a channel, by id or by
// name with or without a leading #, to group, or to Pinned when group is blank, and returns what
// Saved returns. A pin already held anywhere changes nothing. It refuses any kind but subject and
// channel, a subject or channel the index does not hold, and a subject whose name names a person.
func (h *Handle) Pin(kind, key, group string) (out string, err error) {
	defer rescue("pin", &err)
	l, err := h.built()
	if err != nil {
		return "", err
	}
	k, err := pinKind(kind)
	if err != nil {
		return "", err
	}
	ix := l.eng.Index()
	pin := engine.Pin{Kind: k}
	switch k {
	case engine.PinSubject:
		if pin.Key, err = savedSubject(ix, key); err != nil {
			return "", err
		}
		pin.Name = pin.Key
	case engine.PinChannel:
		if pin.Key, pin.Name, err = savedChannel(ix, key); err != nil {
			return "", err
		}
	}
	r, err := h.updateSaved(func(r *engine.SavedRecord) error { return r.AddPin(pin, group) })
	if err != nil {
		return "", err
	}
	return h.savedJSON(r)
}

// Unpin takes the pin of kind and key off whatever group holds it and returns what Saved
// returns. A pin not held changes nothing.
func (h *Handle) Unpin(kind, key string) (out string, err error) {
	defer rescue("unpin", &err)
	if err := h.ready(); err != nil {
		return "", err
	}
	k, err := pinKind(kind)
	if err != nil {
		return "", err
	}
	r, err := h.updateSaved(func(r *engine.SavedRecord) error {
		r.RemovePin(k, key)
		return nil
	})
	if err != nil {
		return "", err
	}
	return h.savedJSON(r)
}

// MovePin moves the pin of kind and key to the end of group, making the group when it does not
// exist, and returns what Saved returns. A group the move empties goes.
func (h *Handle) MovePin(kind, key, group string) (out string, err error) {
	defer rescue("move pin", &err)
	if err := h.ready(); err != nil {
		return "", err
	}
	k, err := pinKind(kind)
	if err != nil {
		return "", err
	}
	r, err := h.updateSaved(func(r *engine.SavedRecord) error { return r.MovePin(k, key, group) })
	if err != nil {
		return "", err
	}
	return h.savedJSON(r)
}

// RenameGroup renames the pin group from to to and returns what Saved returns. Renaming into a
// group that exists merges the pins onto the end of it.
func (h *Handle) RenameGroup(from, to string) (out string, err error) {
	defer rescue("rename group", &err)
	if err := h.ready(); err != nil {
		return "", err
	}
	r, err := h.updateSaved(func(r *engine.SavedRecord) error { return r.RenameGroup(from, to) })
	if err != nil {
		return "", err
	}
	return h.savedJSON(r)
}

// SaveAsk keeps question, normalized, ahead of every other saved ask and returns what Saved
// returns. A question already saved, ignoring case, changes nothing. It refuses a question that
// is blank, too long, or names a person, and writes nothing then.
func (h *Handle) SaveAsk(question string) (out string, err error) {
	defer rescue("save ask", &err)
	l, err := h.built()
	if err != nil {
		return "", err
	}
	q, err := savedAsk(l.eng.Index(), question)
	if err != nil {
		return "", err
	}
	r, err := h.updateSaved(func(r *engine.SavedRecord) error { return r.AddAsk(q) })
	if err != nil {
		return "", err
	}
	return h.savedJSON(r)
}

// UnsaveAsk removes the saved ask that is the same question and returns what Saved returns.
func (h *Handle) UnsaveAsk(question string) (out string, err error) {
	defer rescue("unsave ask", &err)
	if err := h.ready(); err != nil {
		return "", err
	}
	r, err := h.updateSaved(func(r *engine.SavedRecord) error {
		r.RemoveAsk(question)
		return nil
	})
	if err != nil {
		return "", err
	}
	return h.savedJSON(r)
}

// Page returns the page with id: its name, note, subjects each with its heading, channels each
// with its topic and link, and questions. A subject or channel the index holds no more reads as
// not present. It holds no person and no count.
func (h *Handle) Page(id string) (out string, err error) {
	defer rescue("page", &err)
	if err := h.ready(); err != nil {
		return "", err
	}
	r, err := h.store.LoadSaved()
	if err != nil {
		return "", fmt.Errorf("core: %w", err)
	}
	return h.pageJSON(r, strings.TrimSpace(id))
}

// CreatePage makes an empty page named name with note and returns what Page returns. It refuses
// a name that is blank, too long, or another page's, and a note too long.
func (h *Handle) CreatePage(name, note string) (out string, err error) {
	defer rescue("create page", &err)
	if err := h.ready(); err != nil {
		return "", err
	}
	id, err := engine.NewPageID()
	if err != nil {
		return "", fmt.Errorf("core: %w", err)
	}
	r, err := h.updateSaved(func(r *engine.SavedRecord) error {
		return r.AddPage(engine.Page{ID: id, Name: name, Note: note})
	})
	if err != nil {
		return "", err
	}
	return h.pageJSON(r, id)
}

// EditPage gives the page with id a new name and note and returns what Page returns.
func (h *Handle) EditPage(id, name, note string) (out string, err error) {
	defer rescue("edit page", &err)
	if err := h.ready(); err != nil {
		return "", err
	}
	id = strings.TrimSpace(id)
	r, err := h.updateSaved(func(r *engine.SavedRecord) error { return r.EditPage(id, name, note) })
	if err != nil {
		return "", err
	}
	return h.pageJSON(r, id)
}

// DeletePage deletes the page with id and returns what Saved returns. The subjects, channels,
// and asks on it stay wherever else they are kept.
func (h *Handle) DeletePage(id string) (out string, err error) {
	defer rescue("delete page", &err)
	if err := h.ready(); err != nil {
		return "", err
	}
	id = strings.TrimSpace(id)
	r, err := h.updateSaved(func(r *engine.SavedRecord) error {
		if !r.RemovePage(id) {
			return engine.ErrUnknownPage
		}
		return nil
	})
	if err != nil {
		return "", err
	}
	return h.savedJSON(r)
}

// AddToPage adds a subject, by any of its names, a channel, by id or name, or a question to the
// end of the page with id, and returns what Page returns. An item the page already holds changes
// nothing. It refuses any kind but subject, channel, and ask, a subject or channel the index
// does not hold, a subject whose name names a person, and a question that is blank, too long, or
// names a person.
func (h *Handle) AddToPage(id, kind, key string) (out string, err error) {
	defer rescue("add to page", &err)
	l, err := h.built()
	if err != nil {
		return "", err
	}
	k, err := pageItemKind(kind)
	if err != nil {
		return "", err
	}
	ix := l.eng.Index()
	var name string
	switch k {
	case engine.ItemSubject:
		key, err = savedSubject(ix, key)
	case engine.ItemChannel:
		key, name, err = savedChannel(ix, key)
	case engine.ItemAsk:
		key, err = savedAsk(ix, key)
	}
	if err != nil {
		return "", err
	}
	id = strings.TrimSpace(id)
	r, err := h.updateSaved(func(r *engine.SavedRecord) error {
		pg, ok := r.Page(id)
		if !ok {
			return engine.ErrUnknownPage
		}
		return pg.AddItem(k, key, name)
	})
	if err != nil {
		return "", err
	}
	return h.pageJSON(r, id)
}

// RemoveFromPage takes the item of kind and key off the page with id and returns what Page
// returns. An item the page does not hold changes nothing.
func (h *Handle) RemoveFromPage(id, kind, key string) (out string, err error) {
	defer rescue("remove from page", &err)
	if err := h.ready(); err != nil {
		return "", err
	}
	k, err := pageItemKind(kind)
	if err != nil {
		return "", err
	}
	id = strings.TrimSpace(id)
	r, err := h.updateSaved(func(r *engine.SavedRecord) error {
		pg, ok := r.Page(id)
		if !ok {
			return engine.ErrUnknownPage
		}
		pg.RemoveItem(k, key)
		return nil
	})
	if err != nil {
		return "", err
	}
	return h.pageJSON(r, id)
}
