package engine

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/cfj1996/fde-studio/hub/pkg/bizpack"
)

func orderDraftOperations(ops []*bizpack.Operation) ([]*bizpack.Operation, map[string]map[string]UpstreamRef, error) {
	n := len(ops)
	idxByObjAspect := make(map[string]int, n)
	idxByID := make(map[string]int, n)
	for i, op := range ops {
		idxByObjAspect[op.Object+"\x00"+sectionAspect(op)] = i
		idxByID[op.ID] = i
	}
	adj := make([][]int, n)
	inDeg := make([]int, n)
	edges := make(map[[2]int]bool)
	bindsByOp := make(map[string]map[string]UpstreamRef, n)
	addEdge := func(from, to int) {
		if from == to || edges[[2]int{from, to}] {
			return
		}
		edges[[2]int{from, to}] = true
		adj[from] = append(adj[from], to)
		inDeg[to]++
	}
	for i, op := range ops {
		collectOpEdges(i, op, ops, idxByObjAspect, idxByID, addEdge, bindsByOp)
	}
	ordered, err := topoSortPreserveOrder(ops, adj, inDeg)
	return ordered, bindsByOp, err
}

func collectOpEdges(i int, op *bizpack.Operation, ops []*bizpack.Operation, idxByObjAspect, idxByID map[string]int, addEdge func(int, int), bindsByOp map[string]map[string]UpstreamRef) {
	if op.Input != nil {
		for _, field := range sortedStringKeys(op.Input.Properties) {
			prop := op.Input.Properties[field]
			if prop.XFromUpstream == nil {
				continue
			}
			if srcIdx, ok := idxByObjAspect[op.Object+"\x00"+prop.XFromUpstream.Aspect]; ok && srcIdx != i {
				addEdge(srcIdx, i)
				if bindsByOp[op.ID] == nil {
					bindsByOp[op.ID] = make(map[string]UpstreamRef)
				}
				bindsByOp[op.ID][field] = UpstreamRef{
					FromAspect:  sectionAspect(ops[srcIdx]),
					FromOpID:    ops[srcIdx].ID,
					OutputField: prop.XFromUpstream.OutputField,
				}
			}
		}
	}
	for _, req := range op.Requires {
		if req.SatisfiableByAspect != "" {
			if srcIdx, ok := idxByObjAspect[op.Object+"\x00"+req.SatisfiableByAspect]; ok && srcIdx != i {
				addEdge(srcIdx, i)
			}
		}
	}
	if op.Commit != nil {
		for _, dep := range op.Commit.DependsOn {
			if srcIdx, ok := idxByID[dep]; ok {
				addEdge(srcIdx, i)
			} else if srcIdx, ok := idxByObjAspect[op.Object+"\x00"+dep]; ok {
				addEdge(srcIdx, i)
			}
		}
	}
}

func topoSortPreserveOrder(ops []*bizpack.Operation, adj [][]int, inDeg []int) ([]*bizpack.Operation, error) {
	ready := make([]int, 0, len(ops))
	for i := range ops {
		if inDeg[i] == 0 {
			ready = append(ready, i)
		}
	}
	out := make([]*bizpack.Operation, 0, len(ops))
	for len(ready) > 0 {
		minPos := 0
		for j := 1; j < len(ready); j++ {
			if ready[j] < ready[minPos] {
				minPos = j
			}
		}
		u := ready[minPos]
		ready = append(ready[:minPos], ready[minPos+1:]...)
		out = append(out, ops[u])
		for _, v := range adj[u] {
			inDeg[v]--
			if inDeg[v] == 0 {
				ready = append(ready, v)
			}
		}
	}
	if len(out) != len(ops) {
		return nil, errors.New("engine: cyclic dependency between draft sections")
	}
	return out, nil
}

