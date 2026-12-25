package secret

// InKeychain reports whether the keychain holds an entry under name that can be read
// now, which is what a run that asks nobody anything depends on.
func (s *Store) InKeychain(name string) bool {
	_, err := s.kc.Get(name)
	return err == nil
}
