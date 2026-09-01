package main

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha1"
	"encoding/base32"
	"encoding/binary"
	"errors"
	"fmt"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	mfaChallengeTTL    = 5 * time.Minute
	mfaVerificationTTL = 15 * time.Minute
	mfaMaxAttempts     = 5
	mfaRecoveryCount   = 8
	totpPeriodSeconds  = int64(30)
	totpDigits         = 6
)

var (
	errMFARequired = errors.New("mfa required")
	errMFAInvalid  = errors.New("mfa invalid")
)

type mfaStore interface {
	BeginTOTPEnrollment(context.Context, Actor) (TOTPEnrollment, error)
	ConfirmTOTPEnrollment(context.Context, Actor, string, string) (MFAEnrollmentConfirmed, error)
	CreateMFAChallenge(context.Context, Actor, string) (MFAChallenge, error)
	VerifyMFAChallenge(context.Context, Actor, MFAVerificationInput) (MFAVerification, error)
	MFAStatus(context.Context, Actor) (MFAStatus, error)
	RequireRecentMFA(context.Context, Actor, string) error
}

type TOTPEnrollment struct {
	FactorID           string `json:"factor_id"`
	Secret             string `json:"secret"`
	OTPAuthURI         string `json:"otpauth_uri"`
	ProductionSecurity string `json:"production_security"`
}

type MFAEnrollmentConfirmed struct {
	FactorID      string    `json:"factor_id"`
	VerifiedAt    time.Time `json:"verified_at"`
	RecoveryCodes []string  `json:"recovery_codes"`
}

type MFAChallenge struct {
	ChallengeToken string    `json:"challenge_token"`
	Purpose        string    `json:"purpose"`
	ExpiresAt      time.Time `json:"expires_at"`
}

type MFAVerificationInput struct {
	ChallengeToken string
	OTP            string
	RecoveryCode   string
}

type MFAVerification struct {
	VerificationToken string    `json:"verification_token"`
	Purpose           string    `json:"purpose"`
	MFAVerifiedAt     time.Time `json:"mfa_verified_at"`
	ExpiresAt         time.Time `json:"expires_at"`
}

type MFAStatus struct {
	Enrolled           bool       `json:"enrolled"`
	FactorID           string     `json:"factor_id,omitempty"`
	Status             string     `json:"status"`
	VerifiedAt         *time.Time `json:"verified_at,omitempty"`
	ProductionSecurity string     `json:"production_security"`
}

type mfaFactorRecord struct {
	ID                 string
	TenantID           string
	UserID             string
	Status             string
	Ciphertext         []byte
	Nonce              []byte
	KeyVersion         int
	LastUsedStep       int64
	EnrollmentAttempts int
	CreatedAt          time.Time
	VerifiedAt         *time.Time
}

type mfaChallengeRecord struct {
	TenantID  string
	UserID    string
	Purpose   string
	Status    string
	Attempts  int
	ExpiresAt time.Time
}

type mfaVerificationRecord struct {
	TenantID   string
	UserID     string
	Purpose    string
	VerifiedAt time.Time
	ExpiresAt  time.Time
}

type memoryMFAState struct {
	mu            sync.Mutex
	factors       map[string]*mfaFactorRecord
	factorByUser  map[string]string
	challenges    map[string]*mfaChallengeRecord
	recoveryCodes map[string]map[string]bool
	verifications map[string]mfaVerificationRecord
}

var memoryMFAStates sync.Map

func memoryMFAStateFor(store *MemoryStore) *memoryMFAState {
	created := &memoryMFAState{
		factors: make(map[string]*mfaFactorRecord), factorByUser: make(map[string]string),
		challenges: make(map[string]*mfaChallengeRecord), recoveryCodes: make(map[string]map[string]bool),
		verifications: make(map[string]mfaVerificationRecord),
	}
	actual, _ := memoryMFAStates.LoadOrStore(store, created)
	return actual.(*memoryMFAState)
}

