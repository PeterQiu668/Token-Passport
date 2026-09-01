package main

import (
	"context"
	"encoding/hex"
	"errors"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

func (s *PersistentStore) BeginTOTPEnrollment(ctx context.Context, actor Actor) (TOTPEnrollment, error) {
	if _, err := s.activeMembershipFromDB(ctx, actor.TenantID, actor.UserID); err != nil {
		return TOTPEnrollment{}, errForbidden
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
	_, err = s.pool.Exec(ctx, `INSERT INTO mfa_factors(id,tenant_id,user_id,factor_type,status,secret_ciphertext,secret_nonce,secret_key_version,last_used_step,created_at)
VALUES($1,$2,$3,'totp','pending',$4,$5,$6,-1,$7)`, id, actor.TenantID, actor.UserID, ciphertext, nonce, s.box.version, now)
	if err != nil {
		var pgErr *pgconn.PgError
		if errors.As(err, &pgErr) && pgErr.Code == "23505" {
			return TOTPEnrollment{}, errConflict
		}
		return TOTPEnrollment{}, err
	}
	return newTOTPEnrollment(actor, id, encoded), nil
}

func (s *PersistentStore) ConfirmTOTPEnrollment(ctx context.Context, actor Actor, factorID, otp string) (MFAEnrollmentConfirmed, error) {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return MFAEnrollmentConfirmed{}, err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	factor, err := lockPersistentMFAFactor(ctx, tx, actor, strings.TrimSpace(factorID), "pending")
	if err != nil {
		return MFAEnrollmentConfirmed{}, errMFAInvalid
	}
	secret, err := s.box.decrypt(factor.Ciphertext, factor.Nonce, mfaFactorAAD(factor.TenantID, factor.UserID, factor.ID, factor.KeyVersion))
	if err != nil {
		return MFAEnrollmentConfirmed{}, errMFAInvalid
	}
	step, valid := validateTOTP(secret, otp, s.now().UTC(), factor.LastUsedStep)
	clear(secret)
	if !valid {
		factor.EnrollmentAttempts++
		status := "pending"
		if factor.EnrollmentAttempts >= mfaMaxAttempts {
			status = "blocked"
		}
		if _, updateErr := tx.Exec(ctx, `UPDATE mfa_factors SET enrollment_attempts=$1,status=$2 WHERE id=$3`, factor.EnrollmentAttempts, status, factor.ID); updateErr != nil {
			return MFAEnrollmentConfirmed{}, updateErr
		}
		if commitErr := tx.Commit(ctx); commitErr != nil {
			return MFAEnrollmentConfirmed{}, commitErr
		}
		return MFAEnrollmentConfirmed{}, errMFAInvalid
	}
	codes, digests, err := createRecoveryCodes(s.pepper, &factor)
	if err != nil {
		return MFAEnrollmentConfirmed{}, err
	}
	now := s.now().UTC()
	if _, err := tx.Exec(ctx, `UPDATE mfa_factors SET status='active',last_used_step=$1,verified_at=$2,enrollment_attempts=0 WHERE id=$3`, step, now, factor.ID); err != nil {
		return MFAEnrollmentConfirmed{}, err
	}
	for digest := range digests {
		decoded, decodeErr := hex.DecodeString(digest)
		if decodeErr != nil {
			return MFAEnrollmentConfirmed{}, decodeErr
		}
		id, idErr := randomID("mfrc_")
		if idErr != nil {
			return MFAEnrollmentConfirmed{}, idErr
		}
		if _, err := tx.Exec(ctx, `INSERT INTO mfa_recovery_codes(id,factor_id,code_digest,created_at) VALUES($1,$2,$3,$4)`, id, factor.ID, decoded, now); err != nil {
			return MFAEnrollmentConfirmed{}, err
		}
	}
	if err := tx.Commit(ctx); err != nil {
		return MFAEnrollmentConfirmed{}, err
	}
	return MFAEnrollmentConfirmed{FactorID: factor.ID, VerifiedAt: now, RecoveryCodes: codes}, nil
}

func (s *PersistentStore) CreateMFAChallenge(ctx context.Context, actor Actor, purpose string) (MFAChallenge, error) {
	purpose = normalizeMFAPurpose(purpose)
	if purpose == "" {
		return MFAChallenge{}, errInvalid
	}
	if _, err := s.activeMembershipFromDB(ctx, actor.TenantID, actor.UserID); err != nil {
		return MFAChallenge{}, errForbidden
	}
	var factorID string
	if err := s.pool.QueryRow(ctx, `SELECT id FROM mfa_factors WHERE tenant_id=$1 AND user_id=$2 AND status='active'`, actor.TenantID, actor.UserID).Scan(&factorID); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return MFAChallenge{}, errMFARequired
		}
		return MFAChallenge{}, err
	}
	token, err := randomToken("mfac_", 24)
	if err != nil {
		return MFAChallenge{}, err
	}
	id, err := randomID("mfach_")
	if err != nil {
		return MFAChallenge{}, err
	}
	now := s.now().UTC()
	expiresAt := now.Add(mfaChallengeTTL)
	digest := domainDigest(s.pepper, "mfa|challenge", token)
	_, err = s.pool.Exec(ctx, `INSERT INTO mfa_challenges(id,tenant_id,user_id,purpose,token_digest,status,attempts,expires_at,created_at)
VALUES($1,$2,$3,$4,$5,'pending',0,$6,$7)`, id, actor.TenantID, actor.UserID, purpose, digest, expiresAt, now)
	if err != nil {
		return MFAChallenge{}, err
	}
	return MFAChallenge{ChallengeToken: token, Purpose: purpose, ExpiresAt: expiresAt}, nil
}

