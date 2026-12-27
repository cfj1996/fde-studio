package auth

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strconv"
	"sync"
	"time"

	"github.com/redis/go-redis/v9"
)

// KillSwitchLevel scopes an emergency kill-switch across 3 tiers (spec §7.2).
type KillSwitchLevel string

const (
	KillSwitchLevelGlobal     KillSwitchLevel = "global"
	KillSwitchLevelPack       KillSwitchLevel = "pack"
	KillSwitchLevelCapability KillSwitchLevel = "capability"
	// KillSwitchLevelModule aliases pack/module level for Control API compatibility.
	KillSwitchLevelModule KillSwitchLevel = "module"
)

// KillSwitchMode determines whether reads remain allowed or all access is blocked.
type KillSwitchMode string

const (
	KillSwitchModeReadonly KillSwitchMode = "readonly"
	KillSwitchModeDisabled KillSwitchMode = "disabled"
)

// KillSwitchRule defines a live emergency governance rule.
type KillSwitchRule struct {
	ID        string          `json:"id"`
	Level     KillSwitchLevel `json:"level"`
	Target    string          `json:"target,omitempty"`
	Mode      KillSwitchMode  `json:"mode"`
	Reason    string          `json:"reason,omitempty"`
	CreatedBy string          `json:"created_by,omitempty"`
	CreatedAt time.Time       `json:"created_at"`
}

// ErrUserMappingNotFound is returned when a user has no legacy system ID mapping.
var ErrUserMappingNotFound = errors.New("auth: user mapping not found")

// AuthStore abstracts storage for policy epochs (pe), 3-level kill-switches, and legacy user mappings.
type AuthStore interface {
	GetPolicyEpoch(ctx context.Context, userID string) (int64, error)
	IncrementPolicyEpoch(ctx context.Context, userID string) (int64, error)
	ListKillSwitches(ctx context.Context) ([]KillSwitchRule, error)
	PutKillSwitch(ctx context.Context, r KillSwitchRule) error
	DeleteKillSwitch(ctx context.Context, id string) error
	GetUserMapping(ctx context.Context, userID, systemID string) (string, error)
}

// InMemoryAuthStore is a thread-safe in-memory implementation of AuthStore for local dev and unit tests.
type InMemoryAuthStore struct {
	mu           sync.RWMutex
	epochs       map[string]int64
	killSwitches map[string]KillSwitchRule
	mappings     map[string]string // "<userID>::<systemID>" -> legacyID
}

// NewInMemoryAuthStore creates an empty InMemoryAuthStore.
func NewInMemoryAuthStore() *InMemoryAuthStore {
	return &InMemoryAuthStore{
		epochs:       make(map[string]int64),
		killSwitches: make(map[string]KillSwitchRule),
		mappings:     make(map[string]string),
	}
}

func (s *InMemoryAuthStore) GetPolicyEpoch(_ context.Context, userID string) (int64, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.epochs[userID], nil
}

func (s *InMemoryAuthStore) IncrementPolicyEpoch(_ context.Context, userID string) (int64, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.epochs[userID]++
	return s.epochs[userID], nil
}

