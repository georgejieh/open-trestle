// Package accounts maps sign-in email addresses to account IDs.
package accounts

import (
	"errors"
	"strings"
)

// ErrNotFound reports an email address with no account.
var ErrNotFound = errors.New("accounts: not found")

// Store keeps account IDs by email address. It is built in memory at start-up.
type Store struct {
	byEmail map[string]string
}

// NewStore returns an empty store.
func NewStore() *Store {
	return &Store{byEmail: map[string]string{}}
}

// normalize makes email lookups ignore surrounding space and letter case.
func normalize(email string) string {
	return strings.ToLower(strings.TrimSpace(email))
}

// Register records the account ID for an email address.
func (s *Store) Register(email, id string) {
	s.byEmail[normalize(email)] = id
}

// Lookup returns the account ID for an email address.
func (s *Store) Lookup(email string) (string, error) {
	id, ok := s.byEmail[normalize(email)]
	if !ok {
		return "", ErrNotFound
	}
	return id, nil
}
