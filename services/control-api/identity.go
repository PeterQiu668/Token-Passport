package main

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"sort"
	"strings"
	"time"
)

const zeroUserID = "00000000-0000-0000-0000-000000000000"

type TenantPatch struct {
	Name    *string
	Mode    *string
	Status  *string
	Version int64
	Reason  string
}

type MembershipPatch struct {
	Role    *Role
	Status  *string
	Version int64
	Reason  string
}

func (s *MemoryStore) CreateTenant(_ context.Context, actor Actor, name, mode, reason string) (Tenant, Membership, error) {
	name = strings.TrimSpace(name)
	mode = strings.TrimSpace(mode)
	reason = strings.TrimSpace(reason)
	if name == "" || len(name) > 160 || !validTenantMode(mode) || reason == "" || len(reason) > 500 || actor.Role == RolePlatformOps {
		return Tenant{}, Membership{}, errInvalid
	}
	id, err := randomUUID()
	if err != nil {
		return Tenant{}, Membership{}, err
	}
	now := s.now().UTC()
	tenant := Tenant{ID: id, Name: name, Mode: mode, Status: "active", Version: 1, CreatedAt: now, UpdatedAt: now}
	member := Membership{TenantID: id, UserID: actor.UserID, Role: RoleOwner, Status: "active", MFARequired: true, Version: 1, SessionVersion: 1, CreatedAt: now, UpdatedAt: now}

	s.mu.Lock()
	defer s.mu.Unlock()
	if _, ok := s.activeMembershipLocked(actor.TenantID, actor.UserID); !ok {
		return Tenant{}, Membership{}, errForbidden
	}
	if _, ok := s.users[actor.UserID]; !ok {
		return Tenant{}, Membership{}, errNotFound
	}
	if err := s.appendIdentityAuditLocked(actor, id, "tenant.created", "tenant", id, reason, nil, struct {
		Tenant     Tenant     `json:"tenant"`
		Membership Membership `json:"membership"`
	}{tenant, member}); err != nil {
		return Tenant{}, Membership{}, err
	}
	s.tenants[id] = tenant
	s.memberships[membershipKey(id, actor.UserID)] = member
	return tenant, member, nil
}

func (s *MemoryStore) ListTenants(_ context.Context, actor Actor) ([]Tenant, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	if _, ok := s.activeMembershipLocked(actor.TenantID, actor.UserID); !ok {
		return nil, errForbidden
	}
	items := make([]Tenant, 0)
	for _, membership := range s.memberships {
		if membership.UserID != actor.UserID || membership.Status == "removed" {
			continue
		}
		if tenant, ok := s.tenants[membership.TenantID]; ok {
			items = append(items, tenant)
		}
	}
	sort.Slice(items, func(i, j int) bool { return items[i].CreatedAt.Before(items[j].CreatedAt) })
	return items, nil
}

func (s *MemoryStore) GetTenant(_ context.Context, actor Actor, tenantID string) (Tenant, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	if actor.TenantID != tenantID {
		return Tenant{}, errNotFound
	}
	if _, ok := s.activeMembershipLocked(tenantID, actor.UserID); !ok {
		return Tenant{}, errForbidden
	}
	tenant, ok := s.tenants[tenantID]
	if !ok {
		return Tenant{}, errNotFound
	}
	return tenant, nil
}