func (s *MemoryStore) BeginTOTPEnrollment(_ context.Context, actor Actor) (TOTPEnrollment, error) {
	if !s.activeMFAActor(actor) {
		return TOTPEnrollment{}, errForbidden
	}
	state := memoryMFAStateFor(s)
	state.mu.Lock()
	defer state.mu.Unlock()
	owner := mfaOwnerKey(actor)
	if id := state.factorByUser[owner]; id != "" && state.factors[id].Status != "disabled" {
		return TOTPEnrollment{}, errConflict
	}
	secret, encoded, err := newTOTPSecret()
	if err != nil {
		return TOTPEnrollment{}, err
	}
	defer clear(secret)
	id, err := randomID("mfa_")
	if err != nil {
		return TOTPEnrollment{}, err
	}
	ciphertext, nonce, err := s.box.encrypt(secret, mfaFactorAAD(actor.TenantID, actor.UserID, id, s.box.version))
	if err != nil {
		return TOTPEnrollment{}, err
	}
	now := s.now().UTC()
	state.factors[id] = &mfaFactorRecord{ID: id, TenantID: actor.TenantID, UserID: actor.UserID, Status: "pending", Ciphertext: ciphertext, Nonce: nonce, KeyVersion: s.box.version, LastUsedStep: -1, CreatedAt: now}
	state.factorByUser[owner] = id
	return newTOTPEnrollment(actor, id, encoded), nil
}

func (s *MemoryStore) ConfirmTOTPEnrollment(_ context.Context, actor Actor, factorID, otp string) (MFAEnrollmentConfirmed, error) {
	state := memoryMFAStateFor(s)
	state.mu.Lock()
	defer state.mu.Unlock()
	factor := state.factors[strings.TrimSpace(factorID)]
	if factor == nil || factor.TenantID != actor.TenantID || factor.UserID != actor.UserID || factor.Status != "pending" {
		return MFAEnrollmentConfirmed{}, errMFAInvalid
	}
	secret, err := s.box.decrypt(factor.Ciphertext, factor.Nonce, mfaFactorAAD(factor.TenantID, factor.UserID, factor.ID, factor.KeyVersion))
	if err != nil {
		return MFAEnrollmentConfirmed{}, errMFAInvalid
	}
	defer clear(secret)
	step, ok := validateTOTP(secret, otp, s.now().UTC(), factor.LastUsedStep)
	if !ok {
		factor.EnrollmentAttempts++
		if factor.EnrollmentAttempts >= mfaMaxAttempts {
			factor.Status = "blocked"
		}
		return MFAEnrollmentConfirmed{}, errMFAInvalid
	}
	codes, digests, err := createRecoveryCodes(s.pepper, factor)
	if err != nil {
		return MFAEnrollmentConfirmed{}, err
	}
	now := s.now().UTC()
	factor.Status, factor.LastUsedStep, factor.VerifiedAt = "active", step, &now
	state.recoveryCodes[factor.ID] = digests
	return MFAEnrollmentConfirmed{FactorID: factor.ID, VerifiedAt: now, RecoveryCodes: codes}, nil
}

func (s *MemoryStore) CreateMFAChallenge(_ context.Context, actor Actor, purpose string) (MFAChallenge, error) {
	purpose = normalizeMFAPurpose(purpose)
	if purpose == "" || !s.activeMFAActor(actor) {
		return MFAChallenge{}, errInvalid
	}
	state := memoryMFAStateFor(s)
	state.mu.Lock()
	defer state.mu.Unlock()
	id := state.factorByUser[mfaOwnerKey(actor)]
	if id == "" || state.factors[id].Status != "active" {
		return MFAChallenge{}, errMFARequired
	}
	token, err := randomToken("mfac_", 24)
	if err != nil {
		return MFAChallenge{}, err
	}
	expiresAt := s.now().UTC().Add(mfaChallengeTTL)
	state.challenges[mfaDigest(s.pepper, "challenge", token)] = &mfaChallengeRecord{TenantID: actor.TenantID, UserID: actor.UserID, Purpose: purpose, Status: "pending", ExpiresAt: expiresAt}
	return MFAChallenge{ChallengeToken: token, Purpose: purpose, ExpiresAt: expiresAt}, nil
}

