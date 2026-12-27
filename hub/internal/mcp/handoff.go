package mcp

import (
	"context"
	"fmt"
	"math"
	"sort"
	"strings"
	"sync"

	"github.com/cfj1996/fde-studio/hub/internal/auth"
	"github.com/cfj1996/fde-studio/hub/internal/celengine"
	"github.com/cfj1996/fde-studio/hub/internal/pack"
	"github.com/cfj1996/fde-studio/hub/internal/pipeline"
	"github.com/google/cel-go/cel"
)

const (
	maxSuggestedNextNodes = 8
)

// SuggestedNextNode is a Hub-verified, permission-filtered next-step recommendation returned after
// capability execution or workspace staging so upstream Agents can personalize ranking without hallucinating
// unauthorized or non-existent capabilities.
type SuggestedNextNode struct {
	CapabilityID     string         `json:"capability_id"`
	PackID           string         `json:"pack_id"`
	Title            string         `json:"title"`
	MappedParams     map[string]any `json:"mapped_params,omitempty"`
	IntentHints      []string       `json:"intent_hints,omitempty"`
	Reason           string         `json:"reason,omitempty"`
	PreferenceWeight float64        `json:"preference_weight"`
	Source           string         `json:"source,omitempty"` // "handoff_edge" | "entity_index"
}

// HandoffEngine computes entity-driven, permission-filtered suggested_next_nodes[] combining:
// 1. Explicit Capability.HandoffEdges (evaluating CEL when_expr and param_mapping against output)
// 2. Same-entity capability discovery across active installed packs
// 3. Strict Fail-Closed federated permission key filtering per candidate
// 4. Per-user historical invocation frequency weight hints.
type HandoffEngine struct {
	registry    PackRegistry
	permissions *auth.PermissionClient
	connectors  pipeline.ConnectorResolver
	celEnv      *cel.Env
	costLimit   uint64

	mu       sync.RWMutex
	userFreq map[string]map[string]int // userID -> capabilityID -> count
}

// NewHandoffEngine creates a HandoffEngine with a bounded cel-go environment supporting `output` bindings.
func NewHandoffEngine(registry PackRegistry, permissions *auth.PermissionClient, connectors pipeline.ConnectorResolver) (*HandoffEngine, error) {
	dynMap := cel.MapType(cel.StringType, cel.DynType)
	env, err := cel.NewEnv(
		cel.Variable("output", dynMap),
		cel.Variable("input", dynMap),
		cel.Variable("draft", dynMap),
		cel.Variable("base", dynMap),
		cel.Variable("steps", dynMap),
		cel.Variable("user", dynMap),
		cel.Variable("host", dynMap),
		cel.Variable("item", cel.DynType),
		cel.Variable("resp", cel.DynType),
	)
	if err != nil {
		return nil, fmt.Errorf("mcp: init handoff cel env: %w", err)
	}
	return &HandoffEngine{
		registry:    registry,
		permissions: permissions,
		connectors:  connectors,
		celEnv:      env,
		costLimit:   celengine.DefaultCostLimit,
		userFreq:    make(map[string]map[string]int),
	}, nil
}

// RecordUsage increments a user's historical usage counter for capabilityID to inform preference_weight hints.
func (h *HandoffEngine) RecordUsage(userID, capabilityID string) {
	if h == nil || strings.TrimSpace(userID) == "" || strings.TrimSpace(capabilityID) == "" {
		return
	}
	h.mu.Lock()
	if h.userFreq[userID] == nil {
		h.userFreq[userID] = make(map[string]int)
	}
	h.userFreq[userID][capabilityID]++
	h.mu.Unlock()
}

func (h *HandoffEngine) frequencyBoost(userID, capabilityID string) float64 {
	if h == nil || strings.TrimSpace(userID) == "" {
		return 0
	}
	h.mu.RLock()
	cnt := h.userFreq[userID][capabilityID]
	h.mu.RUnlock()
	if cnt <= 0 {
		return 0
	}
	boost := 0.05 * float64(cnt)
	if boost > 0.5 {
		boost = 0.5
	}
	return math.Round(boost*1000) / 1000
}

