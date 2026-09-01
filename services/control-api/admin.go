package main

import (
	"context"
	"sort"
)

type adminResource string

const (
	adminProviders      adminResource = "providers"
	adminConnections    adminResource = "connections"
	adminTenants        adminResource = "tenants"
	adminOperations     adminResource = "operations"
	adminSecurityEvents adminResource = "security_events"
	adminReceipts       adminResource = "receipts"
)

var adminReadRoles = map[adminResource]map[Role]bool{
	adminProviders: {
		RoleOwner: true, RoleAdmin: true, RolePlatformOps: true,
	},
	adminConnections: {
		RoleOwner: true, RoleAdmin: true, RolePlatformOps: true,
	},
	adminTenants: {
		RoleOwner: true, RoleAdmin: true, RolePlatformOps: true,
	},
	adminOperations: {
		RoleOwner: true, RoleAdmin: true, RolePlatformOps: true,
	},
	adminSecurityEvents: {
		RoleOwner: true, RoleAdmin: true, RolePlatformOps: true,
	},
	adminReceipts: {
		RoleOwner: true, RoleAdmin: true, RolePlatformOps: true,
	},
}

func authorizeAdminRead(actor Actor, tenantID string, resource adminResource) error {
	if actor.TenantID == "" || actor.UserID == "" || tenantID == "" || !validRoles[actor.Role] {
		return errForbidden
	}
	// Release 0 is a private-tenant control plane. Platform roles do not bypass
	// tenant ownership; cross-tenant support requires a separate audited grant.
	if actor.TenantID != tenantID || !adminReadRoles[resource][actor.Role] {
		return errForbidden
	}
	return nil
}

