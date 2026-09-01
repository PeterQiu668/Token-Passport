package main

import (
	"net/http"
	"strings"
	"time"
)

func (s *Server) tenantCollection(w http.ResponseWriter, r *http.Request) {
	actor, ok := s.actor(w, r)
	if !ok {
		return
	}
	switch r.Method {
	case http.MethodPost:
		var input struct {
			Name   string `json:"name"`
			Mode   string `json:"mode"`
			Reason string `json:"reason"`
		}
		if decodeJSON(r, &input) != nil {
			s.writeError(w, r, errInvalid)
			return
		}
		tenant, membership, err := s.store.CreateTenant(r.Context(), actor, input.Name, input.Mode, input.Reason)
		if err != nil {
			s.writeError(w, r, err)
			return
		}
		writeJSON(w, http.StatusCreated, map[string]any{"tenant": tenant, "membership": membership})
	case http.MethodGet:
		items, err := s.store.ListTenants(r.Context(), actor)
		if err != nil {
			s.writeError(w, r, err)
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"data": items})
	default:
		w.Header().Set("Allow", "GET, POST")
		s.writeErrorStatus(w, r, errInvalid, http.StatusMethodNotAllowed)
	}
}

func (s *Server) tenantResource(w http.ResponseWriter, r *http.Request) {
	parts := splitPath(r.URL.Path)
	if len(parts) < 3 || parts[0] != "api" || parts[1] != "tenants" {
		s.writeError(w, r, errNotFound)
		return
	}
	actor, ok := s.actor(w, r)
	if !ok {
		return
	}
	tenantID := parts[2]
	if len(parts) == 3 {
		switch r.Method {
		case http.MethodGet:
			item, err := s.store.GetTenant(r.Context(), actor, tenantID)
			if err != nil {
				s.writeError(w, r, err)
				return
			}
			writeJSON(w, http.StatusOK, item)
		case http.MethodPatch:
			var input struct {
				Name    *string `json:"name"`
				Mode    *string `json:"mode"`
				Status  *string `json:"status"`
				Version int64   `json:"version"`
				Reason  string  `json:"reason"`
			}
			if decodeJSON(r, &input) != nil {
				s.writeError(w, r, errInvalid)
				return
			}
			item, err := s.store.UpdateTenant(r.Context(), actor, tenantID, TenantPatch{
				Name: input.Name, Mode: input.Mode, Status: input.Status, Version: input.Version, Reason: input.Reason,
			})
			if err != nil {
				s.writeError(w, r, err)
				return
			}
			writeJSON(w, http.StatusOK, item)
		default:
			w.Header().Set("Allow", "GET, PATCH")
			s.writeErrorStatus(w, r, errInvalid, http.StatusMethodNotAllowed)
		}
		return
	}
	switch parts[3] {
	case "invitations":
		s.tenantInvitations(w, r, actor, tenantID, parts)
	case "members":
		s.tenantMembers(w, r, actor, tenantID, parts)
	case "audit":
		if len(parts) != 4 || r.Method != http.MethodGet {
			s.writeError(w, r, errNotFound)
			return
		}
		items, err := s.store.ListIdentityAudit(r.Context(), actor, tenantID)
		if err != nil {
			s.writeError(w, r, err)
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"data": items})
	default:
		s.writeError(w, r, errNotFound)
	}
}

func (s *Server) tenantInvitations(w http.ResponseWriter, r *http.Request, actor Actor, tenantID string, parts []string) {
	if len(parts) == 4 {
		switch r.Method {
		case http.MethodGet:
			items, err := s.store.ListInvitations(r.Context(), actor, tenantID)
			if err != nil {
				s.writeError(w, r, err)
				return
			}
			writeJSON(w, http.StatusOK, map[string]any{"data": items})
		case http.MethodPost:
			var input struct {
				Email          string `json:"email"`
				Role           Role   `json:"role"`
				ExpiresInHours int    `json:"expires_in_hours"`
				Reason         string `json:"reason"`
			}
			if decodeJSON(r, &input) != nil {
				s.writeError(w, r, errInvalid)
				return
			}
			if input.ExpiresInHours == 0 {
				input.ExpiresInHours = 72
			}
			item, token, err := s.store.CreateInvitation(r.Context(), actor, tenantID, input.Email, input.Role,
				time.Now().UTC().Add(time.Duration(input.ExpiresInHours)*time.Hour), input.Reason)
			if err != nil {
				s.writeError(w, r, err)
				return
			}
			w.Header().Set("Cache-Control", "no-store")
			writeJSON(w, http.StatusCreated, map[string]any{"invitation": item, "token": token})
		default:
			w.Header().Set("Allow", "GET, POST")
			s.writeErrorStatus(w, r, errInvalid, http.StatusMethodNotAllowed)
		}
		return
	}
	if len(parts) < 5 {
		s.writeError(w, r, errNotFound)
		return
	}
	invitationID := parts[4]
	if len(parts) == 5 && r.Method == http.MethodDelete {
		var input struct {
			Reason string `json:"reason"`
		}
		if decodeJSON(r, &input) != nil {
			s.writeError(w, r, errInvalid)
			return
		}
		item, err := s.store.RevokeInvitation(r.Context(), actor, tenantID, invitationID, input.Reason)
		if err != nil {
			s.writeError(w, r, err)
			return
		}
		writeJSON(w, http.StatusOK, item)
		return
	}
	if len(parts) == 6 && parts[5] == "resend" && r.Method == http.MethodPost {
		var input struct {
			ExpiresInHours int    `json:"expires_in_hours"`
			Reason         string `json:"reason"`
		}
		if decodeJSON(r, &input) != nil {
			s.writeError(w, r, errInvalid)
			return
		}
		if input.ExpiresInHours == 0 {
			input.ExpiresInHours = 72
		}
		item, token, err := s.store.ResendInvitation(r.Context(), actor, tenantID, invitationID, input.Reason,
			time.Now().UTC().Add(time.Duration(input.ExpiresInHours)*time.Hour))
		if err != nil {
			s.writeError(w, r, err)
			return
		}
		w.Header().Set("Cache-Control", "no-store")
		writeJSON(w, http.StatusOK, map[string]any{"invitation": item, "token": token})
		return
	}
	s.writeError(w, r, errNotFound)
}