// ComputeNextNodes computes up to 8 Fail-Closed permission-filtered SuggestedNextNodes for (p, cap, output, principal).
func (h *HandoffEngine) ComputeNextNodes(
	ctx context.Context,
	p *pack.Pack,
	capSpec pack.Capability,
	output map[string]any,
	principal *auth.Principal,
) ([]SuggestedNextNode, error) {
	if h == nil || p == nil {
		return nil, nil
	}
	if output == nil {
		output = map[string]any{}
	}
	userID := ""
	userMap := map[string]any{}
	if principal != nil {
		userID = principal.Sub
		userMap["sub"] = principal.Sub
		userMap["site_id"] = principal.SiteID
		userMap["trust_tier"] = principal.TrustTier
		if len(principal.DataScopes) > 0 {
			userMap["data_scopes"] = principal.DataScopes
		}
	}

	activation := map[string]any{
		"output": output,
		"input":  map[string]any{},
		"draft":  output,
		"base":   map[string]any{},
		"steps":  map[string]any{},
		"user":   userMap,
		"host":   map[string]any{},
		"item":   map[string]any{},
		"resp":   output,
	}

	seen := make(map[string]bool)
	if capSpec.ID != "" {
		seen[capSpec.ID] = true
	}
	candidates := make([]SuggestedNextNode, 0, len(capSpec.HandoffEdges)+4)

	// 1. Evaluate explicit HandoffEdges (local capabilities, cross-pack capabilities, or cross-pack exports).
	for _, edge := range capSpec.HandoffEdges {
		target := strings.TrimSpace(edge.Target)
		if target == "" {
			continue
		}
		if expr := strings.TrimSpace(edge.WhenExpr); expr != "" {
			ok, err := h.evalBool(expr, activation)
			if err != nil || !ok {
				continue
			}
		}

		resolvedPack, resolvedID, resolvedTitle, reqPerms, found := h.resolveTarget(ctx, p, target)
		if !found || resolvedID == "" || seen[resolvedID] {
			continue
		}

		// Fail-Closed federated permission filter on the target node.
		if !h.isAuthorized(ctx, resolvedPack, reqPerms, principal) {
			continue
		}

		mapped := make(map[string]any, len(edge.ParamMapping))
		for paramKey, expr := range edge.ParamMapping {
			val, err := h.evalAny(expr, activation)
			if err != nil {
				continue
			}
			mapped[paramKey] = val
		}

		title := strings.TrimSpace(edge.Title)
		if title == "" {
			title = resolvedTitle
		}
		if title == "" {
			title = resolvedID
		}

		weight := edge.PreferenceWeight
		if weight <= 0 {
			weight = 1.0
		}
		weight += h.frequencyBoost(userID, resolvedID)

		reason := "explicit handoff edge"
		if strings.TrimSpace(edge.WhenExpr) != "" {
			reason = fmt.Sprintf("matched handoff condition (%s)", strings.TrimSpace(edge.WhenExpr))
		}

		seen[resolvedID] = true
		candidates = append(candidates, SuggestedNextNode{
			CapabilityID:     resolvedID,
			PackID:           resolvedPack.Manifest.ID,
			Title:            title,
			MappedParams:     mapped,
			IntentHints:      append([]string(nil), edge.IntentHints...),
			Reason:           reason,
			PreferenceWeight: math.Round(weight*1000) / 1000,
			Source:           "handoff_edge",
		})
	}

	// 2. Discover same-entity capabilities across all active packs in the Registry.
	if len(capSpec.Entities) > 0 && h.registry != nil {
		entitySet := make(map[string]bool, len(capSpec.Entities))
		for _, ent := range capSpec.Entities {
			if e := strings.ToLower(strings.TrimSpace(ent)); e != "" {
				entitySet[e] = true
			}
		}
		activePacks, err := h.registry.ListActivePacks(ctx)
		if err == nil {
			for _, ap := range activePacks {
				capIDs := make([]string, 0, len(ap.Capabilities))
				for cid := range ap.Capabilities {
					capIDs = append(capIDs, cid)
				}
				sort.Strings(capIDs)
				for _, cid := range capIDs {
					other := ap.Capabilities[cid]
					if other.ID == "" {
						other.ID = cid
					}
					if seen[other.ID] {
						continue
					}
					shared := sharedEntities(entitySet, other.Entities)
					if len(shared) == 0 {
						continue
					}
					// Fail-Closed permission filter.
					if !h.isAuthorized(ctx, ap, other.RequiredPermissions, principal) {
						continue
					}

					mapped := autoMapEntityParams(shared, output, other.InputSchema)
					title := other.Name
					if title == "" {
						title = other.ID
					}
					weight := 0.5 + h.frequencyBoost(userID, other.ID)
					seen[other.ID] = true
					candidates = append(candidates, SuggestedNextNode{
						CapabilityID:     other.ID,
						PackID:           ap.Manifest.ID,
						Title:            title,
						MappedParams:     mapped,
						Reason:           fmt.Sprintf("shared entity: %s", strings.Join(shared, ", ")),
						PreferenceWeight: math.Round(weight*1000) / 1000,
						Source:           "entity_index",
					})
				}
			}
		}
	}

	sort.Slice(candidates, func(i, j int) bool {
		if candidates[i].PreferenceWeight != candidates[j].PreferenceWeight {
			return candidates[i].PreferenceWeight > candidates[j].PreferenceWeight
		}
		return candidates[i].CapabilityID < candidates[j].CapabilityID
	})

	if len(candidates) > maxSuggestedNextNodes {
		candidates = candidates[:maxSuggestedNextNodes]
	}
	return candidates, nil
}

