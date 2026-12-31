package bizpack

import (
	"fmt"
	"slices"
	"strings"
)

func flattenTreeNodes(roots []any, childrenField string) ([]any, error) {
	out := make([]any, 0, len(roots))
	visited := 0
	var walk func(nodes []any, depth int, ancIDs, ancNames []string) error
	walk = func(nodes []any, depth int, ancIDs, ancNames []string) error {
		if len(nodes) > 0 && depth > MaxTreeFlattenDepth {
			return fmt.Errorf("tree depth %d exceeds limit %d", depth, MaxTreeFlattenDepth)
		}
		for _, raw := range nodes {
			visited++
			if visited > MaxTreeFlattenNodes {
				return fmt.Errorf("node count exceeds limit %d", MaxTreeFlattenNodes)
			}
			nodeMap, ok := raw.(map[string]any)
			if !ok {
				return fmt.Errorf("expected node map, got %T", raw)
			}
			children, err := extractNodeChildren(nodeMap, childrenField)
			if err != nil {
				return err
			}
			idStr := pickMapString(nodeMap, "id", "value")
			if idStr != "" && slices.Contains(ancIDs, idStr) {
				return fmt.Errorf("ancestor cycle detected at node id %q", idStr)
			}
			nameStr := pickMapString(nodeMap, "name", "label", "title")
			pathIDs := append(append([]string(nil), ancIDs...), idStr)
			pathNames := append(append([]string(nil), ancNames...), nameStr)

			flat := make(map[string]any, len(nodeMap)+4)
			for k, v := range nodeMap {
				if k != childrenField {
					flat[k] = cloneValue(v)
				}
			}
			if _, hasParent := flat["parent_id"]; !hasParent && len(ancIDs) > 0 {
				flat["parent_id"] = ancIDs[len(ancIDs)-1]
			}
			flat["depth"] = int64(depth)
			flat["is_leaf"] = len(children) == 0
			flat["path_ids"] = pathIDs
			flat["path_names"] = strings.Join(pathNames, " > ")
			out = append(out, flat)

			if len(children) > 0 {
				if err := walk(children, depth+1, pathIDs, pathNames); err != nil {
					return err
				}
			}
		}
		return nil
	}
	if err := walk(roots, 0, nil, nil); err != nil {
		return nil, err
	}
	return out, nil
}

func extractNodeChildren(node map[string]any, childrenField string) ([]any, error) {
	raw, exists := node[childrenField]
	if !exists || raw == nil {
		return nil, nil
	}
	children, ok := raw.([]any)
	if !ok {
		return nil, fmt.Errorf("field %q must be a list, got %T", childrenField, raw)
	}
	return children, nil
}

func pickMapString(m map[string]any, keys ...string) string {
	for _, k := range keys {
		if v, ok := m[k]; ok && v != nil {
			return fmt.Sprint(v)
		}
	}
	return ""
}

type parsedSpecGroup struct {
	name   string
	values []string
}

func buildCartesianSpecs(rawGroups []any) ([]any, error) {
	if len(rawGroups) == 0 {
		return []any{}, nil
	}
	groups, total, err := parseAndBoundSpecGroups(rawGroups)
	if err != nil {
		return nil, err
	}
	if total == 0 {
		return []any{}, nil
	}
	out := make([]any, 0, total)
	chosen := make([]string, len(groups))
	var gen func(idx int)
	gen = func(idx int) {
		if idx == len(groups) {
			keyParts := make([]string, len(groups))
			specs := make(map[string]any, len(groups))
			for i, g := range groups {
				keyParts[i] = g.name + "=" + chosen[i]
				specs[g.name] = chosen[i]
			}
			out = append(out, map[string]any{
				"key":   strings.Join(keyParts, "|"),
				"specs": specs,
			})
			return
		}
		for _, v := range groups[idx].values {
			chosen[idx] = v
			gen(idx + 1)
		}
	}
	gen(0)
	return out, nil
}

