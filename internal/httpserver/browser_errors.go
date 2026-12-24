package httpserver

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/raisestracker/raises/internal/inbox"
	"github.com/raisestracker/raises/web"
)

// Browser error reports arrive with a public key, so every limit here assumes
// the caller may be hostile: the key only selects a project, the Origin must
// be one the project listed, and per-key, per-IP and per-project budgets
// bound what a copied key can do.
const (
	browserBodyLimit         = 8 << 10
	browserPerKeyLimit       = 60
	browserPerIPLimit        = 10
	browserProjectDailyLimit = 2000
	browserLimiterMaxEntries = 4096
	browserAuthFailPerIP     = 30
)

// windowLimiter is a fixed-window counter with bounded state, separate from
// the server's main limiter.
type windowLimiter struct {
	mu         sync.Mutex
	window     time.Duration
	maxEntries int
	entries    map[string]requestWindow
	now        func() time.Time
}

func newWindowLimiter(window time.Duration, maxEntries int) *windowLimiter {
	return &windowLimiter{window: window, maxEntries: maxEntries, entries: map[string]requestWindow{}, now: time.Now}
}

func (l *windowLimiter) allow(key string, limit int) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	now := l.now()
	entry, ok := l.entries[key]
	if !ok || now.Sub(entry.Started) >= l.window {
		if !ok && len(l.entries) >= l.maxEntries {
			l.evictLocked(now)
		}
		entry = requestWindow{Started: now}
	}
	if entry.Count >= limit {
		return false
	}
	entry.Count++
	l.entries[key] = entry
	return true
}

// over reports whether key's current window is exhausted without recording
// a hit or creating state.
func (l *windowLimiter) over(key string, limit int) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	entry, ok := l.entries[key]
	return ok && l.now().Sub(entry.Started) < l.window && entry.Count >= limit
}

func (l *windowLimiter) evictLocked(now time.Time) {
	for k, v := range l.entries {
		if now.Sub(v.Started) >= l.window {
			delete(l.entries, k)
		}
	}
	if len(l.entries) < l.maxEntries {
		return
	}
	oldest, first := "", true
	var oldestStart time.Time
	for k, v := range l.entries {
		if first || v.Started.Before(oldestStart) {
			oldest, oldestStart, first = k, v.Started, false
		}
	}
	delete(l.entries, oldest)
}

func setBrowserCORS(w http.ResponseWriter, origin string) {
	h := w.Header()
	h.Set("Access-Control-Allow-Origin", origin)
	h.Set("Access-Control-Allow-Methods", "POST, OPTIONS")
	h.Set("Access-Control-Allow-Headers", "Content-Type")
	h.Set("Access-Control-Max-Age", "86400")
}

// browserKeyFor resolves the request's key and checks its Origin. It writes
// the error response itself and reports false when the request must stop.
func (s *Server) browserKeyFor(w http.ResponseWriter, r *http.Request) (inbox.App, string, string, bool) {
	w.Header().Add("Vary", "Origin")
	key := strings.TrimSpace(r.URL.Query().Get("key"))
	if key == "" {
		writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "missing key"})
		return inbox.App{}, "", "", false
	}
	// Browser key failures use their own budget: a page shipping a revoked
	// key to many visitors must not spend the auth-failure budget that
	// server ingestion and agent routes share.
	ipKey := "authfail:" + clientIP(r)
	if s.browserAuthFail.over(ipKey, browserAuthFailPerIP) {
		tooManyRequests(w)
		return inbox.App{}, "", "", false
	}
	app, keyID, origins, err := s.store.AppByBrowserKey(r.Context(), key)
	if err != nil {
		if errors.Is(err, inbox.ErrUnauthorized) {
			if !s.browserAuthFail.allow(ipKey, browserAuthFailPerIP) {
				tooManyRequests(w)
				return inbox.App{}, "", "", false
			}
			writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "invalid key"})
			return inbox.App{}, "", "", false
		}
		s.logger.Error("auth browser key", "error", err)
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "could not store error"})
		return inbox.App{}, "", "", false
	}
	// Charge the per-IP window before the origin check, so wrong-origin
	// requests and preflights with a copied key are bounded too.
	if !s.browserPerIP.allow(keyID+":"+clientIP(r), browserPerIPLimit) {
		tooManyRequests(w)
		return inbox.App{}, "", "", false
	}
	origin, err := inbox.NormalizeOrigin(r.Header.Get("Origin"))
	if err != nil || !slices.Contains(origins, origin) {
		writeJSON(w, http.StatusForbidden, map[string]string{"error": "origin not allowed for this key"})
		return inbox.App{}, "", "", false
	}
	return app, keyID, origin, true
}

