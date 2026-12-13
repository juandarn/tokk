package daemon

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"sort"
	"sync"
	"sync/atomic"
	"time"

	"github.com/juandarn/tokk/internal/page"
	"github.com/juandarn/tokk/internal/protocol"
)

// Sessioner opens the tabs that back sessions. The browser implements it; a
// Server built on a Reader that does not has no session commands.
type Sessioner interface {
	NewTab(ctx context.Context) (*page.Tab, int, error)
	// Generation changes every time the browser is relaunched.
	Generation() int
	// Revive checks that the browser generation gen is still alive. When it
	// died it is relaunched and lost is true. A browser that cannot be
	// relaunched is a fatal error.
	Revive(gen int) (lost bool, err error)
}

// session is one persistent browser context with its page.
type session struct {
	id     string
	tab    *page.Tab
	gen    int // browser generation it was opened on
	order  int
	last   time.Time
	busy   bool
	closed bool               // closed while an act was running
	cancel context.CancelFunc // aborts the running act
	diff   []protocol.DiffEntry
	// handoff is the visible window the owner holds the session in, if any.
	handoff atomic.Pointer[Window]
}

// discard closes the session's window and its tab.
func (sess *session) discard() {
	if w := sess.handoff.Swap(nil); w != nil {
		w.Close()
	}
	sess.tab.Close()
}

type sessions struct {
	mu      sync.Mutex
	byID    map[string]*session
	opening int
	seq     int
	expired map[string]time.Duration // closed by the TTL, for a precise error
}

func newSessions() *sessions {
	return &sessions{byID: map[string]*session{}, expired: map[string]time.Duration{}}
}

func sessionError(reason, id, format string, args ...any) protocol.Response {
	r := fail(protocol.StatusSessionError, reason, fmt.Sprintf(format, args...))
	r.Session = id
	return r
}

func newID() string {
	var b [4]byte
	_, _ = rand.Read(b[:])
	return "s_" + hex.EncodeToString(b[:])
}

// openSession creates a session, refusing when the cap is reached.
func (s *Server) openSession(ctx context.Context) (*session, *protocol.Response) {
	ss := s.sess
	ss.mu.Lock()
	if len(ss.byID)+ss.opening >= s.cfg.MaxSessions {
		ss.mu.Unlock()
		r := fail(protocol.StatusSessionError, protocol.ReasonSessionLimit,
			fmt.Sprintf("%d sessions are open, the limit; close one first", s.cfg.MaxSessions))
		return nil, &r
	}
	ss.opening++
	ss.mu.Unlock()

	tab, gen, err := s.backend.NewTab(ctx)

	ss.mu.Lock()
	defer ss.mu.Unlock()
	ss.opening--
	if err != nil {
		r := fail(protocol.StatusFailed, protocol.ReasonBrowserUnavailable, err.Error())
		if pe, ok := err.(*protocol.Error); ok {
			r.Reason, r.Message = pe.Reason, pe.Message
		}
		return nil, &r
	}
	ss.seq++
	sess := &session{id: newID(), tab: tab, gen: gen, order: ss.seq, last: s.now()}
	for ss.byID[sess.id] != nil {
		sess.id = newID()
	}
	ss.byID[sess.id] = sess
	return sess, nil
}

// acquire takes the session for one act or read: it must exist, be inside its
// TTL, belong to the live browser and not be in use.
func (s *Server) acquire(id string) (*session, *protocol.Response) { return s.acquireFor(id, false) }