// PatchDraft applies atomic field or cell-level patches to draft using optimistic revision
// locking (baseRevision), re-runs prepare if needed, re-evaluates all cross-section rules,
// and increments draft.Revision on success.
func (m *DraftManager) PatchDraft(ctx context.Context, draft *SessionPlanDraft, baseRevision int64, patches []DraftPatch) error {
	if m == nil || m.pack == nil {
		return errors.New("engine: draft manager pack must not be nil")
	}
	if draft == nil {
		return errors.New("engine: draft must not be nil")
	}
	if draft.Status != DraftEditing && draft.Status != DraftAwaitingConfirm {
		return fmt.Errorf("engine: draft %q in status %q cannot be patched", draft.ID, draft.Status)
	}
	if baseRevision != draft.Revision {
		return fmt.Errorf("%w: got %d, current %d", ErrDraftRevisionConflict, baseRevision, draft.Revision)
	}
	if len(patches) == 0 {
		return nil
	}
	if ctx == nil {
		ctx = context.Background()
	}
	eval, err := m.ensureEvaluator()
	if err != nil {
		return err
	}

	staged := cloneDraftSections(draft.Sections)
	touchedPrep := make(map[int]bool)
	for _, patch := range patches {
		secIdx := findDraftSectionIndex(staged, patch.SectionAspect)
		if secIdx < 0 {
			return fmt.Errorf("engine: unknown draft section %q", patch.SectionAspect)
		}
		op, ok := m.opsByID[staged[secIdx].OpID]
		if !ok {
			return fmt.Errorf("engine: unknown operation %q", staged[secIdx].OpID)
		}
		if err := validateAllowedInputField(op, patch.Field); err != nil {
			return err
		}
		if _, isBound := staged[secIdx].UpstreamBind[patch.Field]; isBound {
			return fmt.Errorf("engine: field %q.%q is upstream-bound and cannot be patched directly", staged[secIdx].Aspect, patch.Field)
		}
		if err := m.applySectionPatch(&staged[secIdx], op, patch); err != nil {
			return err
		}
		if op.Prepare != nil && prepareReferencesField(op.Prepare, patch.Field) {
			touchedPrep[secIdx] = true
		}
	}

	if err := m.refreshTouchedPrepares(ctx, eval, draft, staged, touchedPrep); err != nil {
		return err
	}
	tmp := *draft
	tmp.Sections = staged
	if err := m.evaluateDraft(ctx, eval, &tmp); err != nil {
		return err
	}
	draft.Sections = tmp.Sections
	draft.Ready = tmp.Ready
	draft.Revision++
	draft.Status = DraftEditing
	return nil
}

func (m *DraftManager) refreshTouchedPrepares(ctx context.Context, eval *CELEvaluator, draft *SessionPlanDraft, staged []DraftSection, touched map[int]bool) error {
	if len(touched) == 0 {
		return nil
	}
	principal := draft.principal
	if principal == (Principal{}) {
		principal = Principal{TenantID: draft.TenantID, FDEUserID: draft.UserID, SessionID: draft.SessionID}
	}
	var sess *SessionContext
	if len(draft.envParams) > 0 {
		sess = &SessionContext{EnvParams: deepCloneMap(draft.envParams)}
	}
	for secIdx := range staged {
		if !touched[secIdx] {
			continue
		}
		op := m.opsByID[staged[secIdx].OpID]
		if canRunSectionPrepare(op, staged[secIdx].Values) {
			prepOut, err := RunPrepare(ctx, m.pack, m.exec, eval, principal, op, staged[secIdx].Values, sess)
			if err != nil {
				return err
			}
			staged[secIdx].Prepare = prepOut
		} else {
			staged[secIdx].Prepare = nil
		}
	}
	return nil
}