func (s *MemoryStore) UpdateTenant(_ context.Context, actor Actor, tenantID string, patch TenantPatch) (Tenant, error) {
	patch.Reason = strings.TrimSpace(patch.Reason)
	if patch.Version < 1 || patch.Reason == "" || len(patch.Reason) > 500 {
		return Tenant{}, errInvalid
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	membership, ok := s.authorizeTenantLocked(actor, tenantID, RoleOwner, RoleAdmin)
	if !ok {
		return Tenant{}, errForbidden
	}
	tenant, ok := s.tenants[tenantID]
	if !ok {
		return Tenant{}, errNotFound
	}
	if tenant.Version != patch.Version {
		return Tenant{}, errConflict
	}
	before := tenant
	if patch.Name != nil {
		name := strings.TrimSpace(*patch.Name)
		if name == "" || len(name) > 160 {
			return Tenant{}, errInvalid
		}
		tenant.Name = name
	}
	if patch.Mode != nil {
		mode := strings.TrimSpace(*patch.Mode)
		if !validTenantMode(mode) {
			return Tenant{}, errInvalid
		}
		tenant.Mode = mode
	}
	if patch.Status != nil {
		status := strings.TrimSpace(*patch.Status)
		if status != "active" && status != "disabled" {
			return Tenant{}, errInvalid
		}
		if status == "disabled" && membership.Role != RoleOwner {
			return Tenant{}, errForbidden
		}
		tenant.Status = status
		now := s.now().UTC()
		if status == "disabled" {
			tenant.DisabledAt = &now
		} else {
			tenant.DisabledAt = nil
		}
	}
	if tenant == before {
		return Tenant{}, errInvalid
	}
	tenant.Version++
	tenant.UpdatedAt = s.now().UTC()
	if err := s.appendIdentityAuditLocked(actor, tenantID, "tenant.updated", "tenant", tenantID, patch.Reason, before, tenant); err != nil {
		return Tenant{}, err
	}
	s.tenants[tenantID] = tenant
	if tenant.Status == "disabled" {
		s.disableTenantResourcesLocked(tenantID)
	}
	return tenant, nil
}

func (s *MemoryStore) CreateInvitation(_ context.Context, actor Actor, tenantID, email string, role Role, expiresAt time.Time, reason string) (Invitation, string, error) {
	email = normalizeEmail(email)
	reason = strings.TrimSpace(reason)
	now := s.now().UTC()
	if !validEmail(email) || !validInviteRole(role) || !expiresAt.After(now) || expiresAt.After(now.Add(30*24*time.Hour)) || reason == "" || len(reason) > 500 {
		return Invitation{}, "", errInvalid
	}
	token, err := randomToken("tpi_", 32)
	if err != nil {
		return Invitation{}, "", err
	}
	id, err := randomUUID()
	if err != nil {
		return Invitation{}, "", err
	}
	digest := domainDigest(s.pepper, "invitation", token)
	invitation := Invitation{ID: id, TenantID: tenantID, Email: email, Role: role, Status: "pending", ExpiresAt: expiresAt.UTC(), CreatedAt: now, Digest: append([]byte(nil), digest...)}

	s.mu.Lock()
	defer s.mu.Unlock()
	membership, ok := s.authorizeTenantLocked(actor, tenantID, RoleOwner, RoleAdmin)
	if !ok {
		return Invitation{}, "", errForbidden
	}
	if role == RoleOwner && membership.Role != RoleOwner {
		return Invitation{}, "", errForbidden
	}
	for _, existing := range s.invitations {
		if existing.TenantID == tenantID && existing.Email == email && existing.Status == "pending" && now.Before(existing.ExpiresAt) {
			return Invitation{}, "", errConflict
		}
	}
	if err := s.appendIdentityAuditLocked(actor, tenantID, "invitation.created", "invitation", id, reason, nil, invitation); err != nil {
		return Invitation{}, "", err
	}
	s.invitations[id] = invitation
	s.invitationByDigest[digestKey(digest)] = id
	return cloneInvitation(invitation), token, nil
}

func (s *MemoryStore) ListInvitations(_ context.Context, actor Actor, tenantID string) ([]Invitation, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	if _, ok := s.authorizeTenantLocked(actor, tenantID, RoleOwner, RoleAdmin); !ok {
		return nil, errForbidden
	}
	items := make([]Invitation, 0)
	for _, invitation := range s.invitations {
		if invitation.TenantID == tenantID {
			items = append(items, cloneInvitation(invitation))
		}
	}
	sort.Slice(items, func(i, j int) bool { return items[i].CreatedAt.After(items[j].CreatedAt) })
	return items, nil
}

func (s *MemoryStore) RevokeInvitation(_ context.Context, actor Actor, tenantID, invitationID, reason string) (Invitation, error) {
	reason = strings.TrimSpace(reason)
	if reason == "" || len(reason) > 500 {
		return Invitation{}, errInvalid
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, ok := s.authorizeTenantLocked(actor, tenantID, RoleOwner, RoleAdmin); !ok {
		return Invitation{}, errForbidden
	}
	invitation, ok := s.invitations[invitationID]
	if !ok || invitation.TenantID != tenantID {
		return Invitation{}, errNotFound
	}
	if invitation.Status != "pending" {
		return Invitation{}, errConflict
	}
	before := cloneInvitation(invitation)
	now := s.now().UTC()
	invitation.Status = "revoked"
	invitation.RevokedAt = &now
	delete(s.invitationByDigest, digestKey(invitation.Digest))
	if err := s.appendIdentityAuditLocked(actor, tenantID, "invitation.revoked", "invitation", invitationID, reason, before, invitation); err != nil {
		return Invitation{}, err
	}
	s.invitations[invitationID] = invitation
	return cloneInvitation(invitation), nil
}

func (s *MemoryStore) ResendInvitation(_ context.Context, actor Actor, tenantID, invitationID, reason string, expiresAt time.Time) (Invitation, string, error) {
	reason = strings.TrimSpace(reason)
	now := s.now().UTC()
	if reason == "" || len(reason) > 500 || !expiresAt.After(now) || expiresAt.After(now.Add(30*24*time.Hour)) {
		return Invitation{}, "", errInvalid
	}
	token, err := randomToken("tpi_", 32)
	if err != nil {
		return Invitation{}, "", err
	}
	digest := domainDigest(s.pepper, "invitation", token)

	s.mu.Lock()
	defer s.mu.Unlock()
	if _, ok := s.authorizeTenantLocked(actor, tenantID, RoleOwner, RoleAdmin); !ok {
		return Invitation{}, "", errForbidden
	}
	invitation, ok := s.invitations[invitationID]
	if !ok || invitation.TenantID != tenantID {
		return Invitation{}, "", errNotFound
	}
	if invitation.Status == "accepted" {
		return Invitation{}, "", errConflict
	}
	before := cloneInvitation(invitation)
	delete(s.invitationByDigest, digestKey(invitation.Digest))
	invitation.Status = "pending"
	invitation.ExpiresAt = expiresAt.UTC()
	invitation.RevokedAt = nil
	invitation.AcceptedAt = nil
	invitation.Digest = append([]byte(nil), digest...)
	if err := s.appendIdentityAuditLocked(actor, tenantID, "invitation.resent", "invitation", invitationID, reason, before, invitation); err != nil {
		return Invitation{}, "", err
	}
	s.invitations[invitationID] = invitation
	s.invitationByDigest[digestKey(digest)] = invitationID
	return cloneInvitation(invitation), token, nil
}

func (s *MemoryStore) AcceptInvitation(_ context.Context, token, email, displayName string) (Membership, error) {
	email = normalizeEmail(email)
	displayName = strings.TrimSpace(displayName)
	if !strings.HasPrefix(token, "tpi_") || !validEmail(email) || displayName == "" || len(displayName) > 160 {
		return Membership{}, errInvalid
	}
	key := digestKey(domainDigest(s.pepper, "invitation", token))
	s.mu.Lock()
	defer s.mu.Unlock()
	invitationID, ok := s.invitationByDigest[key]
	if !ok {
		return Membership{}, errNotFound
	}
	invitation, ok := s.invitations[invitationID]
	if !ok || invitation.Status != "pending" || invitation.Email != email {
		return Membership{}, errForbidden
	}
	now := s.now().UTC()
	if !now.Before(invitation.ExpiresAt) {
		before := cloneInvitation(invitation)
		invitation.Status = "expired"
		delete(s.invitationByDigest, key)
		system := Actor{TenantID: invitation.TenantID, UserID: zeroUserID, Role: RoleMember}
		if err := s.appendIdentityAuditLocked(system, invitation.TenantID, "invitation.expired", "invitation", invitation.ID, "automatic expiration", before, invitation); err != nil {
			return Membership{}, err
		}
		s.invitations[invitation.ID] = invitation
		return Membership{}, errExpired
	}
	userID, exists := s.usersByEmail[email]
	if !exists {
		var err error
		userID, err = randomUUID()
		if err != nil {
			return Membership{}, err
		}
		s.users[userID] = User{ID: userID, Email: email, DisplayName: displayName, Status: "active", Version: 1, CreatedAt: now, UpdatedAt: now}
		s.usersByEmail[email] = userID
	}
	memberKey := membershipKey(invitation.TenantID, userID)
	if existing, ok := s.memberships[memberKey]; ok && existing.Status == "active" {
		return Membership{}, errConflict
	}
	member := Membership{TenantID: invitation.TenantID, UserID: userID, Role: invitation.Role, Status: "active", MFARequired: invitation.Role == RoleOwner || invitation.Role == RoleAdmin, Version: 1, SessionVersion: 1, CreatedAt: now, UpdatedAt: now}
	before := cloneInvitation(invitation)
	invitation.Status = "accepted"
	invitation.AcceptedAt = &now
	delete(s.invitationByDigest, key)
	actor := Actor{TenantID: invitation.TenantID, UserID: userID, Role: invitation.Role}
	if err := s.appendIdentityAuditLocked(actor, invitation.TenantID, "invitation.accepted", "invitation", invitation.ID, "invitation accepted", before, struct {
		Invitation Invitation `json:"invitation"`
		Membership Membership `json:"membership"`
	}{invitation, member}); err != nil {
		return Membership{}, err
	}
	s.invitations[invitation.ID] = invitation
	s.memberships[memberKey] = member
	return member, nil
}

func (s *MemoryStore) ListMembers(_ context.Context, actor Actor, tenantID string) ([]Membership, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	if _, ok := s.authorizeTenantLocked(actor, tenantID, RoleOwner, RoleAdmin); !ok {
		return nil, errForbidden
	}
	items := make([]Membership, 0)
	for _, membership := range s.memberships {
		if membership.TenantID == tenantID {
			items = append(items, membership)
		}
	}
	sort.Slice(items, func(i, j int) bool { return items[i].CreatedAt.Before(items[j].CreatedAt) })
	return items, nil
}

func (s *MemoryStore) UpdateMembership(_ context.Context, actor Actor, tenantID, userID string, patch MembershipPatch) (Membership, error) {
	patch.Reason = strings.TrimSpace(patch.Reason)
	if patch.Version < 1 || patch.Reason == "" || len(patch.Reason) > 500 {
		return Membership{}, errInvalid
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	actorMembership, ok := s.authorizeTenantLocked(actor, tenantID, RoleOwner, RoleAdmin)
	if !ok {
		return Membership{}, errForbidden
	}
	key := membershipKey(tenantID, userID)
	member, ok := s.memberships[key]
	if !ok {
		return Membership{}, errNotFound
	}
	if member.Version != patch.Version {
		return Membership{}, errConflict
	}
	if actorMembership.Role == RoleAdmin && (member.Role == RoleOwner || (patch.Role != nil && *patch.Role == RoleOwner)) {
		return Membership{}, errForbidden
	}
	before := member
	if patch.Role != nil {
		if !validMembershipRole(*patch.Role) {
			return Membership{}, errInvalid
		}
		member.Role = *patch.Role
		member.MFARequired = member.Role == RoleOwner || member.Role == RoleAdmin || member.Role == RolePlatformOps
	}
	if patch.Status != nil {
		status := strings.TrimSpace(*patch.Status)
		if status != "active" && status != "disabled" && status != "removed" {
			return Membership{}, errInvalid
		}
		member.Status = status
		now := s.now().UTC()
		member.DisabledAt = nil
		member.RemovedAt = nil
		if status == "disabled" {
			member.DisabledAt = &now
		}
		if status == "removed" {
			member.RemovedAt = &now
		}
	}
	if member == before {
		return Membership{}, errInvalid
	}
	if before.Role == RoleOwner && before.Status == "active" && (member.Role != RoleOwner || member.Status != "active") && s.activeOwnerCountLocked(tenantID) == 1 {
		return Membership{}, errConflict
	}
	member.Version++
	member.SessionVersion++
	member.UpdatedAt = s.now().UTC()
	if err := s.appendIdentityAuditLocked(actor, tenantID, "membership.updated", "membership", userID, patch.Reason, before, member); err != nil {
		return Membership{}, err
	}
	s.memberships[key] = member
	if member.Status != "active" {
		s.disableMemberResourcesLocked(tenantID, userID)
	}
	return member, nil
}

func (s *MemoryStore) ListIdentityAudit(_ context.Context, actor Actor, tenantID string) ([]IdentityAuditEvent, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	if _, ok := s.authorizeTenantLocked(actor, tenantID, RoleOwner, RoleAdmin); !ok {
		return nil, errForbidden
	}
	return append([]IdentityAuditEvent(nil), s.identityAudit[tenantID]...), nil
}

func (s *MemoryStore) provisionTrustedSessionActorLocked(actor Actor) Membership {
	now := s.now().UTC()
	tenant, ok := s.tenants[actor.TenantID]
	if !ok {
		tenant = Tenant{ID: actor.TenantID, Name: "Trusted test tenant", Mode: "private_team", Status: "active", Version: 1, CreatedAt: now, UpdatedAt: now}
		s.tenants[actor.TenantID] = tenant
	}
	user, ok := s.users[actor.UserID]
	if !ok {
		email := fingerprint(actor.UserID) + "@trusted-session.test"
		user = User{ID: actor.UserID, Email: email, DisplayName: actor.UserID, Status: "active", Version: 1, CreatedAt: now, UpdatedAt: now}
		s.users[actor.UserID] = user
		s.usersByEmail[email] = actor.UserID
	}
	member := Membership{TenantID: actor.TenantID, UserID: actor.UserID, Role: actor.Role, Status: "active", MFARequired: actor.Role == RoleOwner || actor.Role == RoleAdmin || actor.Role == RolePlatformOps, Version: 1, SessionVersion: 1, CreatedAt: now, UpdatedAt: now}
	s.memberships[membershipKey(actor.TenantID, actor.UserID)] = member
	return member
}

func (s *MemoryStore) activeMembershipLocked(tenantID, userID string) (Membership, bool) {
	tenant, tenantOK := s.tenants[tenantID]
	user, userOK := s.users[userID]
	membership, memberOK := s.memberships[membershipKey(tenantID, userID)]
	if !tenantOK || tenant.Status != "active" || !userOK || user.Status != "active" || !memberOK || membership.Status != "active" {
		return Membership{}, false
	}
	return membership, true
}

func (s *MemoryStore) authorizeTenantLocked(actor Actor, tenantID string, roles ...Role) (Membership, bool) {
	if actor.TenantID != tenantID || tenantID == "" || actor.UserID == "" {
		return Membership{}, false
	}
	membership, ok := s.activeMembershipLocked(tenantID, actor.UserID)
	if !ok {
		return Membership{}, false
	}
	for _, role := range roles {
		if membership.Role == role {
			return membership, true
		}
	}
	return Membership{}, false
}

func (s *MemoryStore) activeOwnerCountLocked(tenantID string) int {
	count := 0
	for _, membership := range s.memberships {
		if membership.TenantID == tenantID && membership.Role == RoleOwner && membership.Status == "active" {
			count++
		}
	}
	return count
}

func (s *MemoryStore) disableTenantResourcesLocked(tenantID string) {
	for _, membership := range s.memberships {
		if membership.TenantID == tenantID {
			s.disableMemberResourcesLocked(tenantID, membership.UserID)
		}
	}
}

func (s *MemoryStore) disableMemberResourcesLocked(tenantID, userID string) {
	for digest, actor := range s.sessions {
		if actor.TenantID == tenantID && actor.UserID == userID {
			delete(s.sessions, digest)
		}
	}
	now := s.now().UTC()
	for id, relay := range s.relayKeys {
		if relay.TenantID == tenantID && relay.UserID == userID && relay.RevokedAt == nil {
			relay.RevokedAt = &now
			s.relayKeys[id] = relay
		}
	}
	for digest, grant := range s.grants {
		if grant.Binding.TenantID == tenantID && grant.Binding.UserID == userID {
			delete(s.grants, digest)
		}
	}
}

func (s *MemoryStore) appendIdentityAuditLocked(actor Actor, tenantID, action, resourceType, resourceID, reason string, before, after any) error {
	id, err := randomUUID()
	if err != nil {
		return err
	}
	beforeHash, err := identityHash(before)
	if err != nil {
		return err
	}
	afterHash, err := identityHash(after)
	if err != nil {
		return err
	}
	events := s.identityAudit[tenantID]
	previousHash := ""
	if len(events) > 0 {
		previousHash = events[len(events)-1].EventHash
	}
	event := IdentityAuditEvent{
		ID: id, TenantID: tenantID, ActorUserID: actor.UserID, ActorRole: actor.Role,
		Action: action, ResourceType: resourceType, ResourceID: resourceID, Reason: reason,
		BeforeHash: beforeHash, AfterHash: afterHash, PreviousHash: previousHash, CreatedAt: s.now().UTC(),
	}
	event.EventHash, err = identityHash(struct {
		ID           string    `json:"id"`
		TenantID     string    `json:"tenant_id"`
		ActorUserID  string    `json:"actor_user_id"`
		ActorRole    Role      `json:"actor_role"`
		Action       string    `json:"action"`
		ResourceType string    `json:"resource_type"`
		ResourceID   string    `json:"resource_id"`
		Reason       string    `json:"reason"`
		BeforeHash   string    `json:"before_hash"`
		AfterHash    string    `json:"after_hash"`
		PreviousHash string    `json:"previous_hash"`
		CreatedAt    time.Time `json:"created_at"`
	}{event.ID, event.TenantID, event.ActorUserID, event.ActorRole, event.Action, event.ResourceType, event.ResourceID, event.Reason, event.BeforeHash, event.AfterHash, event.PreviousHash, event.CreatedAt})
	if err != nil {
		return err
	}
	s.identityAudit[tenantID] = append(events, event)
	return nil
}

func identityHash(value any) (string, error) {
	payload, err := json.Marshal(value)
	if err != nil {
		return "", err
	}
	sum := sha256.Sum256(payload)
	return hex.EncodeToString(sum[:]), nil
}

func randomUUID() (string, error) {
	var value [16]byte
	if _, err := rand.Read(value[:]); err != nil {
		return "", err
	}
	value[6] = (value[6] & 0x0f) | 0x40
	value[8] = (value[8] & 0x3f) | 0x80
	return fmt.Sprintf("%08x-%04x-%04x-%04x-%012x",
		value[0:4], value[4:6], value[6:8], value[8:10], value[10:16]), nil
}

func normalizeEmail(value string) string {
	return strings.ToLower(strings.TrimSpace(value))
}

func validEmail(value string) bool {
	if value == "" || len(value) > 320 || strings.Count(value, "@") != 1 {
		return false
	}
	parts := strings.SplitN(value, "@", 2)
	return parts[0] != "" && strings.Contains(parts[1], ".") && !strings.ContainsAny(value, " \t\r\n")
}

func membershipKey(tenantID, userID string) string {
	return tenantID + "\x00" + userID
}

func validTenantMode(mode string) bool {
	return mode == "personal" || mode == "private_team"
}

func validInviteRole(role Role) bool {
	return role == RoleOwner || role == RoleAdmin || role == RoleMember
}

func validMembershipRole(role Role) bool {
	return validRoles[role]
}

func cloneInvitation(in Invitation) Invitation {
	out := in
	out.Digest = append([]byte(nil), in.Digest...)
	return out
}
