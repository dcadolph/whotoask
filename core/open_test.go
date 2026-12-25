package core

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/dcadolph/whotoask/internal/engine"
	"github.com/dcadolph/whotoask/internal/keyring"
	"github.com/dcadolph/whotoask/internal/util"
	"github.com/dcadolph/whotoask/internal/vault"
)

// openedKey is a credential the 5.2.1 index in the test holds among its topics and
// in the title of a conversation, as that version stored one.
const openedKey = "akiaiosfodnn7example"

// index521 copies the index 5.2.1 saved into a new directory with openedKey planted
// in it, sealed under c when that is set.
func index521(t *testing.T, c vault.Codec) engine.Dir {
	t.Helper()
	dir := engine.Dir(t.TempDir())
	planted := 0
	for _, name := range []string{"index.json", "index.sources.json", "episodes.json"} {
		raw, err := os.ReadFile(filepath.Join("testdata", "index-5.2.1", name))
		if err != nil {
			t.Fatal(err)
		}
		held := strings.ReplaceAll(string(raw), `"dunning-retry"`, `"`+openedKey+`"`)
		held = strings.ReplaceAll(held, "Fix billing retry backoff", "Rotate "+strings.ToUpper(openedKey))
		planted += strings.Count(strings.ToLower(held), openedKey)
		raw = []byte(held)
		if c != nil {
			if raw, err = c.Encode(raw); err != nil {
				t.Fatal(err)
			}
		}
		if err := os.WriteFile(filepath.Join(string(dir), name), raw, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if planted < 2 {
		t.Fatalf("planted %d credentials, want some in the index and in a conversation", planted)
	}
	return dir
}

// TestOpenCleansWhatAnEarlierVersionStored checks that opening an index an earlier
// version saved takes a stored credential out before anything is shown or read
// again, keeps a sealed file sealed, and still says when the index was built.
func TestOpenCleansWhatAnEarlierVersionStored(t *testing.T) {
	key, err := keyring.GenerateKey()
	if err != nil {
		t.Fatal(err)
	}
	for name, key := range map[string]string{"plain": "", "sealed": key} {
		t.Run(name, func(t *testing.T) {
			codec, err := keyCodec(key)
			if err != nil {
				t.Fatal(err)
			}
			dir := index521(t, codec)
			before, err := engine.NewStore(dir, codec).LoadIndex()
			if err != nil {
				t.Fatal(err)
			}
			h, err := Open(string(dir), key)
			if err != nil {
				t.Fatal(err)
			}
			for _, path := range []string{dir.Index(), dir.Sources(), dir.Episodes()} {
				raw, err := os.ReadFile(path)
				if err != nil {
					t.Fatal(err)
				}
				if codec != nil {
					if strings.HasPrefix(string(raw), "{") {
						t.Errorf("%s was sealed and is now plain", filepath.Base(path))
					}
					if raw, err = codec.Decode(raw); err != nil {
						t.Fatal(err)
					}
				}
				if strings.Contains(strings.ToLower(string(raw)), openedKey) {
					t.Errorf("%s still holds the credential", filepath.Base(path))
				}
			}
			if got := h.loaded.eng.Status(time.Now()).BuiltAt; !got.Equal(before.BuiltAt()) {
				t.Errorf("the index says it was built %v, want %v: no source was read", got, before.BuiltAt())
			}
			if got := h.loaded.eng.Status(time.Now()).People; got != len(before.Graph.People) {
				t.Errorf("people = %d after the clean, want %d", got, len(before.Graph.People))
			}
		})
	}
}

// TestOpenNeverWaits checks that an index another run is writing opens at once and
// shows no credential an earlier version stored, and that the files are cleaned the
// next time nobody holds them.
func TestOpenNeverWaits(t *testing.T) {
	key, err := keyring.GenerateKey()
	if err != nil {
		t.Fatal(err)
	}
	for name, key := range map[string]string{"plain": "", "sealed": key} {
		t.Run(name, func(t *testing.T) {
			codec, err := keyCodec(key)
			if err != nil {
				t.Fatal(err)
			}
			dir := index521(t, codec)
			unlock, err := util.LockFile(dir.Index() + util.LockSuffix)
			if err != nil {
				t.Fatal(err)
			}
			opened := make(chan *Handle, 1)
			go func() {
				h, err := Open(string(dir), key)
				if err != nil {
					t.Errorf("Open: %v", err)
				}
				opened <- h
			}()
			var h *Handle
			select {
			case h = <-opened:
			case <-time.After(10 * time.Second):
				unlock()
				<-opened
				t.Fatal("Open waited for the run that holds the index")
			}
			for _, ask := range []func(string, int) (string, error){h.Ask, h.Search} {
				for _, query := range []string{openedKey, "billing", "rotate"} {
					out, err := ask(query, 10)
					if err != nil {
						t.Fatalf("%q: %v", query, err)
					}
					if shown := strings.ReplaceAll(strings.ToLower(out), `"query":"`+openedKey+`"`, ""); strings.Contains(shown, openedKey) {
						t.Errorf("%q shows the credential: %s", query, out)
					}
				}
			}
			unlock()
			if _, err := Open(string(dir), key); err != nil {
				t.Fatal(err)
			}
			raw, err := os.ReadFile(dir.Index())
			if err == nil && codec != nil {
				raw, err = codec.Decode(raw)
			}
			if err != nil || strings.Contains(strings.ToLower(string(raw)), openedKey) {
				t.Errorf("the next open left the credential in the file: %v", err)
			}
		})
	}
}