func (s *MemoryStore) ListAdminProviders(_ context.Context, actor Actor, tenantID string) ([]AdminProvider, error) {
	if err := authorizeAdminRead(actor, tenantID, adminProviders); err != nil {
		return nil, err
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	items := make([]AdminProvider, 0, len(s.providers))
	for id, lifecycle := range s.providers {
		item := AdminProvider{ID: id, Lifecycle: lifecycle}
		for _, connection := range s.connections {
			if connection.TenantID != tenantID || connection.ProviderID != id {
				continue
			}
			item.ConnectionCount++
			if connection.Status == "active" {
				item.ActiveConnections++
			}
		}
		items = append(items, item)
	}
	sort.Slice(items, func(i, j int) bool { return items[i].ID < items[j].ID })
	return items, nil
}

func (s *MemoryStore) ListAdminConnections(_ context.Context, actor Actor, tenantID string) ([]AdminConnection, error) {
	if err := authorizeAdminRead(actor, tenantID, adminConnections); err != nil {
		return nil, err
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	items := make([]AdminConnection, 0)
	for _, connection := range s.connections {
		if connection.TenantID != tenantID {
			continue
		}
		items = append(items, AdminConnection{
			ID: connection.ID, TenantID: connection.TenantID, UserID: connection.UserID,
			ProviderID: connection.ProviderID, Name: connection.Name,
			AuthorizationScope: connection.AuthorizationScope, PoolingAllowed: connection.PoolingAllowed,
			Status: connection.Status, VerifiedAt: connection.VerifiedAt, RevokedAt: connection.RevokedAt,
			CreatedAt: connection.CreatedAt,
		})
	}
	sort.Slice(items, func(i, j int) bool { return items[i].CreatedAt.After(items[j].CreatedAt) })
	return items, nil
}

func (s *MemoryStore) ListAdminTenants(_ context.Context, actor Actor, tenantID string) ([]AdminTenant, error) {
	if err := authorizeAdminRead(actor, tenantID, adminTenants); err != nil {
		return nil, err
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	tenant, ok := s.tenants[tenantID]
	if !ok {
		return []AdminTenant{}, nil
	}
	item := AdminTenant{ID: tenant.ID, Name: tenant.Name, Mode: tenant.Mode, CreatedAt: tenant.CreatedAt}
	for _, membership := range s.memberships {
		if membership.TenantID == tenantID && membership.Status != "removed" {
			item.UserCount++
		}
	}
	for _, connection := range s.connections {
		if connection.TenantID == tenantID {
			item.ConnectionCount++
		}
	}
	for _, receipt := range s.receipts {
		if receipt.TenantID == tenantID {
			item.ReceiptCount++
		}
	}
	return []AdminTenant{item}, nil
}

func (s *MemoryStore) ListAdminOperations(_ context.Context, actor Actor, tenantID string) ([]AdminOperation, error) {
	if err := authorizeAdminRead(actor, tenantID, adminOperations); err != nil {
		return nil, err
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	items := make([]AdminOperation, 0, len(s.reservations)+len(s.receipts))
	for _, reservation := range s.reservations {
		if reservation.TenantID != tenantID {
			continue
		}
		items = append(items, AdminOperation{
			ID: reservation.ID, Kind: "reservation", RequestID: reservation.RequestID,
			TenantID: reservation.TenantID, UserID: reservation.UserID, ConnectionID: reservation.ConnectionID,
			Status: reservation.State, CreatedAt: reservation.CreatedAt, CompletedAt: reservation.SettledAt,
		})
	}
	for _, receipt := range s.receipts {
		if receipt.TenantID != tenantID {
			continue
		}
		items = append(items, AdminOperation{
			ID: receipt.RequestID, Kind: "receipt", RequestID: receipt.RequestID,
			TenantID: receipt.TenantID, UserID: receipt.UserID, ModelAlias: receipt.ModelAlias,
			Status: receipt.Status, ErrorCode: receipt.ErrorCode, CreatedAt: receipt.CreatedAt,
			CompletedAt: receipt.CompletedAt,
		})
	}
	sort.Slice(items, func(i, j int) bool { return items[i].CreatedAt.After(items[j].CreatedAt) })
	return items, nil
}

func (s *MemoryStore) ListAdminSecurityEvents(_ context.Context, actor Actor, tenantID string) ([]SecurityEvent, error) {
	if err := authorizeAdminRead(actor, tenantID, adminSecurityEvents); err != nil {
		return nil, err
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	items := make([]SecurityEvent, 0)
	for _, event := range s.securityEvents {
		if event.TenantID == tenantID {
			copy := event
			copy.Details = cloneMap(event.Details)
			items = append(items, copy)
		}
	}
	sort.Slice(items, func(i, j int) bool { return items[i].CreatedAt.After(items[j].CreatedAt) })
	return items, nil
}

func (s *MemoryStore) ListAdminReceipts(_ context.Context, actor Actor, tenantID string) ([]Receipt, error) {
	if err := authorizeAdminRead(actor, tenantID, adminReceipts); err != nil {
		return nil, err
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	items := make([]Receipt, 0)
	for _, receipt := range s.receipts {
		if receipt.TenantID == tenantID {
			items = append(items, cloneReceipt(receipt))
		}
	}
	sort.Slice(items, func(i, j int) bool { return items[i].CreatedAt.After(items[j].CreatedAt) })
	return items, nil
}

func (s *MemoryStore) RecordAuditEvent(_ context.Context, actor Actor, eventType, resourceID string) error {
	if actor.TenantID == "" || actor.UserID == "" || !validRoles[actor.Role] || eventType == "" || resourceID == "" {
		return errInvalid
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.recordSecurityEventLocked(actor, eventType, "info", "copilot_tool", resourceID)
	return nil
}
func (s *MemoryStore) recordSecurityEventLocked(actor Actor, eventType, severity, resourceType, resourceID string) {
	id, err := randomID("evt_")
	if err != nil {
		return
	}
	s.securityEvents = append(s.securityEvents, SecurityEvent{
		ID: id, TenantID: actor.TenantID, ActorUserID: actor.UserID, ActorRole: actor.Role,
		Type: eventType, Severity: severity, ResourceType: resourceType, ResourceID: resourceID,
		Details: map[string]any{"contains_secret": false}, CreatedAt: s.now().UTC(),
	})
}