func (s *InMemoryAuthStore) ListKillSwitches(_ context.Context) ([]KillSwitchRule, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := make([]KillSwitchRule, 0, len(s.killSwitches))
	for _, r := range s.killSwitches {
		out = append(out, r)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out, nil
}

func (s *InMemoryAuthStore) PutKillSwitch(_ context.Context, r KillSwitchRule) error {
	if r.ID == "" {
		return errors.New("auth: kill-switch id is required")
	}
	if r.CreatedAt.IsZero() {
		r.CreatedAt = time.Now().UTC()
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.killSwitches[r.ID] = r
	return nil
}

func (s *InMemoryAuthStore) DeleteKillSwitch(_ context.Context, id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.killSwitches, id)
	return nil
}

func (s *InMemoryAuthStore) GetUserMapping(_ context.Context, userID, systemID string) (string, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	v, ok := s.mappings[userID+"::"+systemID]
	if !ok {
		return "", ErrUserMappingNotFound
	}
	return v, nil
}

// SetUserMapping registers a legacy employee ID mapping for hub_signed_header mode.
func (s *InMemoryAuthStore) SetUserMapping(_ context.Context, userID, systemID, legacyUserID string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.mappings[userID+"::"+systemID] = legacyUserID
	return nil
}

// RedisAuthStore implements AuthStore backed by Redis for multi-replica production deployments.
type RedisAuthStore struct {
	client redis.UniversalClient
	prefix string
}

// NewRedisAuthStore creates a Redis-backed AuthStore. Key prefix defaults to "fde:auth".
func NewRedisAuthStore(client redis.UniversalClient, prefix string) *RedisAuthStore {
	if prefix == "" {
		prefix = "fde:auth"
	}
	return &RedisAuthStore{client: client, prefix: prefix}
}

func (s *RedisAuthStore) peKey(userID string) string {
	return s.prefix + ":pe:" + userID
}

func (s *RedisAuthStore) ksHashKey() string {
	return s.prefix + ":kill_switches"
}

func (s *RedisAuthStore) mappingHashKey(userID string) string {
	return s.prefix + ":user_map:" + userID
}

func (s *RedisAuthStore) GetPolicyEpoch(ctx context.Context, userID string) (int64, error) {
	val, err := s.client.Get(ctx, s.peKey(userID)).Result()
	if errors.Is(err, redis.Nil) {
		return 0, nil
	}
	if err != nil {
		return 0, fmt.Errorf("auth: redis get pe: %w", err)
	}
	pe, err := strconv.ParseInt(val, 10, 64)
	if err != nil {
		return 0, fmt.Errorf("auth: parse pe: %w", err)
	}
	return pe, nil
}

func (s *RedisAuthStore) IncrementPolicyEpoch(ctx context.Context, userID string) (int64, error) {
	pe, err := s.client.Incr(ctx, s.peKey(userID)).Result()
	if err != nil {
		return 0, fmt.Errorf("auth: redis incr pe: %w", err)
	}
	return pe, nil
}

func (s *RedisAuthStore) ListKillSwitches(ctx context.Context) ([]KillSwitchRule, error) {
	all, err := s.client.HGetAll(ctx, s.ksHashKey()).Result()
	if err != nil {
		return nil, fmt.Errorf("auth: redis list kill switches: %w", err)
	}
	out := make([]KillSwitchRule, 0, len(all))
	for _, raw := range all {
		var r KillSwitchRule
		if err := json.Unmarshal([]byte(raw), &r); err != nil {
			return nil, fmt.Errorf("auth: unmarshal kill switch: %w", err)
		}
		out = append(out, r)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out, nil
}

func (s *RedisAuthStore) PutKillSwitch(ctx context.Context, r KillSwitchRule) error {
	if r.ID == "" {
		return errors.New("auth: kill-switch id is required")
	}
	if r.CreatedAt.IsZero() {
		r.CreatedAt = time.Now().UTC()
	}
	b, err := json.Marshal(r)
	if err != nil {
		return fmt.Errorf("auth: marshal kill switch: %w", err)
	}
	if err := s.client.HSet(ctx, s.ksHashKey(), r.ID, string(b)).Err(); err != nil {
		return fmt.Errorf("auth: redis put kill switch: %w", err)
	}
	return nil
}

func (s *RedisAuthStore) DeleteKillSwitch(ctx context.Context, id string) error {
	if err := s.client.HDel(ctx, s.ksHashKey(), id).Err(); err != nil {
		return fmt.Errorf("auth: redis delete kill switch: %w", err)
	}
	return nil
}

func (s *RedisAuthStore) GetUserMapping(ctx context.Context, userID, systemID string) (string, error) {
	val, err := s.client.HGet(ctx, s.mappingHashKey(userID), systemID).Result()
	if errors.Is(err, redis.Nil) {
		return "", ErrUserMappingNotFound
	}
	if err != nil {
		return "", fmt.Errorf("auth: redis get user mapping: %w", err)
	}
	return val, nil
}

// SetUserMapping stores a legacy employee ID mapping in Redis.
func (s *RedisAuthStore) SetUserMapping(ctx context.Context, userID, systemID, legacyUserID string) error {
	if err := s.client.HSet(ctx, s.mappingHashKey(userID), systemID, legacyUserID).Err(); err != nil {
		return fmt.Errorf("auth: redis set user mapping: %w", err)
	}
	return nil
}