func (m *DraftManager) applySectionPatch(sec *DraftSection, op *bizpack.Operation, patch DraftPatch) error {
	if sec.Values == nil {
		sec.Values = make(map[string]any)
	}
	if strings.TrimSpace(patch.RowOp) != "" {
		return m.applyRowPatch(sec, op, patch)
	}
	if strings.TrimSpace(patch.CellKey) == "" {
		if patch.Value == nil {
			delete(sec.Values, patch.Field)
		} else {
			sec.Values[patch.Field] = deepCloneValue(patch.Value)
		}
		return nil
	}
	if op != nil && op.Input != nil {
		if prop, ok := op.Input.Properties[patch.Field]; ok && prop.Type != "" && prop.Type != "array" {
			return fmt.Errorf("engine: cell_key %q cannot target non-array field %q (type=%s)", patch.CellKey, patch.Field, prop.Type)
		}
	}
	return m.applyCellPatch(sec, op, patch)
}

func (m *DraftManager) applyCellPatch(sec *DraftSection, op *bizpack.Operation, patch DraftPatch) error {
	rowField, colField, valField := m.resolveCellFields(op, patch.Field)
	rowKey, colKey, hasSep := strings.Cut(patch.CellKey, ":")
	if !hasSep {
		rowKey, colKey = "", strings.TrimSpace(patch.CellKey)
	} else {
		rowKey, colKey = strings.TrimSpace(rowKey), strings.TrimSpace(colKey)
	}
	if colKey == "" {
		return fmt.Errorf("engine: invalid empty column in cell_key %q", patch.CellKey)
	}

	rows := normalizeMapSlice(sec.Values[patch.Field])
	matchIdx := -1
	for i, row := range rows {
		if formatOptionalStr(row[rowField]) == rowKey && formatOptionalStr(row[colField]) == colKey {
			matchIdx = i
			break
		}
	}
	if patch.Value == nil {
		if matchIdx >= 0 {
			rows = append(rows[:matchIdx], rows[matchIdx+1:]...)
		}
		sec.Values[patch.Field] = mapSliceToAnySlice(rows)
		return nil
	}
	if matchIdx >= 0 {
		updateCellRow(rows[matchIdx], rowField, colField, valField, rowKey, colKey, patch.Value)
	} else {
		entry := make(map[string]any, 3)
		updateCellRow(entry, rowField, colField, valField, rowKey, colKey, patch.Value)
		rows = append(rows, entry)
	}
	sec.Values[patch.Field] = mapSliceToAnySlice(rows)
	return nil
}

func updateCellRow(entry map[string]any, rowField, colField, valField, rowKey, colKey string, val any) {
	if rowKey != "" {
		entry[rowField] = rowKey
	}
	entry[colField] = colKey
	if vm, ok := val.(map[string]any); ok {
		for k, v := range vm {
			entry[k] = deepCloneValue(v)
		}
		return
	}
	entry[valField] = deepCloneValue(val)
}

func (m *DraftManager) resolveCellFields(op *bizpack.Operation, field string) (string, string, string) {
	rowField, colField, valField := "sku_id", "level", "price"
	if op == nil || op.Input == nil {
		return rowField, colField, valField
	}
	prop, ok := op.Input.Properties[field]
	if !ok || prop.Items == nil || len(prop.Items.Properties) == 0 {
		return rowField, colField, valField
	}
	props := prop.Items.Properties
	if _, ok := props["sku_id"]; !ok {
		if ui := m.uiByOpID[op.ID]; ui != nil && ui.Overrides != nil {
			if fo, ok := ui.Overrides.Fields[field]; ok && fo.RowKey != "" {
				rowField = fo.RowKey
			}
		}
	}
	if _, ok := props["level"]; !ok {
		for _, k := range sortedStringKeys(props) {
			if len(m.resolveSchema(props[k]).Enum) > 0 {
				colField = k
				break
			}
		}
	}
	if _, ok := props["price"]; !ok {
		for _, k := range sortedStringKeys(props) {
			resolved := m.resolveSchema(props[k])
			if resolved.Type == "decimal" || resolved.Type == "number" {
				valField = k
				break
			}
		}
	}
	return rowField, colField, valField
}
