package mockauth

import (
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"slices"
	"sync"
	"time"
)

var (
	errInvalidGrant  = errors.New("invalid_grant")
	errInvalidTarget = errors.New("invalid_target")
)

type authCodeRecord struct {
	CodeHash      string
	ClientID      string
	UserID        string
	RedirectURI   string
	Scope         string
	CodeChallenge string
	Resource      string
	ExpiresAt     time.Time
	Used          bool
	FamilyID      string
}

type tokenFamily struct {
	ID       string
	ClientID string
	UserID   string
	Scope    string
	Resource string
	Revoked  bool
}

type accessTokenRecord struct {
	TokenHash string
	FamilyID  string
	ClientID  string
	UserID    string
	Scope     string
	Resource  string
	ExpiresAt time.Time
	Revoked   bool
}

type refreshTokenRecord struct {
	TokenHash string
	FamilyID  string
	ClientID  string
	UserID    string
	Scope     string
	Resource  string
	ExpiresAt time.Time
	Rotated   bool
	Revoked   bool
}

type issuedTokenPair struct {
	AccessToken  string
	RefreshToken string
	ExpiresIn    int64
	Scope        string
}

type memoryStore struct {
	mu            sync.Mutex
	now           func() time.Time
	clients       map[string]Client
	users         map[string]*User
	authCodes     map[string]*authCodeRecord
	families      map[string]*tokenFamily
	accessTokens  map[string]*accessTokenRecord
	refreshTokens map[string]*refreshTokenRecord
}

func newMemoryStore(cfg Config) *memoryStore {
	nowFn := cfg.Now
	if nowFn == nil {
		nowFn = time.Now
	}
	st := &memoryStore{
		now:           nowFn,
		clients:       make(map[string]Client, len(cfg.Clients)),
		users:         make(map[string]*User, len(cfg.Users)),
		authCodes:     make(map[string]*authCodeRecord),
		families:      make(map[string]*tokenFamily),
		accessTokens:  make(map[string]*accessTokenRecord),
		refreshTokens: make(map[string]*refreshTokenRecord),
	}
	for _, c := range cfg.Clients {
		cp := c
		cp.RedirectURIs = slices.Clone(c.RedirectURIs)
		cp.AllowedScopes = slices.Clone(c.AllowedScopes)
		st.clients[c.ClientID] = cp
	}
	for _, u := range cfg.Users {
		cp := u
		cp.PermissionKeys = slices.Clone(u.PermissionKeys)
		st.users[u.UserID] = &cp
	}
	return st
}

func hashSecret(raw string) string {
	sum := sha256.Sum256([]byte(raw))
	return hex.EncodeToString(sum[:])
}

func randomOpaqueToken(byteLen int) (string, error) {
	buf := make([]byte, byteLen)
	if _, err := rand.Read(buf); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(buf), nil
}

func s256Challenge(verifier string) string {
	sum := sha256.Sum256([]byte(verifier))
	return base64.RawURLEncoding.EncodeToString(sum[:])
}

func constantTimeEqual(a, b string) bool {
	if len(a) != len(b) {
		return false
	}
	return subtle.ConstantTimeCompare([]byte(a), []byte(b)) == 1
}

func (st *memoryStore) getClient(clientID string) (Client, bool) {
	st.mu.Lock()
	defer st.mu.Unlock()
	c, ok := st.clients[clientID]
	return c, ok
}

func (st *memoryStore) getUser(userID string) (User, bool) {
	st.mu.Lock()
	defer st.mu.Unlock()
	u, ok := st.users[userID]
	if !ok {
		return User{}, false
	}
	cp := *u
	cp.PermissionKeys = slices.Clone(u.PermissionKeys)
	return cp, true
}

func (st *memoryStore) verifyUserCredentials(userID, password string) (User, bool) {
	st.mu.Lock()
	defer st.mu.Unlock()
	u, ok := st.users[userID]
	if !ok || u.Disabled {
		return User{}, false
	}
	if !constantTimeEqual(password, u.Password) {
		return User{}, false
	}
	cp := *u
	cp.PermissionKeys = slices.Clone(u.PermissionKeys)
	return cp, true
}