func (s *MemoryStore) VerifyMFAChallenge(_ context.Context, actor Actor, input MFAVerificationInput) (MFAVerification, error) {
	state := memoryMFAStateFor(s)
	state.mu.Lock()
	defer state.mu.Unlock()
	challenge := state.challenges[mfaDigest(s.pepper, "challenge", input.ChallengeToken)]
	now := s.now().UTC()
	if challenge == nil || challenge.TenantID != actor.TenantID || challenge.UserID != actor.UserID || challenge.Status != "pending" || !now.Before(challenge.ExpiresAt) {
		return MFAVerification{}, errMFAInvalid
	}
	factor := state.factors[state.factorByUser[mfaOwnerKey(actor)]]
	if factor == nil || factor.Status != "active" {
		return MFAVerification{}, errMFAInvalid
	}
	valid := false
	var usedStep int64
	if input.OTP != "" && input.RecoveryCode == "" {
		secret, err := s.box.decrypt(factor.Ciphertext, factor.Nonce, mfaFactorAAD(factor.TenantID, factor.UserID, factor.ID, factor.KeyVersion))
		if err == nil {
			usedStep, valid = validateTOTP(secret, input.OTP, now, factor.LastUsedStep)
			clear(secret)
		}
	} else if input.RecoveryCode != "" && input.OTP == "" {
		digest := mfaDigest(s.pepper, "recovery|"+factor.TenantID+"|"+factor.UserID, input.RecoveryCode)
		used, exists := state.recoveryCodes[factor.ID][digest]
		valid = exists && !used
		if valid {
			state.recoveryCodes[factor.ID][digest] = true
		}
	}
	if !valid {
		challenge.Attempts++
		if challenge.Attempts >= mfaMaxAttempts {
			challenge.Status = "blocked"
		}
		return MFAVerification{}, errMFAInvalid
	}
	if input.OTP != "" {
		factor.LastUsedStep = usedStep
	}
	challenge.Status = "consumed"
	token, err := randomToken("mfav_", 24)
	if err != nil {
		return MFAVerification{}, err
	}
	expiresAt := now.Add(mfaVerificationTTL)
	state.verifications[mfaDigest(s.pepper, "verification", token)] = mfaVerificationRecord{TenantID: actor.TenantID, UserID: actor.UserID, Purpose: challenge.Purpose, VerifiedAt: now, ExpiresAt: expiresAt}
	return MFAVerification{VerificationToken: token, Purpose: challenge.Purpose, MFAVerifiedAt: now, ExpiresAt: expiresAt}, nil
}

func (s *MemoryStore) MFAStatus(_ context.Context, actor Actor) (MFAStatus, error) {
	state := memoryMFAStateFor(s)
	state.mu.Lock()
	defer state.mu.Unlock()
	factor := state.factors[state.factorByUser[mfaOwnerKey(actor)]]
	if factor == nil || factor.Status == "disabled" {
		return MFAStatus{Status: "not_enrolled", ProductionSecurity: "BLOCKED_KMS_MTLS"}, nil
	}
	return MFAStatus{Enrolled: factor.Status == "active", FactorID: factor.ID, Status: factor.Status, VerifiedAt: factor.VerifiedAt, ProductionSecurity: "BLOCKED_KMS_MTLS"}, nil
}

func (s *MemoryStore) RequireRecentMFA(_ context.Context, actor Actor, token string) error {
	if !s.actorRequiresMFA(actor) {
		return nil
	}
	if !strings.HasPrefix(token, "mfav_") {
		return errMFARequired
	}
	state := memoryMFAStateFor(s)
	state.mu.Lock()
	defer state.mu.Unlock()
	verification, ok := state.verifications[mfaDigest(s.pepper, "verification", token)]
	now := s.now().UTC()
	if !ok || verification.TenantID != actor.TenantID || verification.UserID != actor.UserID || verification.Purpose != "sensitive" || !now.Before(verification.ExpiresAt) || now.Sub(verification.VerifiedAt) > mfaVerificationTTL {
		return errMFARequired
	}
	return nil
}

