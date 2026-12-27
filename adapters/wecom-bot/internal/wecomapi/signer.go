package wecomapi

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"net/url"
	"strconv"
	"strings"
	"time"
)

// HostedURLSigner signs and verifies short-lived Hosted H5 Workspace & Inbox URLs.
type HostedURLSigner struct {
	hubH5BaseURL string
	secret       []byte
	defaultTTL   time.Duration
	nowFunc      func() time.Time
}

// SignedH5Claims represents verified metadata embedded in a signed Hosted H5 URL.
type SignedH5Claims struct {
	Kind        string // "workspace" | "inbox"
	WorkspaceID string
	OwnerID     string
	Tab         string
	ExpiresAt   time.Time
}

// NewHostedURLSigner creates a signer for Hosted H5 Workspace/Inbox URLs.
func NewHostedURLSigner(hubH5BaseURL, signingSecret string, defaultTTL time.Duration) (*HostedURLSigner, error) {
	if strings.TrimSpace(hubH5BaseURL) == "" {
		return nil, errors.New("wecomapi: hub H5 base URL is required")
	}
	if strings.TrimSpace(signingSecret) == "" {
		return nil, errors.New("wecomapi: signing secret is required")
	}
	if defaultTTL <= 0 {
		defaultTTL = 15 * time.Minute
	}
	return &HostedURLSigner{
		hubH5BaseURL: strings.TrimRight(hubH5BaseURL, "/"),
		secret:       []byte(signingSecret),
		defaultTTL:   defaultTTL,
		nowFunc:      time.Now,
	}, nil
}

// SignWorkspaceURL generates a signed Hosted H5 URL pinned to workspaceID and ownerID.
func (s *HostedURLSigner) SignWorkspaceURL(workspaceID, ownerID string) string {
	exp := s.nowFunc().Add(s.defaultTTL).Unix()
	nonce := randomHex(8)
	path := fmt.Sprintf("/h5/workspace/%s", url.PathEscape(workspaceID))
	sig := s.computeSig("workspace", workspaceID, ownerID, "", exp, nonce)

	q := url.Values{}
	q.Set("owner_id", ownerID)
	q.Set("exp", strconv.FormatInt(exp, 10))
	q.Set("nonce", nonce)
	q.Set("sig", sig)
	return fmt.Sprintf("%s%s?%s", s.hubH5BaseURL, path, q.Encode())
}

// SignInboxURL generates a signed Hosted H5 Actionable Inbox URL (drafts/approvals/alerts) for ownerID.
func (s *HostedURLSigner) SignInboxURL(ownerID, tab string) string {
	if tab == "" {
		tab = "drafts"
	}
	exp := s.nowFunc().Add(s.defaultTTL).Unix()
	nonce := randomHex(8)
	sig := s.computeSig("inbox", "", ownerID, tab, exp, nonce)

	q := url.Values{}
	q.Set("owner_id", ownerID)
	q.Set("tab", tab)
	q.Set("exp", strconv.FormatInt(exp, 10))
	q.Set("nonce", nonce)
	q.Set("sig", sig)
	return fmt.Sprintf("%s/h5/inbox?%s", s.hubH5BaseURL, q.Encode())
}

// VerifyURL validates a signed Hosted H5 Workspace or Inbox URL and returns its claims.
func (s *HostedURLSigner) VerifyURL(rawURL string) (*SignedH5Claims, error) {
	u, err := url.Parse(rawURL)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrInvalidH5URL, err)
	}
	q := u.Query()
	ownerID := q.Get("owner_id")
	expStr := q.Get("exp")
	nonce := q.Get("nonce")
	sig := q.Get("sig")
	if ownerID == "" || expStr == "" || nonce == "" || sig == "" {
		return nil, fmt.Errorf("%w: missing signature fields", ErrInvalidH5URL)
	}
	expUnix, err := strconv.ParseInt(expStr, 10, 64)
	if err != nil {
		return nil, fmt.Errorf("%w: invalid exp", ErrInvalidH5URL)
	}
	expTime := time.Unix(expUnix, 0)
	if !s.nowFunc().Before(expTime) {
		return nil, fmt.Errorf("%w: url expired", ErrInvalidH5URL)
	}

	var kind, workspaceID, tab string
	if strings.HasPrefix(u.Path, "/h5/workspace/") {
		kind = "workspace"
		workspaceID = strings.TrimPrefix(u.Path, "/h5/workspace/")
	} else if u.Path == "/h5/inbox" {
		kind = "inbox"
		tab = q.Get("tab")
	} else {
		return nil, fmt.Errorf("%w: unsupported path %q", ErrInvalidH5URL, u.Path)
	}

	expectedSig := s.computeSig(kind, workspaceID, ownerID, tab, expUnix, nonce)
	if !hmac.Equal([]byte(sig), []byte(expectedSig)) {
		return nil, fmt.Errorf("%w: signature mismatch", ErrInvalidH5URL)
	}

	return &SignedH5Claims{
		Kind:        kind,
		WorkspaceID: workspaceID,
		OwnerID:     ownerID,
		Tab:         tab,
		ExpiresAt:   expTime,
	}, nil
}

// WrapWeComOAuth2URL wraps a redirect callback URL into WeCom's snsapi_base silent-login authorize URL.
func WrapWeComOAuth2URL(corpID string, agentID int64, callbackURL, state string) string {
	q := url.Values{}
	q.Set("appid", corpID)
	q.Set("redirect_uri", callbackURL)
	q.Set("response_type", "code")
	q.Set("scope", "snsapi_base")
	if agentID > 0 {
		q.Set("agentid", strconv.FormatInt(agentID, 10))
	}
	q.Set("state", state)
	return "https://open.weixin.qq.com/connect/oauth2/authorize?" + q.Encode() + "#wechat_redirect"
}

func (s *HostedURLSigner) computeSig(kind, workspaceID, ownerID, tab string, exp int64, nonce string) string {
	mac := hmac.New(sha256.New, s.secret)
	fmt.Fprintf(mac, "%s|%s|%s|%s|%d|%s", kind, workspaceID, ownerID, tab, exp, nonce)
	return hex.EncodeToString(mac.Sum(nil))
}

func randomHex(n int) string {
	b := make([]byte, n)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}