func parseAndBoundSpecGroups(rawGroups []any) ([]parsedSpecGroup, int, error) {
	groups := make([]parsedSpecGroup, 0, len(rawGroups))
	seenNames := make(map[string]bool, len(rawGroups))
	total := 1
	hasEmpty := false
	for i, rg := range rawGroups {
		gm, ok := rg.(map[string]any)
		if !ok {
			return nil, 0, fmt.Errorf("specGroups[%d] must be a map, got %T", i, rg)
		}
		name := strings.TrimSpace(pickMapString(gm, "name", "key", "label"))
		if name == "" {
			return nil, 0, fmt.Errorf("specGroups[%d] missing non-empty name", i)
		}
		if seenNames[name] {
			return nil, 0, fmt.Errorf("duplicate spec group name %q", name)
		}
		seenNames[name] = true
		vals, err := extractSpecGroupValues(gm, i)
		if err != nil {
			return nil, 0, err
		}
		if len(vals) == 0 {
			hasEmpty = true
		} else if !hasEmpty {
			if len(vals) > MaxCartesianCombinations || total*len(vals) > MaxCartesianCombinations {
				return nil, 0, fmt.Errorf("combination count exceeds limit %d", MaxCartesianCombinations)
			}
			total *= len(vals)
		}
		groups = append(groups, parsedSpecGroup{name: name, values: vals})
	}
	if hasEmpty {
		return groups, 0, nil
	}
	return groups, total, nil
}

func extractSpecGroupValues(gm map[string]any, groupIdx int) ([]string, error) {
	var rawVals any
	for _, k := range []string{"values", "options", "items"} {
		if v, exists := gm[k]; exists {
			rawVals = v
			break
		}
	}
	if rawVals == nil {
		return nil, nil
	}
	slice, ok := rawVals.([]any)
	if !ok {
		return nil, fmt.Errorf("specGroups[%d].values must be a list, got %T", groupIdx, rawVals)
	}
	vals := make([]string, len(slice))
	for j, item := range slice {
		if im, isMap := item.(map[string]any); isMap {
			vals[j] = pickMapString(im, "value", "name", "label")
		} else if item != nil {
			vals[j] = fmt.Sprint(item)
		}
		if strings.TrimSpace(vals[j]) == "" {
			return nil, fmt.Errorf("specGroups[%d].values[%d] must be non-empty", groupIdx, j)
		}
	}
	return vals, nil
}

func mergeListsByKey(oldList, newList []any, keyField string) ([]any, error) {
	if len(oldList) > MaxMergeListItems || len(newList) > MaxMergeListItems {
		return nil, fmt.Errorf("list size exceeds limit %d", MaxMergeListItems)
	}
	oldByKey := make(map[string]map[string]any, len(oldList))
	for i, item := range oldList {
		m, ok := item.(map[string]any)
		if !ok {
			return nil, fmt.Errorf("oldList[%d] must be a map, got %T", i, item)
		}
		kv, exists := m[keyField]
		if !exists || kv == nil {
			return nil, fmt.Errorf("oldList[%d] missing key field %q", i, keyField)
		}
		oldByKey[fmt.Sprint(kv)] = m
	}

	out := make([]any, 0, len(newList))
	for i, item := range newList {
		nm, ok := item.(map[string]any)
		if !ok {
			return nil, fmt.Errorf("newList[%d] must be a map, got %T", i, item)
		}
		kv, exists := nm[keyField]
		if !exists || kv == nil {
			return nil, fmt.Errorf("newList[%d] missing key field %q", i, keyField)
		}
		kStr := fmt.Sprint(kv)
		merged := make(map[string]any, len(nm)+4)
		if prev, found := oldByKey[kStr]; found {
			for fk, fv := range prev {
				merged[fk] = cloneValue(fv)
			}
		}
		for fk, fv := range nm {
			if _, existed := merged[fk]; !existed || fv != nil {
				merged[fk] = cloneValue(fv)
			}
		}
		out = append(out, merged)
	}
	return out, nil
}
