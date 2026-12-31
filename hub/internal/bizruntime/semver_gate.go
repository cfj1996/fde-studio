package bizruntime

import (
	"errors"
	"fmt"
	"regexp"
	"strconv"
	"strings"

	"github.com/cfj1996/fde-studio/hub/pkg/bizpack"
)

const (
	EnvClassTest    = "test"
	EnvClassSandbox = "sandbox"
	EnvClassStaging = "staging"
	EnvClassProd    = "prod"

	AuthModeOAuth21      = "oauth2_1"
	AuthModeTenantSecret = "tenant_secret"
	AuthModeCustomHeader = "custom_header"
	AuthModeNone         = "none"
)

var (
	ErrPrereleaseForbiddenInProd     = errors.New("bizruntime: prerelease version is forbidden in prod environment")
	ErrBreakingChangeConfirmRequired = errors.New("bizruntime: breaking changes require explicit confirmation")
	ErrPrivateNetForbidden           = errors.New("bizruntime: private/loopback network is forbidden in prod")
	ErrLocalEnvForbidden             = errors.New("bizruntime: local environment cannot be published to hub")
	ErrProdAutoDeployForbidden       = errors.New("bizruntime: auto-deploying directly to prod is forbidden; approve in Hub")

	semverPattern = regexp.MustCompile(`^v?(\d+)\.(\d+)\.(\d+)(?:-([0-9A-Za-z.-]+))?(?:\+([0-9A-Za-z.-]+))?$`)
	envIDPattern  = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,31}$`)
)

// BreakingChangeGateError carries the structured breaking diff list so Hub UI can render a confirmation gate.
type BreakingChangeGateError struct {
	FromVersion string
	ToVersion   string
	Changes     []bizpack.DiffChange
}

func (e *BreakingChangeGateError) Error() string {
	return fmt.Sprintf("%s: %s -> %s (%d breaking changes)", ErrBreakingChangeConfirmRequired, e.FromVersion, e.ToVersion, len(e.Changes))
}

func (e *BreakingChangeGateError) Unwrap() error { return ErrBreakingChangeConfirmRequired }

// ParsedSemVer holds parsed numeric and prerelease parts of a SemVer 2.0 string.
type ParsedSemVer struct {
	Major      int
	Minor      int
	Patch      int
	Prerelease string
}

// ParseSemVer parses a SemVer 2.0 version string (e.g. "1.2.3" or "1.2.3-beta.1").
func ParseSemVer(raw string) (ParsedSemVer, error) {
	m := semverPattern.FindStringSubmatch(strings.TrimSpace(raw))
	if m == nil {
		return ParsedSemVer{}, fmt.Errorf("%w: invalid semver %q (expected MAJOR.MINOR.PATCH[-prerelease])", ErrInvalidInput, raw)
	}
	maj, _ := strconv.Atoi(m[1])
	min, _ := strconv.Atoi(m[2])
	pat, _ := strconv.Atoi(m[3])
	return ParsedSemVer{Major: maj, Minor: min, Patch: pat, Prerelease: m[4]}, nil
}

// IsPrerelease returns true if version contains a SemVer prerelease suffix (e.g. -alpha, -beta.1, -rc.1).
func IsPrerelease(raw string) bool {
	v, err := ParseSemVer(raw)
	if err != nil {
		return strings.Contains(raw, "-")
	}
	return v.Prerelease != ""
}

// NormalizeEnvIDAndClass validates env_id (forbidding "local") and infers/validates env_class.
func NormalizeEnvIDAndClass(envID, requestedClass string) (string, string, error) {
	id := strings.ToLower(strings.TrimSpace(envID))
	if id == "" {
		return "", "", fmt.Errorf("%w: env_id is required", ErrInvalidInput)
	}
	if id == "local" || strings.HasPrefix(id, "local-") || strings.HasPrefix(id, "local_") {
		return "", "", ErrLocalEnvForbidden
	}
	if !envIDPattern.MatchString(id) {
		return "", "", fmt.Errorf("%w: invalid env_id %q", ErrInvalidInput, envID)
	}
	cls := strings.ToLower(strings.TrimSpace(requestedClass))
	if cls == "" {
		switch {
		case id == EnvClassProd || strings.HasPrefix(id, "prod"):
			cls = EnvClassProd
		case id == EnvClassStaging || strings.HasPrefix(id, "stag"):
			cls = EnvClassStaging
		case id == EnvClassSandbox || strings.HasPrefix(id, "sand"):
			cls = EnvClassSandbox
		default:
			cls = EnvClassTest
		}
	}
	switch cls {
	case EnvClassTest, EnvClassSandbox, EnvClassStaging, EnvClassProd:
		return id, cls, nil
	default:
		return "", "", fmt.Errorf("%w: invalid env_class %q", ErrInvalidInput, cls)
	}
}

// ValidateAuthMode validates supported per-environment authentication modes.
func ValidateAuthMode(mode string) (string, error) {
	m := strings.ToLower(strings.TrimSpace(mode))
	if m == "" {
		return AuthModeOAuth21, nil
	}
	switch m {
	case AuthModeOAuth21, AuthModeTenantSecret, AuthModeCustomHeader, AuthModeNone:
		return m, nil
	default:
		return "", fmt.Errorf("%w: unsupported auth_mode %q", ErrInvalidInput, mode)
	}
}
