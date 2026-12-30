package engine

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"net/http"
	"strings"

	"github.com/cfj1996/fde-studio/hub/pkg/bizpack"
)

// OfflineSample defines a recorded upstream HTTP response fixture validated offline
// against a BizPack's envelope, error classification, pagination, mapping/codec, and DLP pipeline.
type OfflineSample struct {
	Name          string            `yaml:"name" json:"name"`
	RequestID     string            `yaml:"request_id" json:"request_id"`
	Status        int               `yaml:"status" json:"status"`
	Headers       map[string]string `yaml:"headers,omitempty" json:"headers,omitempty"`
	RawBody       string            `yaml:"raw_body" json:"raw_body"`
	ExpectDecoded map[string]any    `yaml:"expect_decoded,omitempty" json:"expect_decoded,omitempty"`
	ExpectError   string            `yaml:"expect_error,omitempty" json:"expect_error,omitempty"`
}

// SampleResult captures the pass/fail outcome of a single OfflineSample validation run.
type SampleResult struct {
	Name   string
	Passed bool
	Error  string
}

// RunOfflineSamples executes each OfflineSample locally with zero network I/O by feeding
// recorded status, headers, and raw body bytes directly through RequestExecutor.processResponse.
func RunOfflineSamples(ctx context.Context, p *bizpack.Pack, samples []OfflineSample) []SampleResult {
	if ctx == nil {
		ctx = context.Background()
	}
	results := make([]SampleResult, len(samples))
	if len(samples) == 0 {
		return results
	}
	exec, err := newOfflineRequestExecutor(p)
	if err != nil {
		for i, s := range samples {
			results[i] = SampleResult{Name: s.Name, Passed: false, Error: err.Error()}
		}
		return results
	}
	for i, sample := range samples {
		results[i] = runSingleOfflineSample(ctx, exec, sample)
	}
	return results
}

func newOfflineRequestExecutor(p *bizpack.Pack) (*RequestExecutor, error) {
	if p == nil {
		return nil, errors.New("engine: pack must not be nil")
	}
	eval, err := NewCELEvaluator(p, DefaultCELTimeout, DefaultCELCostLimit)
	if err != nil {
		return nil, err
	}
	reg, err := bizpack.NewRegistry(p)
	if err != nil {
		return nil, fmt.Errorf("engine: init bizpack registry: %w", err)
	}
	r := &RequestExecutor{
		pack:            p,
		eval:            eval,
		registry:        reg,
		requests:        make(map[string]*bizpack.Request, len(p.Requests)),
		envelopes:       make(map[string]bizpack.EnvelopeDef),
		headersProfiles: make(map[string]map[string]string),
		paginations:     make(map[string]bizpack.PaginationDef),
		mappingObjects:  make(map[string]string, len(p.Mappings)),
		maxRespBytes:    resolvePositiveInt64(int64(p.Manifest.Limits.MaxResponseBytes), DefaultMaxResponseBytes),
		queryPageMax:    resolvePositiveInt(p.Manifest.Limits.QueryPageMax, DefaultQueryPageMax),
		llmMaxBytes:     resolvePositiveInt(p.Manifest.Limits.LLMMaxBytes, DefaultLLMMaxBytes),
		llmMaxRows:      resolvePositiveInt(p.Manifest.Limits.LLMMaxRows, DefaultLLMMaxRows),
	}
	r.indexPack(p)
	return r, nil
}

func runSingleOfflineSample(ctx context.Context, exec *RequestExecutor, sample OfflineSample) SampleResult {
	if err := ctx.Err(); err != nil {
		return SampleResult{Name: sample.Name, Passed: false, Error: err.Error()}
	}
	req, ok := exec.requests[sample.RequestID]
	if !ok {
		return SampleResult{
			Name:   sample.Name,
			Passed: false,
			Error:  fmt.Sprintf("unknown request %q", sample.RequestID),
		}
	}
	status := sample.Status
	if status <= 0 {
		status = http.StatusOK
	}
	hdr := make(http.Header, len(sample.Headers))
	for k, v := range sample.Headers {
		hdr.Set(k, v)
	}
	res, err := exec.processResponse(ctx, req, status, hdr, []byte(sample.RawBody))
	wantErr := strings.TrimSpace(sample.ExpectError)
	if wantErr != "" {
		return verifyOfflineExpectedError(sample.Name, wantErr, err)
	}
	if err != nil {
		return SampleResult{Name: sample.Name, Passed: false, Error: fmt.Sprintf("unexpected error: %v", err)}
	}
	if len(sample.ExpectDecoded) > 0 {
		if mismatch := matchOfflineExpectDecoded(sample.ExpectDecoded, res); mismatch != nil {
			return SampleResult{Name: sample.Name, Passed: false, Error: mismatch.Error()}
		}
	}
	return SampleResult{Name: sample.Name, Passed: true}
}

func verifyOfflineExpectedError(name, wantCategory string, err error) SampleResult {
	if err == nil {
		return SampleResult{
			Name:   name,
			Passed: false,
			Error:  fmt.Sprintf("expected error category %q, got success", wantCategory),
		}
	}
	var upErr *UpstreamError
	if !errors.As(err, &upErr) {
		return SampleResult{
			Name:   name,
			Passed: false,
			Error:  fmt.Sprintf("expected upstream error category %q, got %v", wantCategory, err),
		}
	}
	if string(upErr.Category) != wantCategory {
		return SampleResult{
			Name:   name,
			Passed: false,
			Error:  fmt.Sprintf("expected error category %q, got %q (%s)", wantCategory, upErr.Category, upErr.Message),
		}
	}
	return SampleResult{Name: name, Passed: true}
}