func (s *MemoryStore) activeMFAActor(actor Actor) bool {
	s.mu.RLock()
	defer s.mu.RUnlock()
	_, ok := s.activeMembershipLocked(actor.TenantID, actor.UserID)
	return ok
}

func (s *MemoryStore) actorRequiresMFA(actor Actor) bool {
	if privilegedMFARole(actor.Role) {
		return true
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	membership, ok := s.activeMembershipLocked(actor.TenantID, actor.UserID)
	return !ok || membership.MFARequired
}

func privilegedMFARole(role Role) bool {
	return role == RoleOwner || role == RoleAdmin || role == RolePlatformOps
}

func normalizeMFAPurpose(value string) string {
	switch strings.TrimSpace(value) {
	case "login":
		return "login"
	case "sensitive":
		return "sensitive"
	default:
		return ""
	}
}

func newTOTPSecret() ([]byte, string, error) {
	secret := make([]byte, 20)
	if _, err := rand.Read(secret); err != nil {
		return nil, "", err
	}
	encoded := base32.StdEncoding.WithPadding(base32.NoPadding).EncodeToString(secret)
	return secret, encoded, nil
}

func newTOTPEnrollment(actor Actor, factorID, secret string) TOTPEnrollment {
	label := url.PathEscape("Token Passport:" + actor.UserID)
	query := url.Values{"secret": {secret}, "issuer": {"Token Passport"}, "algorithm": {"SHA1"}, "digits": {"6"}, "period": {"30"}}
	return TOTPEnrollment{FactorID: factorID, Secret: secret, OTPAuthURI: "otpauth://totp/" + label + "?" + query.Encode(), ProductionSecurity: "BLOCKED_KMS_MTLS"}
}

func hotp(secret []byte, counter uint64, digits int) string {
	message := make([]byte, 8)
	binary.BigEndian.PutUint64(message, counter)
	mac := hmac.New(sha1.New, secret)
	_, _ = mac.Write(message)
	sum := mac.Sum(nil)
	offset := sum[len(sum)-1] & 0x0f
	value := (uint32(sum[offset])&0x7f)<<24 | uint32(sum[offset+1])<<16 | uint32(sum[offset+2])<<8 | uint32(sum[offset+3])
	modulus := uint32(1)
	for i := 0; i < digits; i++ {
		modulus *= 10
	}
	return fmt.Sprintf("%0*d", digits, value%modulus)
}

func validateTOTP(secret []byte, code string, now time.Time, lastUsedStep int64) (int64, bool) {
	if len(code) != totpDigits {
		return 0, false
	}
	if _, err := strconv.Atoi(code); err != nil {
		return 0, false
	}
	current := now.Unix() / totpPeriodSeconds
	matched := int64(-1)
	for _, step := range []int64{current - 1, current, current + 1} {
		if step >= 0 && hmac.Equal([]byte(hotp(secret, uint64(step), totpDigits)), []byte(code)) && step > lastUsedStep && step > matched {
			matched = step
		}
	}
	return matched, matched >= 0
}

func createRecoveryCodes(pepper []byte, factor *mfaFactorRecord) ([]string, map[string]bool, error) {
	codes := make([]string, 0, mfaRecoveryCount)
	digests := make(map[string]bool, mfaRecoveryCount)
	for len(codes) < mfaRecoveryCount {
		code, err := randomToken("mfr_", 12)
		if err != nil {
			return nil, nil, err
		}
		digest := mfaDigest(pepper, "recovery|"+factor.TenantID+"|"+factor.UserID, code)
		if _, exists := digests[digest]; exists {
			continue
		}
		codes = append(codes, code)
		digests[digest] = false
	}
	return codes, digests, nil
}

func mfaDigest(pepper []byte, domain, value string) string {
	return digestKey(domainDigest(pepper, "mfa|"+domain, strings.TrimSpace(value)))
}

func mfaOwnerKey(actor Actor) string {
	return actor.TenantID + "\x00" + actor.UserID
}

func mfaFactorAAD(tenantID, userID, factorID string, version int) []byte {
	return []byte(fmt.Sprintf("mfa-totp|tenant=%s|user=%s|factor=%s|key_version=%d", tenantID, userID, factorID, version))
}