func (s *PersistentStore) VerifyMFAChallenge(ctx context.Context, actor Actor, input MFAVerificationInput) (MFAVerification, error) {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return MFAVerification{}, err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	digest := domainDigest(s.pepper, "mfa|challenge", strings.TrimSpace(input.ChallengeToken))
	var challengeID, purpose, status string
	var attempts int
	var expiresAt time.Time
	err = tx.QueryRow(ctx, `SELECT id,purpose,status,attempts,expires_at FROM mfa_challenges
WHERE tenant_id=$1 AND user_id=$2 AND token_digest=$3 FOR UPDATE`, actor.TenantID, actor.UserID, digest).
		Scan(&challengeID, &purpose, &status, &attempts, &expiresAt)
	if err != nil || status != "pending" {
		return MFAVerification{}, errMFAInvalid
	}
	now := s.now().UTC()
	if !now.Before(expiresAt) {
		_, _ = tx.Exec(ctx, `UPDATE mfa_challenges SET status='expired' WHERE id=$1`, challengeID)
		if commitErr := tx.Commit(ctx); commitErr != nil {
			return MFAVerification{}, commitErr
		}
		return MFAVerification{}, errMFAInvalid
	}
	factor, err := lockPersistentMFAFactor(ctx, tx, actor, "", "active")
	if err != nil {
		return MFAVerification{}, errMFAInvalid
	}
	valid := false
	usedStep := int64(-1)
	var recoveryID string
	if input.OTP != "" && input.RecoveryCode == "" {
		secret, decryptErr := s.box.decrypt(factor.Ciphertext, factor.Nonce, mfaFactorAAD(factor.TenantID, factor.UserID, factor.ID, factor.KeyVersion))
		if decryptErr == nil {
			usedStep, valid = validateTOTP(secret, input.OTP, now, factor.LastUsedStep)
			clear(secret)
		}
	} else if input.RecoveryCode != "" && input.OTP == "" {
		recoveryDigest := domainDigest(s.pepper, "mfa|recovery|"+factor.TenantID+"|"+factor.UserID, strings.TrimSpace(input.RecoveryCode))
		var usedAt *time.Time
		err := tx.QueryRow(ctx, `SELECT id,used_at FROM mfa_recovery_codes WHERE factor_id=$1 AND code_digest=$2 FOR UPDATE`, factor.ID, recoveryDigest).Scan(&recoveryID, &usedAt)
		valid = err == nil && usedAt == nil
	}
	if !valid {
		attempts++
		newStatus := "pending"
		if attempts >= mfaMaxAttempts {
			newStatus = "blocked"
		}
		if _, err := tx.Exec(ctx, `UPDATE mfa_challenges SET attempts=$1,status=$2 WHERE id=$3`, attempts, newStatus, challengeID); err != nil {
			return MFAVerification{}, err
		}
		if err := tx.Commit(ctx); err != nil {
			return MFAVerification{}, err
		}
		return MFAVerification{}, errMFAInvalid
	}
	if usedStep >= 0 {
		if _, err := tx.Exec(ctx, `UPDATE mfa_factors SET last_used_step=$1 WHERE id=$2`, usedStep, factor.ID); err != nil {
			return MFAVerification{}, err
		}
	}
	if recoveryID != "" {
		if _, err := tx.Exec(ctx, `UPDATE mfa_recovery_codes SET used_at=$1 WHERE id=$2 AND used_at IS NULL`, now, recoveryID); err != nil {
			return MFAVerification{}, err
		}
	}
	if _, err := tx.Exec(ctx, `UPDATE mfa_challenges SET status='consumed',consumed_at=$1 WHERE id=$2`, now, challengeID); err != nil {
		return MFAVerification{}, err
	}
	verificationToken, err := randomToken("mfav_", 24)
	if err != nil {
		return MFAVerification{}, err
	}
	verificationID, err := randomID("mfavrec_")
	if err != nil {
		return MFAVerification{}, err
	}
	verificationExpiresAt := now.Add(mfaVerificationTTL)
	verificationDigest := domainDigest(s.pepper, "mfa|verification", verificationToken)
	_, err = tx.Exec(ctx, `INSERT INTO mfa_verifications(id,tenant_id,user_id,purpose,token_digest,mfa_verified_at,expires_at)
VALUES($1,$2,$3,$4,$5,$6,$7)`, verificationID, actor.TenantID, actor.UserID, purpose, verificationDigest, now, verificationExpiresAt)
	if err != nil {
		return MFAVerification{}, err
	}
	if err := tx.Commit(ctx); err != nil {
		return MFAVerification{}, err
	}
	return MFAVerification{VerificationToken: verificationToken, Purpose: purpose, MFAVerifiedAt: now, ExpiresAt: verificationExpiresAt}, nil
}

