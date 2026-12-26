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

	"github.com/dcadolph/whotoask/internal/engine"
	"github.com/dcadolph/whotoask/internal/keyring"
)

// TestClearIndexKeepsForgottenPeopleOut verifies a person removed from the index stays out of the
// one built after a clear, plain and sealed, that Wipe deletes the list, and that a list its key
// is lost for goes with a word about it, so the next index still works.
func TestClearIndexKeepsForgottenPeopleOut(t *testing.T) {
	t.Parallel()
	key, err := keyring.GenerateKey()
	if err != nil {
		t.Fatalf("GenerateKey: %v", err)
	}
	other, err := keyring.GenerateKey()
	if err != nil {
		t.Fatalf("GenerateKey: %v", err)
	}
	csv := filepath.Join(t.TempDir(), "org.csv")
	if err := os.WriteFile(csv, []byte("name,email,topics\nAnn Poe,ann@x.com,billing\nBob Roe,bob@x.com,billing\n"), 0o600); err != nil {
		t.Fatalf("write: %v", err)
	}
	tests := []struct {
		Key      string
		ClearKey string
		Wipe     bool
		Forget   bool
		Want     clearView
		WantBack bool
	}{{ // Test 0: A plain list outlives a clear.
		Forget: true, Want: clearView{Excluded: 1},
	}, { // Test 1: So does a sealed one.
		Key: key, ClearKey: key, Forget: true, Want: clearView{Excluded: 1},
	}, { // Test 2: A list whose key is lost cannot be kept, and the clear says so.
		Key: key, ClearKey: other, Forget: true, Want: clearView{ListLost: true}, WantBack: true,
	}, { // Test 3: A wipe takes the list too.
		Forget: true, Wipe: true, WantBack: true,
	}, { // Test 4: With nobody removed there is no list to keep.
		WantBack: true,
	}}
	for testNum, test := range tests {
		t.Run(fmt.Sprintf("test %d", testNum), func(t *testing.T) {
			t.Parallel()
			dir := filepath.Join(t.TempDir(), "data")
			indexInto := func(key string) *Handle {
				t.Helper()
				h, err := Open(dir, key)
				if err != nil {
					t.Fatalf("Open: %v", err)
				}
				if _, err := h.Index("org-csv", "--file="+csv, 1000, false); err != nil {
					t.Fatalf("Index: %v", err)
				}
				return h
			}
			h := indexInto(test.Key)
			if test.Forget {
				if _, err := h.ForgetPerson("ann@x.com"); err != nil {
					t.Fatalf("ForgetPerson: %v", err)
				}
			}
			if test.Wipe {
				if _, err := Wipe(dir); err != nil {
					t.Fatalf("Wipe: %v", err)
				}
			} else {
				raw, err := ClearIndex(dir, test.ClearKey)
				if err != nil {
					t.Fatalf("ClearIndex: %v", err)
				}
				var got clearView
				decodeStrict(t, raw, &got)
				if got.Excluded != test.Want.Excluded || got.ListLost != test.Want.ListLost {
					t.Errorf("ClearIndex = %+v, want %+v", got, test.Want)
				}
				if !slices.Contains(got.Removed, engine.Dir(dir).Index()) {
					t.Errorf("removed %v, want the index among them", got.Removed)
				}
			}
			var left []string
			if entries, err := os.ReadDir(dir); err == nil {
				for _, e := range entries {
					left = append(left, e.Name())
				}
			} else if !errors.Is(err, fs.ErrNotExist) {
				t.Fatalf("read dir: %v", err)
			}
			if want := test.Want.Excluded > 0; want != slices.Equal(left, []string{"excluded.json"}) {
				t.Errorf("files left = %v, want the list alone = %t", left, want)
			}
			out, err := indexInto(test.ClearKey).People(0)
			if err != nil {
				t.Fatalf("People: %v", err)
			}
			if back := strings.Contains(out, "ann@x.com"); back != test.WantBack {
				t.Errorf("person back after the next index = %t, want %t", back, test.WantBack)
			}
		})
	}
	if _, err := ClearIndex(" ", ""); err == nil {
		t.Error("ClearIndex of an empty path succeeded")
	}
}
