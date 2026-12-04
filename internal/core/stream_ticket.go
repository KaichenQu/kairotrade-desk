package core

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"sync"
	"time"
)

type streamTicket struct {
	user    User
	expires time.Time
}
type streamTickets struct {
	mu      sync.Mutex
	entries map[[32]byte]streamTicket
}

func (s *streamTickets) issue(user User, now time.Time) (string, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.entries == nil {
		s.entries = map[[32]byte]streamTicket{}
	}
	count := 0
	for key, entry := range s.entries {
		if !now.Before(entry.expires) {
			delete(s.entries, key)
		} else if entry.user.ID == user.ID {
			count++
		}
	}
	if count >= 4 || len(s.entries) >= 4096 || user.ID == "" {
		return "", false
	}
	var value [32]byte
	if _, err := rand.Read(value[:]); err != nil {
		return "", false
	}
	token := hex.EncodeToString(value[:])
	s.entries[sha256.Sum256([]byte(token))] = streamTicket{user, now.Add(30 * time.Second)}
	return token, true
}

func (s *streamTickets) consume(token string, now time.Time) (User, bool) {
	if len(token) != 64 {
		return User{}, false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	key := sha256.Sum256([]byte(token))
	entry, ok := s.entries[key]
	delete(s.entries, key)
	return entry.user, ok && now.Before(entry.expires)
}
