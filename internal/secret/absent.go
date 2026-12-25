package secret

import (
	"errors"

	"github.com/zalando/go-keyring"
)

// Absent reports whether err, from a keychain read or delete, says there is no such
// entry. Any other error, such as a locked keychain, says nothing about whether the
// entry is there.
func Absent(err error) bool { return errors.Is(err, keyring.ErrNotFound) }

// InKeychain reports whether the keychain holds an entry under name that can be read
// now, which is what a run that asks nobody anything depends on.
func (s *Store) InKeychain(name string) bool {
	_, err := s.kc.Get(name)
	return err == nil
}
