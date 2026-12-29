package mcp

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"sync"

	"github.com/cfj1996/fde-studio/hub/internal/auth"
	"github.com/cfj1996/fde-studio/hub/internal/pack"
)

var ErrTenantCapabilityNotFound = errors.New("TENANT_CAPABILITY_NOT_FOUND")

// RegisteredCAPCapability holds a tenant+env scoped capability descriptor for CAP v1 discovery & drift checks.
type RegisteredCAPCapability struct {
	CapabilityID  string
	Description   string
	SystemID      string
	ObjectID      string
	Domain        string
	ApprovalPhase string // "none" | "prepare" | "apply"
	ExecutionMode pack.ExecutionMode
	EvidenceTier  pack.EvidenceTier
	PackDigest    string
	SpecHash      string
}

// TenantPackRegistry partitions registered capabilities strictly by (tenant_id, env) (Spec Kit 006 · T037).
type TenantPackRegistry struct {
	mu      sync.RWMutex
	buckets map[string]map[string]RegisteredCAPCapability
}

func NewTenantPackRegistry() *TenantPackRegistry {
	return &TenantPackRegistry{
		buckets: make(map[string]map[string]RegisteredCAPCapability),
	}
}

func (r *TenantPackRegistry) Register(scope auth.TenantEnvScope, cap RegisteredCAPCapability) {
	r.mu.Lock()
	defer r.mu.Unlock()
	bk := scope.BucketKey()
	if r.buckets[bk] == nil {
		r.buckets[bk] = make(map[string]RegisteredCAPCapability)
	}
	r.buckets[bk][cap.CapabilityID] = cap
}

func (r *TenantPackRegistry) Get(scope auth.TenantEnvScope, capID string) (RegisteredCAPCapability, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	b := r.buckets[scope.BucketKey()]
	if b == nil {
		return RegisteredCAPCapability{}, fmt.Errorf("%w: %s", ErrTenantCapabilityNotFound, capID)
	}
	c, ok := b[capID]
	if !ok {
		return RegisteredCAPCapability{}, fmt.Errorf("%w: %s", ErrTenantCapabilityNotFound, capID)
	}
	return c, nil
}

func (r *TenantPackRegistry) List(scope auth.TenantEnvScope) []RegisteredCAPCapability {
	r.mu.RLock()
	defer r.mu.RUnlock()
	b := r.buckets[scope.BucketKey()]
	if b == nil {
		return nil
	}
	out := make([]RegisteredCAPCapability, 0, len(b))
	for _, c := range b {
		out = append(out, c)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].CapabilityID < out[j].CapabilityID })
	return out
}

// CapabilitySnapshot implements approval.CapabilityStateProvider for drift detection before Stage 3 Confirm.
func (r *TenantPackRegistry) CapabilitySnapshot(
	_ context.Context,
	scope auth.TenantEnvScope,
	capID string,
) (packDigest, specHash string, tier pack.EvidenceTier, err error) {
	c, err := r.Get(scope, capID)
	if err != nil {
		return "", "", "", err
	}
	return c.PackDigest, c.SpecHash, c.EvidenceTier, nil
}
