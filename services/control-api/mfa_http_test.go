package main

import (
	"bytes"
	"encoding/base32"
	"encoding/json"
	"log"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func mfaHTTPRequest(handler http.Handler, bearer, method, path, body, verification string) *httptest.ResponseRecorder {
	request := httptest.NewRequest(method, path, strings.NewReader(body))
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set("Authorization", "Bearer "+bearer)
	if verification != "" {
		request.Header.Set("X-MFA-Verification", verification)
	}
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, request)
	return response
}

func TestPrivilegedSensitiveOperationsFailClosedUntilRecentMFA(t *testing.T) {
	store, now := newMFATestStore(t)
	owner := testActor(store, RoleOwner)
	ownerToken, _, err := store.IssueBrowserSession(t.Context(), owner)
	if err != nil {
		t.Fatal(err)
	}
	handler := NewServer(store, ServerConfig{DemoSessions: false})
	blocked := mfaHTTPRequest(handler, ownerToken, http.MethodPost, "/api/relay-keys", `{"name":"blocked"}`, "")
	if blocked.Code != http.StatusForbidden || !strings.Contains(blocked.Body.String(), `"code":"MFA_REQUIRED"`) {
		t.Fatalf("missing MFA status=%d body=%s", blocked.Code, blocked.Body.String())
	}

	enroll := mfaHTTPRequest(handler, ownerToken, http.MethodPost, "/api/mfa/totp/enroll", `{}`, "")
	if enroll.Code != http.StatusCreated {
		t.Fatalf("enroll status=%d body=%s", enroll.Code, enroll.Body.String())
	}
	var enrollment TOTPEnrollment
	if err := json.Unmarshal(enroll.Body.Bytes(), &enrollment); err != nil {
		t.Fatal(err)
	}
	if enrollment.ProductionSecurity != "BLOCKED_KMS_MTLS" {
		t.Fatalf("production security=%q", enrollment.ProductionSecurity)
	}
	secret, err := base32.StdEncoding.WithPadding(base32.NoPadding).DecodeString(enrollment.Secret)
	if err != nil {
		t.Fatal(err)
	}
	otp := hotp(secret, uint64(now.Unix()/totpPeriodSeconds), totpDigits)
	confirmBody, _ := json.Marshal(map[string]string{"factor_id": enrollment.FactorID, "otp": otp})
	confirm := mfaHTTPRequest(handler, ownerToken, http.MethodPost, "/api/mfa/totp/confirm", string(confirmBody), "")
	if confirm.Code != http.StatusOK {
		t.Fatalf("confirm status=%d body=%s", confirm.Code, confirm.Body.String())
	}

	*now = now.Add(30 * time.Second)
	challenge := mfaHTTPRequest(handler, ownerToken, http.MethodPost, "/api/mfa/challenges", `{"purpose":"sensitive"}`, "")
	var challengeValue MFAChallenge
	if challenge.Code != http.StatusCreated || json.Unmarshal(challenge.Body.Bytes(), &challengeValue) != nil {
		t.Fatalf("challenge status=%d body=%s", challenge.Code, challenge.Body.String())
	}
	verifyBody, _ := json.Marshal(map[string]string{"challenge_token": challengeValue.ChallengeToken, "otp": hotp(secret, uint64(now.Unix()/totpPeriodSeconds), totpDigits)})
	verified := mfaHTTPRequest(handler, ownerToken, http.MethodPost, "/api/mfa/verify", string(verifyBody), "")
	var verification MFAVerification
	if verified.Code != http.StatusOK || json.Unmarshal(verified.Body.Bytes(), &verification) != nil {
		t.Fatalf("verify status=%d body=%s", verified.Code, verified.Body.String())
	}
	allowed := mfaHTTPRequest(handler, ownerToken, http.MethodPost, "/api/relay-keys", `{"name":"after-mfa"}`, verification.VerificationToken)
	if allowed.Code != http.StatusCreated {
		t.Fatalf("recent MFA status=%d body=%s", allowed.Code, allowed.Body.String())
	}
	*now = now.Add(mfaVerificationTTL + time.Second)
	expired := mfaHTTPRequest(handler, ownerToken, http.MethodPost, "/api/relay-keys", `{"name":"expired"}`, verification.VerificationToken)
	if expired.Code != http.StatusForbidden {
		t.Fatalf("expired verification status=%d body=%s", expired.Code, expired.Body.String())
	}
}

func TestMFAEndpointsAndLogsDoNotRecordSeedOrOTP(t *testing.T) {
	store, now := newMFATestStore(t)
	actor := testActor(store, RoleAdmin)
	token, _, err := store.IssueBrowserSession(t.Context(), actor)
	if err != nil {
		t.Fatal(err)
	}
	var output bytes.Buffer
	handler := NewServer(store, ServerConfig{DemoSessions: false, Logger: log.New(&output, "", 0)})
	enroll := mfaHTTPRequest(handler, token, http.MethodPost, "/api/mfa/totp/enroll", `{}`, "")
	var enrollment TOTPEnrollment
	if err := json.Unmarshal(enroll.Body.Bytes(), &enrollment); err != nil {
		t.Fatal(err)
	}
	secret, err := base32.StdEncoding.WithPadding(base32.NoPadding).DecodeString(enrollment.Secret)
	if err != nil {
		t.Fatal(err)
	}
	otp := hotp(secret, uint64(now.Unix()/totpPeriodSeconds), totpDigits)
	body, _ := json.Marshal(map[string]string{"factor_id": enrollment.FactorID, "otp": otp})
	response := mfaHTTPRequest(handler, token, http.MethodPost, "/api/mfa/totp/confirm", string(body), "")
	if response.Code != http.StatusOK {
		t.Fatalf("confirm status=%d body=%s", response.Code, response.Body.String())
	}
	logText := output.String()
	if strings.Contains(logText, enrollment.Secret) || strings.Contains(logText, otp) || strings.Contains(logText, "otpauth://") {
		t.Fatalf("MFA secret material reached logs: %s", logText)
	}
}