func matchOfflineExpectDecoded(expect map[string]any, res *RequestResult) error {
	if res == nil {
		return errors.New("expected decoded result, got nil")
	}
	if m, ok := res.Data.(map[string]any); ok {
		actual := m
		if res.Total != nil {
			if _, hasTotal := m["total"]; !hasTotal {
				actual = make(map[string]any, len(m)+1)
				for k, v := range m {
					actual[k] = v
				}
				actual["total"] = *res.Total
			}
		}
		return matchOfflineValue("decoded", expect, actual)
	}
	if slice, ok := offlineSliceOfAny(res.Data); ok {
		actual := map[string]any{"items": slice}
		if res.Total != nil {
			actual["total"] = *res.Total
		}
		return matchOfflineValue("decoded", expect, actual)
	}
	return fmt.Errorf("decoded: expected object or list for expect_decoded, got %T", res.Data)
}

func matchOfflineValue(path string, expected, actual any) error {
	expected = normalizeOfflineDecimal(expected)
	actual = normalizeOfflineDecimal(actual)
	if expected == nil {
		if actual != nil {
			return fmt.Errorf("%s: expected nil, got %v (%T)", path, actual, actual)
		}
		return nil
	}
	if expMap, ok := expected.(map[string]any); ok {
		actMap, ok := actual.(map[string]any)
		if !ok {
			return fmt.Errorf("%s: expected map, got %T", path, actual)
		}
		for _, k := range sortedStringKeys(expMap) {
			actVal, exists := actMap[k]
			if !exists {
				return fmt.Errorf("%s.%s: missing expected key", path, k)
			}
			if err := matchOfflineValue(path+"."+k, expMap[k], actVal); err != nil {
				return err
			}
		}
		return nil
	}
	if expSlice, ok := offlineSliceOfAny(expected); ok {
		actSlice, ok := offlineSliceOfAny(actual)
		if !ok {
			return fmt.Errorf("%s: expected list, got %T", path, actual)
		}
		if len(expSlice) != len(actSlice) {
			return fmt.Errorf("%s: expected list len %d, got %d", path, len(expSlice), len(actSlice))
		}
		for i := range expSlice {
			if err := matchOfflineValue(fmt.Sprintf("%s[%d]", path, i), expSlice[i], actSlice[i]); err != nil {
				return err
			}
		}
		return nil
	}
	return matchOfflineScalar(path, expected, actual)
}

func matchOfflineScalar(path string, expected, actual any) error {
	if ei, ok := offlineNumericInt64(expected); ok {
		ai, aok := offlineNumericInt64(actual)
		if !aok || ei != ai {
			return fmt.Errorf("%s: expected %v (%T), got %v (%T)", path, expected, expected, actual, actual)
		}
		return nil
	}
	if ef, ok := offlineNumericFloat64(expected); ok {
		af, aok := offlineNumericFloat64(actual)
		if !aok || ef != af {
			return fmt.Errorf("%s: expected %v (%T), got %v (%T)", path, expected, expected, actual, actual)
		}
		return nil
	}
	if expected != actual {
		return fmt.Errorf("%s: expected %v (%T), got %v (%T)", path, expected, expected, actual, actual)
	}
	return nil
}

func normalizeOfflineDecimal(v any) any {
	if d, ok := v.(bizpack.Decimal); ok {
		return d.String()
	}
	return v
}

func offlineSliceOfAny(v any) ([]any, bool) {
	switch tv := v.(type) {
	case []any:
		return tv, true
	case []map[string]any:
		out := make([]any, len(tv))
		for i, m := range tv {
			out[i] = m
		}
		return out, true
	case []string:
		out := make([]any, len(tv))
		for i, s := range tv {
			out[i] = s
		}
		return out, true
	default:
		return nil, false
	}
}

func offlineNumericInt64(v any) (int64, bool) {
	switch tv := v.(type) {
	case int:
		return int64(tv), true
	case int64:
		return tv, true
	case int32:
		return int64(tv), true
	case int16:
		return int64(tv), true
	case int8:
		return int64(tv), true
	case uint:
		if uint64(tv) > math.MaxInt64 {
			return 0, false
		}
		return int64(tv), true
	case uint64:
		if tv > math.MaxInt64 {
			return 0, false
		}
		return int64(tv), true
	case uint32:
		return int64(tv), true
	case uint16:
		return int64(tv), true
	case uint8:
		return int64(tv), true
	case float64:
		if math.IsNaN(tv) || math.IsInf(tv, 0) || tv < math.MinInt64 || tv >= float64(1<<63) || math.Trunc(tv) != tv {
			return 0, false
		}
		return int64(tv), true
	case json.Number:
		if n, err := tv.Int64(); err == nil {
			return n, true
		}
		return 0, false
	default:
		return 0, false
	}
}

func offlineNumericFloat64(v any) (float64, bool) {
	switch tv := v.(type) {
	case float64:
		return tv, !math.IsNaN(tv)
	case float32:
		return float64(tv), !math.IsNaN(float64(tv))
	case json.Number:
		f, err := tv.Float64()
		return f, err == nil && !math.IsNaN(f)
	default:
		return 0, false
	}
}