func (s *PersistentStore) MFAStatus(ctx context.Context, actor Actor) (MFAStatus, error) {
	var id, status string
	var verifiedAt *time.Time
	err := s.pool.QueryRow(ctx, `SELECT id,status,verified_at FROM mfa_factors WHERE tenant_id=$1 AND user_id=$2 AND status IN ('pending','active')`, actor.TenantID, actor.UserID).Scan(&id, &status, &verifiedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return MFAStatus{Status: "not_enrolled", ProductionSecurity: "BLOCKED_KMS_MTLS"}, nil
	}
	if err != nil {
		return MFAStatus{}, err
	}
	return MFAStatus{Enrolled: status == "active", FactorID: id, Status: status, VerifiedAt: verifiedAt, ProductionSecurity: "BLOCKED_KMS_MTLS"}, nil
}

func (s *PersistentStore) RequireRecentMFA(ctx context.Context, actor Actor, token string) error {
	membership, err := s.activeMembershipFromDB(ctx, actor.TenantID, actor.UserID)
	if err != nil {
		return errUnavailable
	}
	if !privilegedMFARole(membership.Role) && !membership.MFARequired {
		return nil
	}
	if !strings.HasPrefix(token, "mfav_") || len(token) > 128 {
		return errMFARequired
	}
	digest := domainDigest(s.pepper, "mfa|verification", token)
	now := s.now().UTC()
	var verifiedAt, expiresAt time.Time
	err = s.pool.QueryRow(ctx, `SELECT mfa_verified_at,expires_at FROM mfa_verifications
WHERE tenant_id=$1 AND user_id=$2 AND purpose='sensitive' AND token_digest=$3 AND revoked_at IS NULL`, actor.TenantID, actor.UserID, digest).
		Scan(&verifiedAt, &expiresAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return errMFARequired
	}
	if err != nil {
		return errUnavailable
	}
	if !now.Before(expiresAt) || now.Before(verifiedAt) || now.Sub(verifiedAt) > mfaVerificationTTL {
		return errMFARequired
	}
	return nil
}

func lockPersistentMFAFactor(ctx context.Context, tx pgx.Tx, actor Actor, factorID, status string) (mfaFactorRecord, error) {
	query := `SELECT id,tenant_id::text,user_id::text,status,secret_ciphertext,secret_nonce,secret_key_version,last_used_step,enrollment_attempts,created_at,verified_at
FROM mfa_factors WHERE tenant_id=$1 AND user_id=$2 AND status=$3`
	args := []any{actor.TenantID, actor.UserID, status}
	if factorID != "" {
		query += ` AND id=$4`
		args = append(args, factorID)
	}
	query += ` FOR UPDATE`
	var factor mfaFactorRecord
	err := tx.QueryRow(ctx, query, args...).Scan(&factor.ID, &factor.TenantID, &factor.UserID, &factor.Status, &factor.Ciphertext, &factor.Nonce, &factor.KeyVersion, &factor.LastUsedStep, &factor.EnrollmentAttempts, &factor.CreatedAt, &factor.VerifiedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return mfaFactorRecord{}, errNotFound
	}
	return factor, err
}
