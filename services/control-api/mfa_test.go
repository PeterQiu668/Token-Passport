package main

import (
	"bytes"
	"context"
	"encoding/base32"
	"errors"
	"testing"
	"time"
)

func newMFATestStore(t *testing.T) (*MemoryStore, *time.Time) {
	t.Helper()
	now := time.Date(2026, 9, 1, 12, 0, 0, 0, time.UTC)
	store, err := NewMemoryStore(MemoryStoreConfig{
		MasterKey: make([]byte, 32), Pepper: bytes.Repeat([]byte{7}, 32), KeyVersion: 1,
		Now: func() time.Time { return now }, MockProviderURL: "http://mock-provider:8090",
	})
	if err != nil {
		t.Fatal(err)
	}
	return store, &now
}

func testActor(store *MemoryStore, role Role) Actor {
	return Actor{TenantID: store.bootstrap.Tenant.ID, UserID: store.bootstrap.Users[role].ID, Role: role, AuthKind: "session"}
}

func decodeTOTPSecret(t *testing.T, encoded string) []byte {
	t.Helper()
	secret, err := base32.StdEncoding.WithPadding(base32.NoPadding).DecodeString(encoded)
	if err != nil {
		t.Fatal(err)
	}
	return secret
}

func TestTOTPRFC6238SHA1Vector(t *testing.T) {
	secret := []byte("12345678901234567890")
	if got := hotp(secret, uint64(59/30), 8); got != "94287082" {
		t.Fatalf("RFC 6238 vector=%s", got)
	}
}

func TestMFAEncryptedSeedHashedProofsAndReplayProtection(t *testing.T) {
	store, now := newMFATestStore(t)
	actor := testActor(store, RoleOwner)
	enrollment, err := store.BeginTOTPEnrollment(context.Background(), actor)
	if err != nil {
		t.Fatal(err)
	}
	secret := decodeTOTPSecret(t, enrollment.Secret)
	state := memoryMFAStateFor(store)
	state.mu.Lock()
	factor := state.factors[enrollment.FactorID]
	if factor == nil || bytes.Contains(factor.Ciphertext, secret) || len(factor.Nonce) < 12 {
		state.mu.Unlock()
		t.Fatal("TOTP seed was not stored as authenticated ciphertext")
	}
	state.mu.Unlock()

	otp := hotp(secret, uint64(now.Unix()/totpPeriodSeconds), totpDigits)
	confirmed, err := store.ConfirmTOTPEnrollment(context.Background(), actor, enrollment.FactorID, otp)
	if err != nil {
		t.Fatal(err)
	}
	if len(confirmed.RecoveryCodes) != mfaRecoveryCount {
		t.Fatalf("recovery codes=%d", len(confirmed.RecoveryCodes))
	}
	state.mu.Lock()
	for _, code := range confirmed.RecoveryCodes {
		if _, plaintextStored := state.recoveryCodes[enrollment.FactorID][code]; plaintextStored {
			state.mu.Unlock()
			t.Fatal("plaintext recovery code stored")
		}
	}
	state.mu.Unlock()

	challenge, err := store.CreateMFAChallenge(context.Background(), actor, "sensitive")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.VerifyMFAChallenge(context.Background(), actor, MFAVerificationInput{ChallengeToken: challenge.ChallengeToken, OTP: otp}); !errors.Is(err, errMFAInvalid) {
		t.Fatalf("replayed enrollment OTP error=%v", err)
	}
	*now = now.Add(30 * time.Second)
	nextOTP := hotp(secret, uint64(now.Unix()/totpPeriodSeconds), totpDigits)
	verification, err := store.VerifyMFAChallenge(context.Background(), actor, MFAVerificationInput{ChallengeToken: challenge.ChallengeToken, OTP: nextOTP})
	if err != nil {
		t.Fatal(err)
	}
	if err := store.RequireRecentMFA(context.Background(), actor, verification.VerificationToken); err != nil {
		t.Fatalf("recent verification rejected: %v", err)
	}
	if _, err := store.VerifyMFAChallenge(context.Background(), actor, MFAVerificationInput{ChallengeToken: challenge.ChallengeToken, OTP: nextOTP}); !errors.Is(err, errMFAInvalid) {
		t.Fatalf("challenge replay error=%v", err)
	}

	recoveryChallenge, err := store.CreateMFAChallenge(context.Background(), actor, "sensitive")
	if err != nil {
		t.Fatal(err)
	}
	code := confirmed.RecoveryCodes[0]
	if _, err := store.VerifyMFAChallenge(context.Background(), actor, MFAVerificationInput{ChallengeToken: recoveryChallenge.ChallengeToken, RecoveryCode: code}); err != nil {
		t.Fatal(err)
	}
	secondRecoveryChallenge, err := store.CreateMFAChallenge(context.Background(), actor, "sensitive")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.VerifyMFAChallenge(context.Background(), actor, MFAVerificationInput{ChallengeToken: secondRecoveryChallenge.ChallengeToken, RecoveryCode: code}); !errors.Is(err, errMFAInvalid) {
		t.Fatalf("recovery replay error=%v", err)
	}

	expired, err := store.CreateMFAChallenge(context.Background(), actor, "sensitive")
	if err != nil {
		t.Fatal(err)
	}
	*now = now.Add(mfaChallengeTTL + time.Second)
	if _, err := store.VerifyMFAChallenge(context.Background(), actor, MFAVerificationInput{ChallengeToken: expired.ChallengeToken, RecoveryCode: confirmed.RecoveryCodes[1]}); !errors.Is(err, errMFAInvalid) {
		t.Fatalf("expired challenge error=%v", err)
	}
}

func TestTOTPEnrollmentBlocksAfterFiveFailures(t *testing.T) {
	store, now := newMFATestStore(t)
	actor := testActor(store, RoleOwner)
	enrollment, err := store.BeginTOTPEnrollment(context.Background(), actor)
	if err != nil {
		t.Fatal(err)
	}
	for attempt := 1; attempt <= mfaMaxAttempts; attempt++ {
		if _, err := store.ConfirmTOTPEnrollment(context.Background(), actor, enrollment.FactorID, "abcdef"); !errors.Is(err, errMFAInvalid) {
			t.Fatalf("attempt %d error=%v", attempt, err)
		}
	}
	state := memoryMFAStateFor(store)
	state.mu.Lock()
	factor := state.factors[enrollment.FactorID]
	blocked := factor != nil && factor.Status == "blocked" && factor.EnrollmentAttempts == mfaMaxAttempts
	state.mu.Unlock()
	if !blocked {
		t.Fatal("TOTP enrollment did not block after the failure limit")
	}
	secret := decodeTOTPSecret(t, enrollment.Secret)
	validOTP := hotp(secret, uint64(now.Unix()/totpPeriodSeconds), totpDigits)
	if _, err := store.ConfirmTOTPEnrollment(context.Background(), actor, enrollment.FactorID, validOTP); !errors.Is(err, errMFAInvalid) {
		t.Fatalf("blocked enrollment accepted a valid OTP: %v", err)
	}
}