func (st *memoryStore) disableUser(userID string) {
	st.mu.Lock()
	defer st.mu.Unlock()
	u, ok := st.users[userID]
	if !ok {
		return
	}
	u.Disabled = true
	for id, fam := range st.families {
		if fam.UserID == userID {
			st.revokeFamilyLocked(id)
		}
	}
}

func (st *memoryStore) enableUser(userID string) {
	st.mu.Lock()
	defer st.mu.Unlock()
	if u, ok := st.users[userID]; ok {
		u.Disabled = false
	}
}

func (st *memoryStore) setUserPermissions(userID string, keys []string) {
	st.mu.Lock()
	defer st.mu.Unlock()
	if u, ok := st.users[userID]; ok {
		u.PermissionKeys = slices.Clone(keys)
	}
}

func (st *memoryStore) createAuthCode(
	clientID, userID, redirectURI, scope, codeChallenge, resource string,
	ttl time.Duration,
) (string, error) {
	rawCode, err := randomOpaqueToken(32)
	if err != nil {
		return "", err
	}
	codeHash := hashSecret(rawCode)

	st.mu.Lock()
	defer st.mu.Unlock()
	u, ok := st.users[userID]
	if !ok || u.Disabled {
		return "", errInvalidGrant
	}
	st.authCodes[codeHash] = &authCodeRecord{
		CodeHash:      codeHash,
		ClientID:      clientID,
		UserID:        userID,
		RedirectURI:   redirectURI,
		Scope:         scope,
		CodeChallenge: codeChallenge,
		Resource:      resource,
		ExpiresAt:     st.now().Add(ttl),
	}
	return rawCode, nil
}

func (st *memoryStore) exchangeAuthCode(
	rawCode, clientID, redirectURI, codeVerifier, reqResource string,
	accessTTL, refreshTTL time.Duration,
) (*issuedTokenPair, error) {
	codeHash := hashSecret(rawCode)

	st.mu.Lock()
	defer st.mu.Unlock()

	rec, ok := st.authCodes[codeHash]
	if !ok {
		return nil, errInvalidGrant
	}
	if rec.Used {
		if rec.FamilyID != "" {
			st.revokeFamilyLocked(rec.FamilyID)
		}
		return nil, errInvalidGrant
	}
	now := st.now()
	if !now.Before(rec.ExpiresAt) {
		return nil, errInvalidGrant
	}
	if rec.ClientID != clientID || rec.RedirectURI != redirectURI {
		return nil, errInvalidGrant
	}
	if codeVerifier == "" || !constantTimeEqual(s256Challenge(codeVerifier), rec.CodeChallenge) {
		return nil, errInvalidGrant
	}
	resolvedResource, err := resolveTokenResource(rec.Resource, reqResource)
	if err != nil {
		return nil, err
	}
	u, ok := st.users[rec.UserID]
	if !ok || u.Disabled {
		return nil, errInvalidGrant
	}

	familyID, err := randomOpaqueToken(16)
	if err != nil {
		return nil, err
	}
	fam := &tokenFamily{
		ID:       familyID,
		ClientID: rec.ClientID,
		UserID:   rec.UserID,
		Scope:    rec.Scope,
		Resource: resolvedResource,
	}
	st.families[familyID] = fam
	rec.Used = true
	rec.FamilyID = familyID

	return st.issuePairLocked(fam, now, accessTTL, refreshTTL)
}

func resolveTokenResource(boundResource, reqResource string) (string, error) {
	if reqResource != "" {
		if boundResource != "" && reqResource != boundResource {
			return "", errInvalidTarget
		}
		return reqResource, nil
	}
	return boundResource, nil
}

func (st *memoryStore) rotateRefreshToken(
	rawRefresh, clientID, reqResource string,
	accessTTL, refreshTTL time.Duration,
) (*issuedTokenPair, error) {
	refreshHash := hashSecret(rawRefresh)

	st.mu.Lock()
	defer st.mu.Unlock()

	rec, ok := st.refreshTokens[refreshHash]
	if !ok {
		return nil, errInvalidGrant
	}
	fam := st.families[rec.FamilyID]
	if rec.Rotated || rec.Revoked || fam == nil || fam.Revoked {
		if fam != nil {
			st.revokeFamilyLocked(fam.ID)
		}
		return nil, errInvalidGrant
	}
	if rec.ClientID != clientID {
		return nil, errInvalidGrant
	}
	now := st.now()
	if !now.Before(rec.ExpiresAt) {
		return nil, errInvalidGrant
	}
	if reqResource != "" && rec.Resource != "" && reqResource != rec.Resource {
		return nil, errInvalidTarget
	}
	u, ok := st.users[rec.UserID]
	if !ok || u.Disabled {
		return nil, errInvalidGrant
	}

	rec.Rotated = true
	return st.issuePairLocked(fam, now, accessTTL, refreshTTL)
}

