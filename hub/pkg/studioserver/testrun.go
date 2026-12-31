package studioserver

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"gopkg.in/yaml.v3"

	"github.com/cfj1996/fde-studio/hub/pkg/bizpack"
	"github.com/cfj1996/fde-studio/hub/pkg/engine"
)

// TestRun executes offline samples and optional online fixtures against base_url
// with an ephemeral in-memory token (never persisted or echoed).
func (s *Service) TestRun(ctx context.Context, req TestRunRequest, localToken string) (*TestRunResponse, error) {
	cleanDir, err := s.cleanDir(req.PackDir, "pack_dir")
	if err != nil {
		return nil, err
	}
	pack, err := bizpack.LoadDir(os.DirFS(cleanDir))
	if err != nil {
		return nil, &ServiceError{Status: http.StatusBadRequest, Code: "pack_load_failed", Message: err.Error()}
	}

	samples, err := loadOfflineSamples(cleanDir)
	if err != nil {
		return nil, &ServiceError{Status: http.StatusBadRequest, Code: "invalid_samples", Message: err.Error()}
	}
	rawOffline := engine.RunOfflineSamples(ctx, pack, samples)
	offlineOut := make([]OfflineTestResult, 0, len(rawOffline))
	allPassed := true
	for _, r := range rawOffline {
		if !r.Passed {
			allPassed = false
		}
		offlineOut = append(offlineOut, OfflineTestResult{
			Name:   r.Name,
			Passed: r.Passed,
			Error:  redactSecret(r.Error, localToken),
		})
	}

	onlineOut := make([]OnlineTestResult, 0)
	if req.RunOnline && strings.TrimSpace(req.BaseURL) != "" {
		suite, found, err := loadFixtureSuite(cleanDir)
		if err != nil {
			return nil, &ServiceError{Status: http.StatusBadRequest, Code: "invalid_fixtures", Message: err.Error()}
		}
		if found && len(suite.Cases) > 0 {
			res, passed := runOnlineFixtures(ctx, pack, req.BaseURL, localToken, suite)
			onlineOut = res
			if !passed {
				allPassed = false
			}
		}
	}

	return &TestRunResponse{
		Passed:         allPassed,
		OfflineResults: offlineOut,
		OnlineResults:  onlineOut,
	}, nil
}

func loadOfflineSamples(packDir string) ([]engine.OfflineSample, error) {
	testsDir := filepath.Join(packDir, "tests")
	candidates := []string{
		filepath.Join(testsDir, "samples.yaml"),
		filepath.Join(testsDir, "samples.yml"),
		filepath.Join(testsDir, "samples.json"),
	}
	if entries, err := os.ReadDir(filepath.Join(testsDir, "samples")); err == nil {
		names := make([]string, 0, len(entries))
		for _, e := range entries {
			if !e.IsDir() {
				names = append(names, e.Name())
			}
		}
		sort.Strings(names)
		for _, n := range names {
			candidates = append(candidates, filepath.Join(testsDir, "samples", n))
		}
	}
	var all []engine.OfflineSample
	for _, p := range candidates {
		data, err := os.ReadFile(p)
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil {
			return nil, err
		}
		parsed, err := decodeSamplesFile(p, data)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", filepath.Base(p), err)
		}
		all = append(all, parsed...)
	}
	return all, nil
}

func decodeSamplesFile(path string, data []byte) ([]engine.OfflineSample, error) {
	var list []engine.OfflineSample
	if strings.HasSuffix(strings.ToLower(path), ".json") {
		if err := json.Unmarshal(data, &list); err == nil {
			return list, nil
		}
		var wrapped struct {
			Samples []engine.OfflineSample `json:"samples"`
		}
		if err := json.Unmarshal(data, &wrapped); err != nil {
			return nil, err
		}
		return wrapped.Samples, nil
	}
	if err := yaml.Unmarshal(data, &list); err == nil && len(list) > 0 {
		return list, nil
	}
	var wrapped struct {
		Samples []engine.OfflineSample `yaml:"samples"`
	}
	if err := yaml.Unmarshal(data, &wrapped); err != nil {
		return nil, err
	}
	return wrapped.Samples, nil
}

func loadFixtureSuite(packDir string) (engine.FixtureSuite, bool, error) {
	testsDir := filepath.Join(packDir, "tests")
	for _, name := range []string{"fixtures.yaml", "fixtures.yml", "fixtures.json"} {
		full := filepath.Join(testsDir, name)
		data, err := os.ReadFile(full)
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil {
			return engine.FixtureSuite{}, false, err
		}
		var suite engine.FixtureSuite
		if strings.HasSuffix(name, ".json") {
			err = json.Unmarshal(data, &suite)
		} else {
			err = yaml.Unmarshal(data, &suite)
		}
		if err != nil {
			return engine.FixtureSuite{}, false, fmt.Errorf("%s: %w", name, err)
		}
		return suite, true, nil
	}
	return engine.FixtureSuite{}, false, nil
}

func runOnlineFixtures(ctx context.Context, pack *bizpack.Pack, baseURL, localToken string, suite engine.FixtureSuite) ([]OnlineTestResult, bool) {
	kindByID := make(map[string]string, len(suite.Cases))
	for _, c := range suite.Cases {
		kindByID[c.ID] = c.Kind
	}
	cfg := engine.RuntimeConfig{
		BaseURL:         strings.TrimSpace(baseURL),
		AllowPrivateNet: true,
		Tokens:          newMemoryTokenProvider(localToken),
		Audit:           engine.NewMemoryAuditSink(),
	}
	principal := engine.Principal{
		TenantID:     "studio-local",
		FDEUserID:    "studio-dev",
		UpstreamUser: "studio-dev",
		SessionID:    "studio-test-run",
		PolicyEpoch:  1,
	}
	raw := engine.RunFixtureSuite(ctx, pack, cfg, principal, suite, nil)
	out := make([]OnlineTestResult, 0, len(raw))
	allPassed := true
	for _, r := range raw {
		kind := kindByID[r.ID]
		if kind == "" {
			kind = "fixture"
		}
		msg := redactSecret(r.Message, localToken)
		switch r.Status {
		case engine.FixtureStatusPassed:
			out = append(out, OnlineTestResult{Name: r.ID, Kind: kind, Passed: true})
		case engine.FixtureStatusLegacyValidationGap:
			out = append(out, OnlineTestResult{Name: r.ID, Kind: kind, Passed: true, Warning: msg})
		default:
			allPassed = false
			out = append(out, OnlineTestResult{Name: r.ID, Kind: kind, Passed: false, Error: msg})
		}
	}
	return out, allPassed
}