func (s *Server) browserErrorPreflight(w http.ResponseWriter, r *http.Request) {
	if _, _, origin, ok := s.browserKeyFor(w, r); ok {
		setBrowserCORS(w, origin)
		w.WriteHeader(http.StatusNoContent)
	}
}

func (s *Server) createBrowserError(w http.ResponseWriter, r *http.Request) {
	app, keyID, origin, ok := s.browserKeyFor(w, r)
	if !ok {
		return
	}
	setBrowserCORS(w, origin)
	// Per-key windows live in their own limiter, keyed only by authenticated
	// key IDs, so rotating client IPs cannot evict them.
	if !s.browserPerKey.allow(keyID, browserPerKeyLimit) {
		tooManyRequests(w)
		return
	}
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, browserBodyLimit))
	if err != nil {
		var tooLarge *http.MaxBytesError
		if errors.As(err, &tooLarge) {
			writeJSON(w, http.StatusRequestEntityTooLarge, map[string]string{"error": "request body too large"})
			return
		}
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "could not read request body"})
		return
	}
	var report inbox.BrowserReport
	if err := json.Unmarshal(body, &report); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid json"})
		return
	}
	if strings.TrimSpace(report.Message) == "" && strings.TrimSpace(report.Stack) == "" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "message or stack is required"})
		return
	}
	if inbox.IsBrowserNoise(report) {
		writeJSON(w, http.StatusAccepted, map[string]string{"status": "ignored"})
		return
	}
	if !s.browserDaily.allow("project:"+app.ID, browserProjectDailyLimit) {
		w.Header().Set("Retry-After", "3600")
		writeJSON(w, http.StatusTooManyRequests, map[string]string{"error": "daily browser error budget reached"})
		return
	}
	result, err := s.store.IngestBrowserForApp(r.Context(), app, inbox.BrowserNotice(report))
	if errors.Is(err, inbox.ErrLimit) {
		w.Header().Set("Retry-After", "3600")
		writeJSON(w, http.StatusTooManyRequests, map[string]string{"error": "browser error-group limit reached"})
		return
	}
	if err != nil {
		s.logger.Error("ingest browser error", "error", err)
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "could not store error"})
		return
	}
	// The page gets no group details back: the key is public.
	status := "stored"
	if !result.Created {
		status = "grouped"
	}
	writeJSON(w, http.StatusAccepted, map[string]string{"status": status})
}

func (s *Server) browserScript(w http.ResponseWriter, r *http.Request) {
	body, err := web.FS.ReadFile("browser.js")
	if err != nil {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Content-Type", "application/javascript; charset=utf-8")
	w.Header().Set("Cache-Control", "public, max-age=3600")
	w.Header().Set("Cross-Origin-Resource-Policy", "cross-origin")
	w.Header().Set("Access-Control-Allow-Origin", "*")
	etag := weakETag(body)
	w.Header().Set("ETag", etag)
	if ifNoneMatchMatches(r.Header.Values("If-None-Match"), etag) {
		w.WriteHeader(http.StatusNotModified)
		return
	}
	_, _ = w.Write(body)
}

func (s *Server) listBrowserKeys(w http.ResponseWriter, r *http.Request) {
	userID, ok := s.agentUser(w, r)
	if !ok {
		return
	}
	keys, err := s.store.ListBrowserKeys(r.Context(), userID, r.PathValue("id"))
	if err != nil {
		s.writeStoreError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, keys)
}

func (s *Server) createBrowserKey(w http.ResponseWriter, r *http.Request) {
	userID, ok := s.agentUser(w, r)
	if !ok {
		return
	}
	var req struct {
		Origins []string `json:"origins"`
	}
	if !decodeJSON(w, r, &req) {
		return
	}
	key, err := s.store.CreateBrowserKey(r.Context(), userID, r.PathValue("id"), req.Origins)
	if err != nil {
		s.writeStoreError(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, key)
}

func (s *Server) revokeBrowserKey(w http.ResponseWriter, r *http.Request) {
	userID, ok := s.agentUser(w, r)
	if !ok {
		return
	}
	if err := s.store.RevokeBrowserKey(r.Context(), userID, r.PathValue("id"), r.PathValue("key_id")); err != nil {
		s.writeStoreError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