func (st *memoryStore) issuePairLocked(
	fam *tokenFamily,
	now time.Time,
	accessTTL, refreshTTL time.Duration,
) (*issuedTokenPair, error) {
	rawAccess, err := randomOpaqueToken(32)
	if err != nil {
		return nil, err
	}
	rawRefresh, err := randomOpaqueToken(32)
	if err != nil {
		return nil, err
	}
	accessHash := hashSecret(rawAccess)
	refreshHash := hashSecret(rawRefresh)

	st.accessTokens[accessHash] = &accessTokenRecord{
		TokenHash: accessHash,
		FamilyID:  fam.ID,
		ClientID:  fam.ClientID,
		UserID:    fam.UserID,
		Scope:     fam.Scope,
		Resource:  fam.Resource,
		ExpiresAt: now.Add(accessTTL),
	}
	st.refreshTokens[refreshHash] = &refreshTokenRecord{
		TokenHash: refreshHash,
		FamilyID:  fam.ID,
		ClientID:  fam.ClientID,
		UserID:    fam.UserID,
		Scope:     fam.Scope,
		Resource:  fam.Resource,
		ExpiresAt: now.Add(refreshTTL),
	}
	return &issuedTokenPair{
		AccessToken:  rawAccess,
		RefreshToken: rawRefresh,
		ExpiresIn:    int64(accessTTL.Seconds()),
		Scope:        fam.Scope,
	}, nil
}

func (st *memoryStore) revokeToken(rawToken, clientID string) {
	if rawToken == "" {
		return
	}
	digest := hashSecret(rawToken)

	st.mu.Lock()
	defer st.mu.Unlock()

	if ref, ok := st.refreshTokens[digest]; ok {
		if clientID == "" || ref.ClientID == clientID {
			ref.Revoked = true
			st.revokeFamilyLocked(ref.FamilyID)
		}
		return
	}
	if acc, ok := st.accessTokens[digest]; ok {
		if clientID == "" || acc.ClientID == clientID {
			acc.Revoked = true
		}
	}
}

func (st *memoryStore) validateAccessToken(rawToken, expectedResource string) (*AccessTokenInfo, error) {
	if rawToken == "" {
		return nil, ErrInvalidToken
	}
	digest := hashSecret(rawToken)

	st.mu.Lock()
	defer st.mu.Unlock()

	rec, ok := st.accessTokens[digest]
	if !ok || rec.Revoked {
		return nil, ErrInvalidToken
	}
	if !st.now().Before(rec.ExpiresAt) {
		return nil, ErrInvalidToken
	}
	fam := st.families[rec.FamilyID]
	if fam == nil || fam.Revoked {
		return nil, ErrInvalidToken
	}
	u, ok := st.users[rec.UserID]
	if !ok || u.Disabled {
		return nil, ErrInvalidToken
	}
	if expectedResource != "" && rec.Resource != expectedResource {
		return nil, ErrInvalidToken
	}

	keys := slices.Clone(u.PermissionKeys)
	if keys == nil {
		keys = []string{}
	}
	return &AccessTokenInfo{
		UserID:         u.UserID,
		ClientID:       rec.ClientID,
		Scope:          rec.Scope,
		Resource:       rec.Resource,
		PermissionKeys: keys,
		ExpiresAt:      rec.ExpiresAt,
	}, nil
}

func (st *memoryStore) revokeFamilyLocked(familyID string) {
	if fam, ok := st.families[familyID]; ok {
		fam.Revoked = true
	}
	for _, acc := range st.accessTokens {
		if acc.FamilyID == familyID {
			acc.Revoked = true
		}
	}
	for _, ref := range st.refreshTokens {
		if ref.FamilyID == familyID {
			ref.Revoked = true
		}
	}
}