// acquireFor is acquire; allowHandoff lets the hand-off commands take a
// session whose window is open.
func (s *Server) acquireFor(id string, allowHandoff bool) (*session, *protocol.Response) {
	ss := s.sess
	ss.mu.Lock()
	sess := ss.byID[id]
	if sess != nil && s.now().Sub(sess.last) >= s.cfg.SessionTTL && !sess.busy && sess.handoff.Load() == nil {
		delete(ss.byID, id)
		ss.expired[id] = s.cfg.SessionTTL
		ss.mu.Unlock()
		sess.discard()
		ss.mu.Lock()
		sess = nil
	}
	switch {
	case sess == nil:
		ttl, was := ss.expired[id]
		ss.mu.Unlock()
		r := sessionError(protocol.ReasonSessionNotFound, id, "session %s does not exist or is closed", id)
		if was {
			r = sessionError(protocol.ReasonSessionExpired, id, "session %s was closed after %s idle", id, ttl)
		}
		return nil, &r
	case sess.handoff.Load() != nil && !allowHandoff:
		ss.mu.Unlock()
		r := handoffBusy(id)
		return nil, &r
	case sess.busy:
		ss.mu.Unlock()
		r := fail(protocol.StatusBusy, protocol.ReasonSessionBusy, fmt.Sprintf("session %s already has an act or read in progress", id))
		r.Session = id
		return nil, &r
	case sess.gen != s.backend.Generation():
		delete(ss.byID, id)
		ss.mu.Unlock()
		sess.discard()
		r := sessionError(protocol.ReasonSessionLost, id, "the browser restarted and session %s was lost; open a new one", id)
		return nil, &r
	}
	sess.busy = true
	sess.last = s.now()
	ss.mu.Unlock()
	return sess, nil
}

// release gives the session back and restarts its idle time.
func (s *Server) release(sess *session) {
	s.sess.mu.Lock()
	defer s.sess.mu.Unlock()
	sess.busy, sess.cancel = false, nil
	sess.last = s.now()
}

// drop forgets a session whose browser is gone.
func (s *Server) drop(sess *session) {
	s.sess.mu.Lock()
	delete(s.sess.byID, sess.id)
	s.sess.mu.Unlock()
	sess.discard()
}

func (s *Server) closeSession(id string) protocol.Response {
	ss := s.sess
	ss.mu.Lock()
	sess := ss.byID[id]
	if sess == nil {
		ss.mu.Unlock()
		return sessionError(protocol.ReasonSessionNotFound, id, "session %s does not exist or is closed", id)
	}
	delete(ss.byID, id)
	sess.closed = true
	if sess.cancel != nil {
		sess.cancel()
	}
	ss.mu.Unlock()
	sess.discard()
	return protocol.Response{V: protocol.Version, Status: protocol.StatusOK, Session: id}
}

func (s *Server) listSessions() protocol.Response {
	ss := s.sess
	ss.mu.Lock()
	all := make([]*session, 0, len(ss.byID))
	for _, sess := range ss.byID {
		all = append(all, sess)
	}
	now := s.now()
	sort.Slice(all, func(i, j int) bool { return all[i].order < all[j].order })
	infos := make([]protocol.SessionInfo, 0, len(all))
	for _, sess := range all {
		infos = append(infos, protocol.SessionInfo{Session: sess.id, IdleSeconds: int(now.Sub(sess.last) / time.Second)})
	}
	ss.mu.Unlock()
	// URL needs a CDP call, so it is read outside the lock.
	for i, sess := range all {
		infos[i].URL = sess.tab.URL()
	}
	return protocol.Response{V: protocol.Version, Status: protocol.StatusOK, Sessions: infos}
}

// sweep closes the sessions that sat idle for the TTL. A session in use is
// never closed by it.
func (s *Server) sweep() {
	ss := s.sess
	if ss == nil {
		return
	}
	now := s.now()
	var stale []*session
	ss.mu.Lock()
	for id, sess := range ss.byID {
		if !sess.busy && sess.handoff.Load() == nil && now.Sub(sess.last) >= s.cfg.SessionTTL {
			delete(ss.byID, id)
			ss.expired[id] = s.cfg.SessionTTL
			stale = append(stale, sess)
		}
	}
	ss.mu.Unlock()
	for _, sess := range stale {
		sess.discard()
	}
}

// janitor sweeps idle sessions until ctx ends, then closes every session.
func (s *Server) janitor(ctx context.Context) {
	every := min(max(s.cfg.SessionTTL/4, time.Second), time.Minute)
	t := time.NewTicker(every)
	defer t.Stop()
	for {
		select {
		case <-t.C:
			s.sweep()
		case <-ctx.Done():
			s.closeAll()
			return
		}
	}
}

func (s *Server) closeAll() {
	s.sess.mu.Lock()
	all := s.sess.byID
	s.sess.byID = map[string]*session{}
	s.sess.mu.Unlock()
	for _, sess := range all {
		if sess.cancel != nil {
			sess.cancel()
		}
		sess.discard()
	}
}
