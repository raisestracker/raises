package httpserver

import (
	"errors"
	"net/http"
	"strconv"
	"time"

	"github.com/raisestracker/raises/internal/inbox"
	"github.com/raisestracker/raises/internal/outbound"
)

func (s *Server) createEvent(w http.ResponseWriter, r *http.Request) {
	token, ok := bearer(r)
	if !ok {
		writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "missing token"})
		return
	}
	// Gate on the failure budgets without charging successes; only the
	// post-auth per-token window below limits successful event creation.
	if s.preAuthLimited(r) {
		tooManyRequests(w)
		return
	}
	// Authenticate before minting any per-token state: invalid tokens must
	// neither bypass the limiter nor grow it. The resolved app is passed to
	// CreateEventForApp below to avoid a duplicate AppByToken lookup.
	app, err := s.store.AppByToken(r.Context(), token)
	if err != nil {
		if errors.Is(err, inbox.ErrUnauthorized) {
			if s.failedAuthLimited(r) {
				tooManyRequests(w)
				return
			}
			writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "invalid token"})
			return
		}
		s.writeStoreError(w, err)
		return
	}
	if !s.allowRequest("ingest:token:"+inbox.HashToken(token), postAuthIngestPerTokenLimit) {
		tooManyRequests(w)
		return
	}
	var req inbox.EventInput
	if !decodeJSON(w, r, &req) {
		return
	}
	event, err := s.store.CreateEventForApp(r.Context(), app, req)
	if errors.Is(err, inbox.ErrUnauthorized) {
		writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "invalid token"})
		return
	}
	if err != nil {
		s.writeStoreError(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, event)
}

func (s *Server) listEvents(w http.ResponseWriter, r *http.Request) {
	userID, ok := s.agentUser(w, r)
	if !ok {
		return
	}
	var since time.Time
	if raw := r.URL.Query().Get("since"); raw != "" {
		parsed, err := time.Parse(time.RFC3339, raw)
		if err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "since must be RFC3339"})
			return
		}
		since = parsed
	}
	limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
	events, err := s.store.ListEventsForUser(r.Context(), userID, r.URL.Query().Get("project"), r.URL.Query().Get("level"), since, limit)
	if err != nil {
		s.writeStoreError(w, err)
		return
	}
	if events == nil {
		events = []inbox.Event{}
	}
	writeJSON(w, http.StatusOK, events)
}

func (s *Server) getEvent(w http.ResponseWriter, r *http.Request) {
	userID, ok := s.agentUser(w, r)
	if !ok {
		return
	}
	event, err := s.store.GetEventForUser(r.Context(), userID, r.PathValue("id"))
	if err != nil {
		s.writeStoreError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, event)
}

func (s *Server) listWebhookEndpoints(w http.ResponseWriter, r *http.Request) {
	userID, ok := s.agentUser(w, r)
	if !ok {
		return
	}
	endpoints, err := s.store.ListWebhookEndpoints(r.Context(), userID)
	if err != nil {
		s.writeStoreError(w, err)
		return
	}
	if endpoints == nil {
		endpoints = []inbox.WebhookEndpoint{}
	}
	writeJSON(w, http.StatusOK, endpoints)
}

func (s *Server) createWebhookEndpoint(w http.ResponseWriter, r *http.Request) {
	userID, ok := s.agentUser(w, r)
	if !ok {
		return
	}
	var req struct {
		URL                 string   `json:"url"`
		Events              []string `json:"events"`
		AuthorizationHeader string   `json:"authorization_header"`
		AuthorizationValue  string   `json:"authorization_value"`
		ProjectIDs          []string `json:"project_ids"`
	}
	if !decodeJSON(w, r, &req) {
		return
	}
	if err := outbound.ValidateURL(req.URL); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	authorization := inbox.WebhookAuthorization{Header: req.AuthorizationHeader, Value: req.AuthorizationValue}
	endpoint, secret, err := s.store.CreateWebhookEndpoint(r.Context(), userID, req.URL, req.Events, authorization, req.ProjectIDs)
	if err != nil {
		s.writeStoreError(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, map[string]any{"endpoint": endpoint, "signing_secret": secret})
}

func (s *Server) updateWebhookEndpoint(w http.ResponseWriter, r *http.Request) {
	userID, ok := s.agentUser(w, r)
	if !ok {
		return
	}
	var req struct {
		URL                 string    `json:"url"`
		Events              []string  `json:"events"`
		Active              bool      `json:"active"`
		AuthorizationHeader *string   `json:"authorization_header"`
		AuthorizationValue  *string   `json:"authorization_value"`
		ProjectIDs          *[]string `json:"project_ids"`
	}
	if !decodeJSON(w, r, &req) {
		return
	}
	if err := outbound.ValidateURL(req.URL); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	var authorization *inbox.WebhookAuthorization
	if req.AuthorizationHeader != nil || req.AuthorizationValue != nil {
		if req.AuthorizationHeader == nil || req.AuthorizationValue == nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "authorization_header and authorization_value are required together"})
			return
		}
		authorization = &inbox.WebhookAuthorization{Header: *req.AuthorizationHeader, Value: *req.AuthorizationValue}
	}
	endpoint, err := s.store.UpdateWebhookEndpoint(r.Context(), userID, r.PathValue("id"), req.URL, req.Events, req.Active, authorization, req.ProjectIDs)
	if err != nil {
		s.writeStoreError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, endpoint)
}

func (s *Server) deleteWebhookEndpoint(w http.ResponseWriter, r *http.Request) {
	userID, ok := s.agentUser(w, r)
	if !ok {
		return
	}
	if err := s.store.DeleteWebhookEndpoint(r.Context(), userID, r.PathValue("id")); err != nil {
		s.writeStoreError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) rotateWebhookSecret(w http.ResponseWriter, r *http.Request) {
	userID, ok := s.agentUser(w, r)
	if !ok {
		return
	}
	secret, err := s.store.RotateWebhookSecret(r.Context(), userID, r.PathValue("id"))
	if err != nil {
		s.writeStoreError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"signing_secret": secret})
}

func (s *Server) testWebhookEndpoint(w http.ResponseWriter, r *http.Request) {
	userID, ok := s.agentUser(w, r)
	if !ok {
		return
	}
	if err := s.store.EnqueueWebhookTest(r.Context(), userID, r.PathValue("id")); err != nil {
		s.writeStoreError(w, err)
		return
	}
	w.WriteHeader(http.StatusAccepted)
}

func (s *Server) listWebhookDeliveries(w http.ResponseWriter, r *http.Request) {
	userID, ok := s.agentUser(w, r)
	if !ok {
		return
	}
	limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
	deliveries, err := s.store.ListWebhookDeliveriesForUser(r.Context(), userID, r.URL.Query().Get("state"), limit)
	if err != nil {
		s.writeStoreError(w, err)
		return
	}
	if deliveries == nil {
		deliveries = []inbox.WebhookDelivery{}
	}
	writeJSON(w, http.StatusOK, deliveries)
}

func (s *Server) retryWebhookDelivery(w http.ResponseWriter, r *http.Request) {
	userID, ok := s.agentUser(w, r)
	if !ok {
		return
	}
	if err := s.store.RetryWebhookDeliveryForUser(r.Context(), userID, r.PathValue("id")); err != nil {
		s.writeStoreError(w, err)
		return
	}
	w.WriteHeader(http.StatusAccepted)
}
