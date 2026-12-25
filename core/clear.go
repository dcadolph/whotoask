package core

import (
	"errors"
	"fmt"
	"strings"

	"github.com/dcadolph/whotoask/internal/engine"
)

// clearView is the JSON shape ClearIndex returns.
type clearView struct {
	// Removed lists the files the clear deleted.
	Removed []string `json:"removed"`
	// Excluded is how many people the kept exclusion list keeps out of later indexes.
	Excluded int `json:"excluded"`
	// ListLost reports that key could not open the exclusion list, so it was deleted too and
	// nobody on it is kept out any longer.
	ListLost bool `json:"list_lost"`
}

// ClearIndex deletes what Wipe deletes from the data directory at dir, except the list of people
// ForgetPerson removed, so a person removed once stays out of the next index. The list stays
// sealed under key, the key Open takes, so the host keeps that key for as long as it keeps the
// list. A list key cannot open keeps nobody out and would fail every later index, so it is
// deleted with the rest and list_lost is true. A handle open on dir still answers from memory
// afterward, so drop it.
func ClearIndex(dir, key string) (out string, err error) {
	defer rescue("clear index", &err)
	if strings.TrimSpace(dir) == "" {
		return "", errors.New("core: data directory is empty")
	}
	codec, err := keyCodec(key)
	if err != nil {
		return "", err
	}
	removed, listed, lost, err := engine.NewStore(engine.Dir(dir), codec).ClearIndex()
	if err != nil {
		return "", fmt.Errorf("core: clear index: %w", err)
	}
	if removed == nil {
		removed = []string{}
	}
	return toJSON(clearView{Removed: removed, Excluded: listed, ListLost: lost})
}
