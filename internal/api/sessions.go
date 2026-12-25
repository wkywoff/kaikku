package api

import (
	"sync"
	"time"
)

const sessionBreak = 30 * time.Minute

type sessionStarts struct {
	mu   sync.Mutex
	last map[string]time.Time
}

func (s *sessionStarts) begins(userID string, now time.Time) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.last == nil {
		s.last = map[string]time.Time{}
	}
	last, known := s.last[userID]
	s.last[userID] = now
	return !known || now.Sub(last) >= sessionBreak
}

func (s *Server) listenerSeen(userID string) {
	if s.Streams != nil && s.Streams.Wake != nil && s.sessions.begins(userID, time.Now()) {
		s.Streams.Wake()
	}
}
