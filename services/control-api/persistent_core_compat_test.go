package main

import (
	"bytes"
	"testing"
	"time"
)

func TestRestoreCoreNormalizesLegacyIdentityFields(t *testing.T) {
	created := time.Date(2026, 8, 1, 0, 0, 0, 0, time.UTC)
	memory, err := NewMemoryStore(MemoryStoreConfig{
		MasterKey:  bytes.Repeat([]byte{0x31}, 32),
		Pepper:     bytes.Repeat([]byte{0x32}, 32),
		KeyVersion: 1,
		Now:        func() time.Time { return created },
	})
	if err != nil {
		t.Fatal(err)
	}

	legacy := durableCore{Bootstrap: DemoBootstrap{Tenant: memory.bootstrap.Tenant, Users: make(map[Role]User)}}
	for role, user := range memory.bootstrap.Users {
		legacy.Bootstrap.Users[role] = user
	}
	legacy.Bootstrap.Users[Role("auditor")] = User{ID: "00000000-0000-4000-8000-000000000099", CreatedAt: created}
	legacy.Bootstrap.Tenant.Status = ""
	legacy.Bootstrap.Tenant.Version = 0
	legacy.Bootstrap.Tenant.UpdatedAt = time.Time{}
	for role, user := range legacy.Bootstrap.Users {
		user.Status = ""
		user.Version = 0
		user.UpdatedAt = time.Time{}
		legacy.Bootstrap.Users[role] = user
	}

	store := &PersistentStore{MemoryStore: memory}
	store.restoreCore(legacy)
	if store.bootstrap.Tenant.Status != "active" || store.bootstrap.Tenant.Version != 1 || !store.bootstrap.Tenant.UpdatedAt.Equal(created) {
		t.Fatalf("legacy tenant was not normalized: %#v", store.bootstrap.Tenant)
	}
	for role, user := range store.bootstrap.Users {
		if user.Status != "active" || user.Version != 1 || !user.UpdatedAt.Equal(created) {
			t.Fatalf("legacy user %s was not normalized: %#v", role, user)
		}
	}
	if _, exists := store.bootstrap.Users[Role("auditor")]; exists {
		t.Fatal("deprecated bootstrap role was retained")
	}
	if store.relayKeys == nil || store.relayByDigest == nil || store.connections == nil || store.providers == nil {
		t.Fatal("legacy nil maps were not normalized")
	}
}
