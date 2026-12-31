package engine

import (
	"fmt"
	"strings"

	"github.com/cfj1996/fde-studio/hub/pkg/bizpack"
)

const (
	RowOpInsert = "insert_row"
	RowOpUpdate = "update_row"
	RowOpDelete = "delete_row"
)

// applyRowPatch mutates an editable array table (`record_list`) by stable `_row_id`
// instead of fragile positional array indices.
func (m *DraftManager) applyRowPatch(sec *DraftSection, op *bizpack.Operation, patch DraftPatch) error {
	if op != nil && op.Input != nil {
		if prop, ok := op.Input.Properties[patch.Field]; ok && prop.Type != "" && prop.Type != "array" {
			return fmt.Errorf("engine: row_op %q cannot target non-array field %q (type=%s)", patch.RowOp, patch.Field, prop.Type)
		}
	}
	rowID := strings.TrimSpace(patch.RowID)
	if rowID == "" {
		return fmt.Errorf("engine: row_op %q requires non-empty row_id", patch.RowOp)
	}
	rows := normalizeMapSlice(sec.Values[patch.Field])

	switch patch.RowOp {
	case RowOpInsert:
		if len(rows) >= MaxA2UITableRows {
			return fmt.Errorf("engine: record_list field %q reached max row limit (%d)", patch.Field, MaxA2UITableRows)
		}
		entry := make(map[string]any)
		if valMap, ok := patch.Value.(map[string]any); ok {
			entry = deepCloneMap(valMap)
		}
		entry["_row_id"] = rowID
		rows = append(rows, entry)
	case RowOpUpdate:
		idx := findRowByStableID(rows, rowID)
		if idx < 0 {
			return fmt.Errorf("engine: row_id %q not found in field %q", rowID, patch.Field)
		}
		if valMap, ok := patch.Value.(map[string]any); ok {
			for k, v := range valMap {
				if k == "_row_id" {
					continue
				}
				if v == nil {
					delete(rows[idx], k)
				} else {
					rows[idx][k] = deepCloneValue(v)
				}
			}
		}
	case RowOpDelete:
		idx := findRowByStableID(rows, rowID)
		if idx >= 0 {
			rows = append(rows[:idx], rows[idx+1:]...)
		}
	default:
		return fmt.Errorf("engine: unsupported row_op %q", patch.RowOp)
	}
	sec.Values[patch.Field] = mapSliceToAnySlice(rows)
	return nil
}

func findRowByStableID(rows []map[string]any, rowID string) int {
	for i, r := range rows {
		if formatOptionalStr(r["_row_id"]) == rowID || formatOptionalStr(r["id"]) == rowID {
			return i
		}
	}
	return -1
}
