package secret

import (
	"errors"
	"fmt"
	"net"
	"os/exec"
	"runtime"
	"testing"

	"github.com/google/go-cmp/cmp"
	"github.com/zalando/go-keyring"
)

// errNoEntry is the fake keychain's not-found error.
var errNoEntry = ErrNotFound

// fakeKeychain is an in-memory Keychain for tests.
type fakeKeychain struct {
	// data holds stored secrets by name.
	data map[string]string
	// failGet, when set, is returned by Get instead of a lookup, standing in for
	// a locked or unavailable keychain.
	failGet error
}

// Get returns the stored value, or errNoEntry when absent.
func (f *fakeKeychain) Get(name string) (string, error) {
	if f.failGet != nil {
		return "", f.failGet
	}
	v, ok := f.data[name]
	if !ok {
		return "", errNoEntry
	}
	return v, nil
}

// Set stores value under name.
func (f *fakeKeychain) Set(name, value string) error {
	f.data[name] = value
	return nil
}

// Delete removes name.
func (f *fakeKeychain) Delete(name string) error {
	delete(f.data, name)
	return nil
}

// TestResolve verifies the environment wins over the keychain, the keychain is
// the fallback, and a missing or failing lookup resolves to empty.
func TestResolve(t *testing.T) { //nolint:tparallel // Subtests call t.Setenv.
	const name = "WHOTOASK_TEST_TOKEN"
	tests := []struct {
		Keychain   map[string]string
		FailGet    error
		Env        string
		WantResult string
	}{{ // Test 0: Environment set wins even when the keychain also holds it.
		Env: "from-env", Keychain: map[string]string{name: "from-keychain"}, WantResult: "from-env",
	}, { // Test 1: Keychain used when the environment is empty.
		Env: "", Keychain: map[string]string{name: "from-keychain"}, WantResult: "from-keychain",
	}, { // Test 2: Neither set resolves to empty.
		Env: "", WantResult: "",
	}, { // Test 3: A keychain error is treated as absent.
		Env: "", FailGet: errors.New("locked"), WantResult: "",
	}}
	for testNum, test := range tests {
		t.Run(fmt.Sprintf("test %d", testNum), func(t *testing.T) {
			t.Setenv(name, test.Env)
			data := test.Keychain
			if data == nil {
				data = map[string]string{}
			}
			s := NewWith(&fakeKeychain{data: data, failGet: test.FailGet})
			if diff := cmp.Diff(test.WantResult, s.Resolve(name)); diff != "" {
				t.Errorf("Resolve mismatch (-want +got):\n%s", diff)
			}
		})
	}
}

// TestSource verifies Source names where a value would be read from.
func TestSource(t *testing.T) { //nolint:tparallel // Subtests call t.Setenv.
	const name = "WHOTOASK_TEST_TOKEN"
	tests := []struct {
		Env        string
		WantResult string
		InKeychain bool
	}{{ // Test 0: Environment wins.
		Env: "x", InKeychain: true, WantResult: "env",
	}, { // Test 1: Keychain when the environment is empty.
		Env: "", InKeychain: true, WantResult: "keychain",
	}, { // Test 2: Neither.
		Env: "", InKeychain: false, WantResult: "",
	}}
	for testNum, test := range tests {
		t.Run(fmt.Sprintf("test %d", testNum), func(t *testing.T) {
			t.Setenv(name, test.Env)
			data := map[string]string{}
			if test.InKeychain {
				data[name] = "v"
			}
			s := NewWith(&fakeKeychain{data: data})
			if diff := cmp.Diff(test.WantResult, s.Source(name)); diff != "" {
				t.Errorf("Source mismatch (-want +got):\n%s", diff)
			}
		})
	}
}

// TestSaveWritesToKeychain verifies Save stores a value the keychain then
// resolves when the environment is empty.
func TestSaveWritesToKeychain(t *testing.T) {
	const name = "WHOTOASK_TEST_TOKEN"
	t.Setenv(name, "")
	kc := &fakeKeychain{data: map[string]string{}}
	s := NewWith(kc)
	if err := s.Save(name, "stored"); err != nil {
		t.Fatalf("Save: %v", err)
	}
	if got := kc.data[name]; got != "stored" {
		t.Errorf("keychain[%s] = %q, want %q", name, got, "stored")
	}
	if got := s.Resolve(name); got != "stored" {
		t.Errorf("Resolve after Save = %q, want %q", got, "stored")
	}
}

// TestNewWithNilPanics verifies a nil keychain is a wiring error.
func TestNewWithNilPanics(t *testing.T) {
	t.Parallel()
	defer func() {
		if recover() == nil {
			t.Error("NewWith(nil) did not panic")
		}
	}()
	NewWith(nil)
}

// TestStored verifies only a missing entry reads as nothing stored, so a keychain that
// refuses is never taken for an empty one.
func TestStored(t *testing.T) {
	t.Parallel()
	locked := errors.New("exit status 36")
	tests := []struct {
		Data       map[string]string
		Fail       error
		WantResult bool
		Want       error
	}{{ // Test 0: An entry is there.
		Data: map[string]string{"N": "v"}, WantResult: true,
	}, { // Test 1: No entry is there.
	}, { // Test 2: The keychain refuses.
		Data: map[string]string{"N": "v"}, Fail: locked, Want: locked,
	}, { // Test 3: No keychain answers.
		Fail: ErrNoKeychain, Want: ErrNoKeychain,
	}}
	for testNum, test := range tests {
		t.Run(fmt.Sprintf("test %d", testNum), func(t *testing.T) {
			t.Parallel()
			got, err := NewWith(&fakeKeychain{data: test.Data, failGet: test.Fail}).Stored("N")
			if got != test.WantResult || !errors.Is(err, test.Want) {
				t.Errorf("Stored = %t, %v; want %t, %v", got, err, test.WantResult, test.Want)
			}
		})
	}
}

// TestExplain verifies a machine with no keychain is told from a keychain that
// refuses, and that a missing entry stays a missing entry.
func TestExplain(t *testing.T) {
	t.Parallel()
	desktop := runtime.GOOS == "darwin" || runtime.GOOS == "windows"
	tests := []struct {
		Err      error
		WantNone bool
	}{{  // Test 0: No error.
	}, { // Test 1: A missing entry.
		Err: keyring.ErrNotFound,
	}, { // Test 2: A locked keychain.
		Err: errors.New("exit status 36: User interaction is not allowed"),
	}, { // Test 3: A platform with no keychain at all.
		Err: keyring.ErrUnsupportedPlatform, WantNone: true,
	}, { // Test 4: No session bus to dial.
		Err: &net.OpError{Op: "dial", Net: "unix", Err: errors.New("no such file or directory")}, WantNone: !desktop,
	}, { // Test 5: No program to start a session bus.
		Err: &exec.Error{Name: "dbus-launch", Err: exec.ErrNotFound}, WantNone: !desktop,
	}, { // Test 6: A session bus with no keychain on it.
		Err:      errors.New("The name org.freedesktop.secrets was not provided by any .service files"),
		WantNone: !desktop,
	}}
	for testNum, test := range tests {
		t.Run(fmt.Sprintf("test %d", testNum), func(t *testing.T) {
			t.Parallel()
			got := explain(test.Err)
			if !errors.Is(got, test.Err) {
				t.Errorf("explain(%v) = %v, want the cause kept", test.Err, got)
			}
			if none := errors.Is(got, ErrNoKeychain); none != test.WantNone {
				t.Errorf("explain(%v) says no keychain = %t, want %t", test.Err, none, test.WantNone)
			}
		})
	}
}
