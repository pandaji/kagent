package main

import (
	"context"
	"sync"
	"time"

	"github.com/go-logr/logr"
	"sigs.k8s.io/agent-sandbox/clients/go/sandbox"
)

type sessionEntry struct {
	mu        sync.Mutex
	sandboxes map[string]sandbox.Handle
	lastUsed  time.Time
}

// SessionStore maps (MCP session ID × template name) to live sandbox handles.
type SessionStore struct {
	mu        sync.RWMutex
	sessions  map[string]*sessionEntry
	ttl       time.Duration
	k8s       *sandbox.K8sHelper
	cfg       Config
	log       logr.Logger
}

func NewSessionStore(ttl time.Duration, k8s *sandbox.K8sHelper, cfg Config, log logr.Logger) *SessionStore {
	return &SessionStore{
		sessions: make(map[string]*sessionEntry),
		ttl:      ttl,
		k8s:      k8s,
		cfg:      cfg,
		log:      log,
	}
}

// GetOrCreate returns the live sandbox handle for the given session+template, creating one if needed.
func (s *SessionStore) GetOrCreate(ctx context.Context, sessionID, template string) (sandbox.Handle, error) {
	s.mu.Lock()
	entry, ok := s.sessions[sessionID]
	if !ok {
		entry = &sessionEntry{
			sandboxes: make(map[string]sandbox.Handle),
			lastUsed:  time.Now(),
		}
		s.sessions[sessionID] = entry
	}
	s.mu.Unlock()

	entry.mu.Lock()
	defer entry.mu.Unlock()

	entry.lastUsed = time.Now()

	handle, exists := entry.sandboxes[template]
	if exists {
		if handle.IsReady() {
			return handle, nil
		}
		// Evict stale handle; best-effort close.
		closeCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		_ = handle.Close(closeCtx)
		cancel()
		delete(entry.sandboxes, template)
	}

	sb, err := s.createSandbox(ctx, template)
	if err != nil {
		return nil, err
	}
	entry.sandboxes[template] = sb
	s.log.Info("created sandbox", "session", sessionID, "template", template)
	return sb, nil
}

func (s *SessionStore) createSandbox(ctx context.Context, template string) (sandbox.Handle, error) {
	opts := sandbox.Options{
		TemplateName:        template,
		Namespace:           s.cfg.Namespace,
		K8sHelper:           s.k8s,
		GatewayName:         s.cfg.GatewayName,
		GatewayNamespace:    s.cfg.GatewayNamespace,
		SandboxReadyTimeout: s.cfg.SandboxReadyTimeout,
		Logger:              s.log,
	}
	sb, err := sandbox.New(ctx, opts)
	if err != nil {
		return nil, err
	}
	if err := sb.Open(ctx); err != nil {
		return nil, err
	}
	return sb, nil
}

// DeleteSession closes all sandboxes for the given session and removes it from the store.
func (s *SessionStore) DeleteSession(ctx context.Context, sessionID string) {
	s.mu.Lock()
	entry, ok := s.sessions[sessionID]
	if ok {
		delete(s.sessions, sessionID)
	}
	s.mu.Unlock()

	if !ok {
		return
	}

	entry.mu.Lock()
	defer entry.mu.Unlock()

	for template, handle := range entry.sandboxes {
		closeCtx, cancel := context.WithTimeout(ctx, 30*time.Second)
		if err := handle.Close(closeCtx); err != nil {
			s.log.Error(err, "closing sandbox on session delete", "session", sessionID, "template", template)
		}
		cancel()
	}
}

// Shutdown closes all active sessions and their sandboxes.
func (s *SessionStore) Shutdown(ctx context.Context) {
	s.mu.Lock()
	ids := make([]string, 0, len(s.sessions))
	for id := range s.sessions {
		ids = append(ids, id)
	}
	s.mu.Unlock()

	for _, id := range ids {
		s.DeleteSession(ctx, id)
	}
}

// RunGC runs periodically and evicts sessions idle longer than the TTL.
func (s *SessionStore) RunGC(ctx context.Context, interval time.Duration) {
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			s.gc(ctx)
		}
	}
}

func (s *SessionStore) gc(ctx context.Context) {
	s.mu.RLock()
	candidates := make([]string, 0)
	now := time.Now()
	for id, entry := range s.sessions {
		entry.mu.Lock()
		idle := now.Sub(entry.lastUsed)
		entry.mu.Unlock()
		if idle > s.ttl {
			candidates = append(candidates, id)
		}
	}
	s.mu.RUnlock()

	for _, id := range candidates {
		s.log.Info("GC: evicting idle session", "session", id)
		s.DeleteSession(ctx, id)
	}
}