func (s *Server) acceptInvitation(w http.ResponseWriter, r *http.Request) {
	parts := splitPath(r.URL.Path)
	if len(parts) != 4 || parts[0] != "api" || parts[1] != "invitations" || parts[3] != "accept" || r.Method != http.MethodPost {
		s.writeError(w, r, errNotFound)
		return
	}
	var input struct {
		Email       string `json:"email"`
		DisplayName string `json:"display_name"`
	}
	if decodeJSON(r, &input) != nil {
		s.writeError(w, r, errInvalid)
		return
	}
	item, err := s.store.AcceptInvitation(r.Context(), parts[2], input.Email, input.DisplayName)
	if err != nil {
		s.writeError(w, r, err)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, map[string]any{"membership": item})
}

func (s *Server) tenantMembers(w http.ResponseWriter, r *http.Request, actor Actor, tenantID string, parts []string) {
	if len(parts) == 4 && r.Method == http.MethodGet {
		items, err := s.store.ListMembers(r.Context(), actor, tenantID)
		if err != nil {
			s.writeError(w, r, err)
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"data": items})
		return
	}
	if len(parts) != 5 || (r.Method != http.MethodPatch && r.Method != http.MethodDelete) {
		s.writeError(w, r, errNotFound)
		return
	}
	var input struct {
		Role    *Role   `json:"role"`
		Status  *string `json:"status"`
		Version int64   `json:"version"`
		Reason  string  `json:"reason"`
	}
	if decodeJSON(r, &input) != nil {
		s.writeError(w, r, errInvalid)
		return
	}
	if r.Method == http.MethodDelete {
		status := "removed"
		input.Status = &status
	}
	item, err := s.store.UpdateMembership(r.Context(), actor, tenantID, parts[4], MembershipPatch{
		Role: input.Role, Status: input.Status, Version: input.Version, Reason: input.Reason,
	})
	if err != nil {
		s.writeError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, item)
}

func (s *Server) createDistributedWebSession(w http.ResponseWriter, r *http.Request) {
	if !s.internal(w, r) {
		return
	}
	store, ok := s.store.(distributedWebSessionStore)
	if !ok {
		s.writeErrorStatus(w, r, errUnavailable, http.StatusServiceUnavailable)
		return
	}
	var input struct {
		TenantID     string `json:"tenant_id"`
		UserID       string `json:"user_id"`
		ControlToken string `json:"control_token"`
		CSRFToken    string `json:"csrf_token"`
		TTLSeconds   int    `json:"ttl_seconds"`
	}
	if decodeJSON(r, &input) != nil {
		s.writeError(w, r, errInvalid)
		return
	}
	item, err := store.CreateDistributedWebSession(r.Context(), DistributedWebSessionInput{
		TenantID: input.TenantID, UserID: input.UserID, ControlToken: input.ControlToken,
		CSRFToken: input.CSRFToken, TTL: parseSessionTTL(input.TTLSeconds),
	})
	if err != nil {
		s.writeError(w, r, err)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusCreated, item)
}

func (s *Server) resolveDistributedWebSession(w http.ResponseWriter, r *http.Request) {
	if !s.internal(w, r) {
		return
	}
	store, ok := s.store.(distributedWebSessionStore)
	if !ok {
		s.writeErrorStatus(w, r, errUnavailable, http.StatusServiceUnavailable)
		return
	}
	var input struct {
		SessionToken string `json:"session_token"`
		CSRFToken    string `json:"csrf_token"`
	}
	if decodeJSON(r, &input) != nil || !validWebSessionToken(input.SessionToken) || len(input.CSRFToken) < 32 || len(input.CSRFToken) > 512 {
		s.writeError(w, r, errInvalid)
		return
	}
	item, err := store.ResolveDistributedWebSession(r.Context(), input.SessionToken, input.CSRFToken)
	if err != nil {
		s.writeError(w, r, err)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, item)
}

func (s *Server) revokeDistributedWebSession(w http.ResponseWriter, r *http.Request) {
	if !s.internal(w, r) {
		return
	}
	store, ok := s.store.(distributedWebSessionStore)
	if !ok {
		s.writeErrorStatus(w, r, errUnavailable, http.StatusServiceUnavailable)
		return
	}
	var input struct {
		SessionToken string `json:"session_token"`
	}
	if decodeJSON(r, &input) != nil || !validWebSessionToken(input.SessionToken) {
		s.writeError(w, r, errInvalid)
		return
	}
	if err := store.RevokeDistributedWebSession(r.Context(), input.SessionToken); err != nil {
		s.writeError(w, r, err)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(http.StatusNoContent)
}
func splitPath(path string) []string {
	raw := strings.Split(strings.Trim(path, "/"), "/")
	parts := make([]string, 0, len(raw))
	for _, part := range raw {
		if part != "" {
			parts = append(parts, part)
		}
	}
	return parts
}