func (h *HandoffEngine) resolveTarget(
	ctx context.Context,
	sourcePack *pack.Pack,
	target string,
) (*pack.Pack, string, string, pack.PermissionRequirement, bool) {
	// Cross-pack reference syntax: <pack_ref>::<export_or_capability_id>
	if strings.Contains(target, "::") {
		parts := strings.SplitN(target, "::", 2)
		refName := strings.TrimSpace(parts[0])
		nodeID := strings.TrimSpace(parts[1])
		if refName == "" || nodeID == "" || h.registry == nil {
			return nil, "", "", pack.PermissionRequirement{}, false
		}
		var targetPack *pack.Pack
		var err error
		if ref, ok := sourcePack.ResolvePackRef(refName); ok {
			constraint := ref.Constraint()
			if constraint == "" {
				constraint = "*"
			}
			targetPack, err = h.registry.ResolvePackVersion(ctx, ref.PackID, constraint)
		} else {
			targetPack, err = h.registry.GetActivePack(ctx, refName)
		}
		if err != nil || targetPack == nil {
			return nil, "", "", pack.PermissionRequirement{}, false
		}
		if c, ok := targetPack.Capabilities[nodeID]; ok {
			title := c.Name
			if title == "" {
				title = nodeID
			}
			return targetPack, nodeID, title, c.RequiredPermissions, true
		}
		if exp, ok := targetPack.Exports[nodeID]; ok {
			title := exp.Name
			if title == "" {
				title = nodeID
			}
			return targetPack, nodeID, title, exp.RequiredPermissions, true
		}
		return nil, "", "", pack.PermissionRequirement{}, false
	}

	// Local capability in sourcePack
	if c, ok := sourcePack.Capabilities[target]; ok {
		title := c.Name
		if title == "" {
			title = target
		}
		return sourcePack, target, title, c.RequiredPermissions, true
	}

	// Cross-pack capability lookup across active installed packs
	if h.registry != nil {
		if tp, c, ok, err := h.registry.FindCapability(ctx, target); err == nil && ok && tp != nil {
			title := c.Name
			if title == "" {
				title = target
			}
			return tp, target, title, c.RequiredPermissions, true
		}
	}
	return nil, "", "", pack.PermissionRequirement{}, false
}

func (h *HandoffEngine) isAuthorized(ctx context.Context, targetPack *pack.Pack, req pack.PermissionRequirement, principal *auth.Principal) bool {
	qKeys := req.QualifiedKeys()
	if len(qKeys) == 0 {
		return true
	}
	if h.permissions == nil || principal == nil || strings.TrimSpace(principal.Sub) == "" {
		return false
	}
	authorizer := pipeline.NewPermissionClientAuthorizer(h.permissions, h.connectors)
	return authorizer.CheckPermissions(ctx, targetPack, req, principal) == nil
}

func (h *HandoffEngine) evalBool(expr string, activation map[string]any) (bool, error) {
	val, err := h.evalAny(expr, activation)
	if err != nil {
		return false, err
	}
	b, ok := val.(bool)
	if !ok {
		return false, fmt.Errorf("expected bool from %q, got %T", expr, val)
	}
	return b, nil
}

func (h *HandoffEngine) evalAny(expr string, activation map[string]any) (any, error) {
	ast, issues := h.celEnv.Compile(strings.TrimSpace(expr))
	if issues != nil && issues.Err() != nil {
		return nil, issues.Err()
	}
	prg, err := h.celEnv.Program(ast, cel.CostLimit(h.costLimit))
	if err != nil {
		return nil, err
	}
	out, _, err := prg.Eval(activation)
	if err != nil {
		return nil, err
	}
	return out.Value(), nil
}

func sharedEntities(sourceSet map[string]bool, targetEntities []string) []string {
	var shared []string
	for _, ent := range targetEntities {
		e := strings.ToLower(strings.TrimSpace(ent))
		if e != "" && sourceSet[e] {
			shared = append(shared, e)
		}
	}
	sort.Strings(shared)
	return shared
}

func autoMapEntityParams(entities []string, output map[string]any, inputSchema map[string]any) map[string]any {
	if len(output) == 0 {
		return nil
	}
	props, _ := inputSchema["properties"].(map[string]any)
	mapped := make(map[string]any)
	for _, ent := range entities {
		candidates := []string{ent + "_id", ent + "Id", "id"}
		for _, key := range candidates {
			if val, exists := output[key]; exists && val != nil {
				if len(props) == 0 {
					mapped[key] = val
					break
				}
				if _, allowed := props[key]; allowed {
					mapped[key] = val
					break
				}
			}
		}
	}
	if len(mapped) == 0 {
		return nil
	}
	return mapped
}
