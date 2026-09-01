package main

import (
	"net/http"
	"strings"
)

func (s *Server) mfaRoute(w http.ResponseWriter, r *http.Request) {
	actor, ok := s.actor(w, r)
	if !ok {
		return
	}
	store, ok := s.store.(mfaStore)
	if !ok {
		s.writeError(w, r, errUnavailable)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	switch {
	case r.URL.Path == "/api/mfa/totp/enroll" && r.Method == http.MethodPost:
		result, err := store.BeginTOTPEnrollment(r.Context(), actor)
		if err != nil {
			s.writeError(w, r, err)
			return
		}
		writeJSON(w, http.StatusCreated, result)
	case r.URL.Path == "/api/mfa/totp/confirm" && r.Method == http.MethodPost:
		var input struct {
			FactorID string `json:"factor_id"`
			OTP      string `json:"otp"`
		}
		if decodeJSON(r, &input) != nil {
			s.writeError(w, r, errInvalid)
			return
		}
		result, err := store.ConfirmTOTPEnrollment(r.Context(), actor, input.FactorID, input.OTP)
		if err != nil {
			s.writeError(w, r, err)
			return
		}
		writeJSON(w, http.StatusOK, result)
	case r.URL.Path == "/api/mfa/challenges" && r.Method == http.MethodPost:
		var input struct {
			Purpose string `json:"purpose"`
		}
		if decodeJSON(r, &input) != nil {
			s.writeError(w, r, errInvalid)
			return
		}
		result, err := store.CreateMFAChallenge(r.Context(), actor, input.Purpose)
		if err != nil {
			s.writeError(w, r, err)
			return
		}
		writeJSON(w, http.StatusCreated, result)
	case r.URL.Path == "/api/mfa/verify" && r.Method == http.MethodPost:
		var input struct {
			ChallengeToken string `json:"challenge_token"`
			OTP            string `json:"otp"`
			RecoveryCode   string `json:"recovery_code"`
		}
		if decodeJSON(r, &input) != nil {
			s.writeError(w, r, errInvalid)
			return
		}
		result, err := store.VerifyMFAChallenge(r.Context(), actor, MFAVerificationInput{ChallengeToken: input.ChallengeToken, OTP: input.OTP, RecoveryCode: input.RecoveryCode})
		if err != nil {
			s.writeError(w, r, err)
			return
		}
		writeJSON(w, http.StatusOK, result)
	case r.URL.Path == "/api/mfa/status" && r.Method == http.MethodGet:
		result, err := store.MFAStatus(r.Context(), actor)
		if err != nil {
			s.writeError(w, r, err)
			return
		}
		writeJSON(w, http.StatusOK, result)
	default:
		s.writeError(w, r, errNotFound)
	}
}

func (s *Server) enforceRecentMFA(w http.ResponseWriter, r *http.Request) bool {
	// Demo sessions preserve deterministic Release 0 fixtures. Public and
	// production configurations disable DemoSessions and fail closed here.
	if s.cfg.DemoSessions || !isSensitiveMFARequest(r) {
		return true
	}
	actor, ok := s.actor(w, r)
	if !ok {
		return false
	}
	store, ok := s.store.(mfaStore)
	if !ok {
		s.writeError(w, r, errUnavailable)
		return false
	}
	if err := store.RequireRecentMFA(r.Context(), actor, strings.TrimSpace(r.Header.Get("X-MFA-Verification"))); err != nil {
		s.writeError(w, r, err)
		return false
	}
	return true
}

func isSensitiveMFARequest(r *http.Request) bool {
	path, method := r.URL.Path, r.Method
	if path == "/api/tenants" && method == http.MethodPost {
		return true
	}
	if strings.HasPrefix(path, "/api/tenants/") && method != http.MethodGet {
		return true
	}
	if path == "/api/relay-keys" && method == http.MethodPost {
		return true
	}
	if strings.HasPrefix(path, "/api/relay-keys/") && method == http.MethodDelete {
		return true
	}
	if path == "/api/passport/connections" && method == http.MethodPost {
		return true
	}
	if strings.HasPrefix(path, "/api/passport/connections/") && (method == http.MethodPost || method == http.MethodDelete) {
		return true
	}
	return strings.HasPrefix(path, "/api/admin/") && method != http.MethodGet
}
