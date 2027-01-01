package bizpack

import (
	"slices"
	"testing"
)

func TestDiffDetectsBreakingChanges(t *testing.T) {
	t.Run("identical pack has empty diff", func(t *testing.T) {
		p := mustLoadKpMall(t)
		if changes := Diff(p, p); len(changes) != 0 {
			t.Fatalf("expected empty diff for identical pack, got %+v", changes)
		}
	})

	t.Run("nil pack boundary cases", func(t *testing.T) {
		p := mustLoadKpMall(t)
		if changes := Diff(nil, nil); len(changes) != 0 {
			t.Fatalf("Diff(nil, nil) = %+v, want empty", changes)
		}

		added := Diff(nil, p)
		if len(added) == 0 {
			t.Fatal("Diff(nil, p) expected added changes, got empty")
		}
		assertDiffSorted(t, added)
		for _, ch := range added {
			if ch.Action != diffActionAdded || ch.Breaking {
				t.Fatalf("Diff(nil, p) expected non-breaking added, got %+v", ch)
			}
		}

		removed := Diff(p, nil)
		if len(removed) == 0 {
			t.Fatal("Diff(p, nil) expected removed changes, got empty")
		}
		assertDiffSorted(t, removed)
		chOp := requireDiffChange(t, removed, KindOperation, "mall.product.create_basic", diffActionRemoved)
		if !chOp.Breaking {
			t.Fatalf("Diff(p, nil) expected removed operation to be breaking: %+v", chOp)
		}
		chPack := requireDiffChange(t, removed, KindPack, p.Manifest.ID, diffActionRemoved)
		if !chPack.Breaking {
			t.Fatalf("Diff(p, nil) expected removed pack manifest to be breaking: %+v", chPack)
		}
	})

	t.Run("pack id and apiVersion changes are breaking", func(t *testing.T) {
		oldP := mustLoadKpMall(t)
		newP := mustLoadKpMall(t)
		newP.Manifest.ID = "kp-mall-v2"
		changes := Diff(oldP, newP)
		ch := requireDiffChange(t, changes, KindPack, "kp-mall-v2", diffActionModified)
		if !ch.Breaking {
			t.Fatalf("expected pack.id change to be breaking: %+v", ch)
		}

		oldP2 := mustLoadKpMall(t)
		newP2 := mustLoadKpMall(t)
		newP2.Manifest.APIVersion = "bizpack.fde.dev/v0.3"
		changes2 := Diff(oldP2, newP2)
		ch2 := requireDiffChange(t, changes2, KindPack, oldP2.Manifest.ID, diffActionModified)
		if !ch2.Breaking {
			t.Fatalf("expected apiVersion change to be breaking: %+v", ch2)
		}
	})

	t.Run("removed operation is breaking", func(t *testing.T) {
		oldP := mustLoadKpMall(t)
		newP := mustLoadKpMall(t)
		newP.Operations = slices.DeleteFunc(newP.Operations, func(op Operation) bool {
			return op.ID == "mall.product.set_tags"
		})

		changes := Diff(oldP, newP)
		ch := requireDiffChange(t, changes, KindOperation, "mall.product.set_tags", diffActionRemoved)
		if !ch.Breaking {
			t.Fatalf("expected removed operation to be breaking: %+v", ch)
		}
	})

	t.Run("breaking operation and request mutations", func(t *testing.T) {
		t.Run("add required input field", func(t *testing.T) {
			oldP := mustLoadKpMall(t)
			newP := mustLoadKpMall(t)
			for i := range newP.Operations {
				if newP.Operations[i].ID == "mall.product.create_basic" {
					newP.Operations[i].Input.Properties["sku_code"] = SchemaDef{Type: "string"}
					newP.Operations[i].Input.Required = append(newP.Operations[i].Input.Required, "sku_code")
				}
			}
			changes := Diff(oldP, newP)
			ch := requireDiffChange(t, changes, KindOperation, "mall.product.create_basic", diffActionModified)
			if !ch.Breaking {
				t.Fatalf("expected adding required input field to be breaking: %+v", ch)
			}
		})

		t.Run("modify permission_keys", func(t *testing.T) {
			oldP := mustLoadKpMall(t)
			newP := mustLoadKpMall(t)
			for i := range newP.Operations {
				if newP.Operations[i].ID == "mall.product.set_level_price" {
					newP.Operations[i].PermissionKeys.AllOf = []string{"price:admin"}
				}
			}
			changes := Diff(oldP, newP)
			ch := requireDiffChange(t, changes, KindOperation, "mall.product.set_level_price", diffActionModified)
			if !ch.Breaking {
				t.Fatalf("expected modifying permission_keys to be breaking: %+v", ch)
			}
		})

		t.Run("remove output_schema field", func(t *testing.T) {
			oldP := mustLoadKpMall(t)
			newP := mustLoadKpMall(t)
			for i := range newP.Operations {
				if newP.Operations[i].ID == "mall.product.create_basic" {
					delete(newP.Operations[i].OutputSchema.Properties, "price")
					newP.Operations[i].OutputSchema.Required = []string{"product_id"}
				}
			}
			changes := Diff(oldP, newP)
			ch := requireDiffChange(t, changes, KindOperation, "mall.product.create_basic", diffActionModified)
			if !ch.Breaking {
				t.Fatalf("expected removing output_schema field to be breaking: %+v", ch)
			}
		})

		t.Run("change request effect", func(t *testing.T) {
			oldP := mustLoadKpMall(t)
			newP := mustLoadKpMall(t)
			for i := range newP.Requests {
				if newP.Requests[i].ID == "mall.product.search" {
					newP.Requests[i].Effect = "write"
				}
			}
			changes := Diff(oldP, newP)
			ch := requireDiffChange(t, changes, KindRequest, "mall.product.search", diffActionModified)
			if !ch.Breaking {
				t.Fatalf("expected changing request.effect to be breaking: %+v", ch)
			}
		})
	})

	t.Run("shared types recursive breaking and non-breaking checks", func(t *testing.T) {
		t.Run("shared type enum value removed is breaking", func(t *testing.T) {
			oldP := mustLoadKpMall(t)
			newP := mustLoadKpMall(t)
			lvl := newP.Shared[0].Types["Level"]
			lvl.Enum = []any{"normal", "vip"} // removed "svip"
			newP.Shared[0].Types["Level"] = lvl

			changes := Diff(oldP, newP)
			ch := requireDiffChange(t, changes, KindShared, newP.Shared[0].ID, diffActionModified)
			if !ch.Breaking {
				t.Fatalf("expected removing enum value from Shared.Types[Level] to be breaking: %+v", ch)
			}
		})

		t.Run("shared type Money type or scale change is breaking", func(t *testing.T) {
			oldP := mustLoadKpMall(t)
			newP := mustLoadKpMall(t)
			money := newP.Shared[0].Types["Money"]
			money.Type = "string"
			newP.Shared[0].Types["Money"] = money

			changes := Diff(oldP, newP)
			ch := requireDiffChange(t, changes, KindShared, newP.Shared[0].ID, diffActionModified)
			if !ch.Breaking {
				t.Fatalf("expected changing Shared.Types[Money].type to be breaking: %+v", ch)
			}

			oldP2 := mustLoadKpMall(t)
			newP2 := mustLoadKpMall(t)
			money2 := newP2.Shared[0].Types["Money"]
			scale4 := 4
			money2.Scale = &scale4
			newP2.Shared[0].Types["Money"] = money2

			changes2 := Diff(oldP2, newP2)
			ch2 := requireDiffChange(t, changes2, KindShared, newP2.Shared[0].ID, diffActionModified)
			if !ch2.Breaking {
				t.Fatalf("expected changing Shared.Types[Money].scale to be breaking: %+v", ch2)
			}
		})

		t.Run("shared type x-labels only change is non-breaking", func(t *testing.T) {
			oldP := mustLoadKpMall(t)
			newP := mustLoadKpMall(t)
			lvl := newP.Shared[0].Types["Level"]
			lvl.XLabels["svip"] = "至尊黑卡价"
			newP.Shared[0].Types["Level"] = lvl

			changes := Diff(oldP, newP)
			ch := requireDiffChange(t, changes, KindShared, newP.Shared[0].ID, diffActionModified)
			if ch.Breaking {
				t.Fatalf("expected x-labels only change on Shared.Types[Level] to be non-breaking: %+v", ch)
			}
		})
	})

	t.Run("object fields recursive breaking and non-breaking checks", func(t *testing.T) {
		t.Run("object field enum removed is breaking", func(t *testing.T) {
			oldP := mustLoadKpMall(t)
			newP := mustLoadKpMall(t)
			prod := findObjectPtr(t, newP, "mall.product")
			st := prod.Fields["status"]
			st.Enum = []any{"on_sale", "off_sale"} // removed "draft"
			prod.Fields["status"] = st

			changes := Diff(oldP, newP)
			ch := requireDiffChange(t, changes, KindObject, "mall.product", diffActionModified)
			if !ch.Breaking {
				t.Fatalf("expected removing enum value from Object.Fields[status] to be breaking: %+v", ch)
			}
		})

		t.Run("object nested items property removed or retyped is breaking", func(t *testing.T) {
			oldP := mustLoadKpMall(t)
			newP := mustLoadKpMall(t)
			prod := findObjectPtr(t, newP, "mall.product")
			imgs := prod.Fields["images"]
			delete(imgs.Items.Properties, "sort")
			prod.Fields["images"] = imgs

			changes := Diff(oldP, newP)
			ch := requireDiffChange(t, changes, KindObject, "mall.product", diffActionModified)
			if !ch.Breaking {
				t.Fatalf("expected removing nested property images[].sort to be breaking: %+v", ch)
			}

			oldP2 := mustLoadKpMall(t)
			newP2 := mustLoadKpMall(t)
			prod2 := findObjectPtr(t, newP2, "mall.product")
			imgs2 := prod2.Fields["images"]
			sortField := imgs2.Items.Properties["sort"]
			sortField.Type = "string"
			imgs2.Items.Properties["sort"] = sortField
			prod2.Fields["images"] = imgs2

			changes2 := Diff(oldP2, newP2)
			ch2 := requireDiffChange(t, changes2, KindObject, "mall.product", diffActionModified)
			if !ch2.Breaking {
				t.Fatalf("expected retyping nested property images[].sort to be breaking: %+v", ch2)
			}
		})

		t.Run("object field x-labels only change is non-breaking", func(t *testing.T) {
			oldP := mustLoadKpMall(t)
			newP := mustLoadKpMall(t)
			prod := findObjectPtr(t, newP, "mall.product")
			st := prod.Fields["status"]
			st.XLabels["on_sale"] = "售卖中"
			prod.Fields["status"] = st

			changes := Diff(oldP, newP)
			ch := requireDiffChange(t, changes, KindObject, "mall.product", diffActionModified)
			if ch.Breaking {
				t.Fatalf("expected x-labels only change on Object.Fields[status] to be non-breaking: %+v", ch)
			}
		})
	})

	t.Run("non-breaking additions and UI copy changes", func(t *testing.T) {
		oldP := mustLoadKpMall(t)
		newP := mustLoadKpMall(t)

		newP.Operations = append(newP.Operations, Operation{
			APIVersion:     APIVersionV02,
			Kind:           KindOperation,
			ID:             "mall.product.archive",
			Object:         "mall.product",
			Role:           "action",
			Title:          "归档商品",
			PermissionKeys: PermissionKeySet{AllOf: []string{"product:archive"}},
			Confirm:        "required",
		})
		for i := range newP.Operations {
			if newP.Operations[i].ID == "mall.product.create_basic" {
				newP.Operations[i].Input.Properties["remark"] = SchemaDef{Type: "string", Title: "备注"}
			}
		}
		newP.UISections[0].Overrides.Fields["items"].Cell.DisabledReason = "规格未上架，暂不支持调整等级价"

		changes := Diff(oldP, newP)
		chAdd := requireDiffChange(t, changes, KindOperation, "mall.product.archive", diffActionAdded)
		if chAdd.Breaking {
			t.Fatalf("expected added operation to be non-breaking: %+v", chAdd)
		}
		chOpt := requireDiffChange(t, changes, KindOperation, "mall.product.create_basic", diffActionModified)
		if chOpt.Breaking {
			t.Fatalf("expected adding optional input field to be non-breaking: %+v", chOpt)
		}
		chUI := requireDiffChange(t, changes, KindUISection, newP.UISections[0].ID, diffActionModified)
		if chUI.Breaking {
			t.Fatalf("expected UI copy change to be non-breaking: %+v", chUI)
		}
		assertDiffSorted(t, changes)
	})

	t.Run("deterministic sorting by Kind ID Action", func(t *testing.T) {
		oldP := mustLoadKpMall(t)
		newP := mustLoadKpMall(t)

		newP.UISections[0].Title = "新标题"
		newP.Requests[0].Effect = "destructive"
		newP.Operations = append(newP.Operations, Operation{
			APIVersion: APIVersionV02,
			Kind:       KindOperation,
			ID:         "mall.product.aaa_first",
			Role:       "action",
			Title:      "First",
		})
		newP.Operations = slices.DeleteFunc(newP.Operations, func(op Operation) bool {
			return op.ID == "mall.product.set_tags"
		})

		changes := Diff(oldP, newP)
		if len(changes) < 4 {
			t.Fatalf("expected at least 4 diff changes, got %d: %+v", len(changes), changes)
		}
		assertDiffSorted(t, changes)
	})
}

func findObjectPtr(t *testing.T, p *Pack, id string) *Object {
	t.Helper()
	for i := range p.Objects {
		if p.Objects[i].ID == id {
			return &p.Objects[i]
		}
	}
	t.Fatalf("object %q not found", id)
	return nil
}

func requireDiffChange(t *testing.T, changes []DiffChange, kind, id, action string) DiffChange {
	t.Helper()
	for _, ch := range changes {
		if ch.Kind == kind && ch.ID == id && ch.Action == action {
			return ch
		}
	}
	t.Fatalf("expected diff change (%s, %s, %s), got: %+v", kind, id, action, changes)
	return DiffChange{}
}

func assertDiffSorted(t *testing.T, changes []DiffChange) {
	t.Helper()
	for i := 1; i < len(changes); i++ {
		prev, cur := changes[i-1], changes[i]
		less := prev.Kind < cur.Kind ||
			(prev.Kind == cur.Kind && prev.ID < cur.ID) ||
			(prev.Kind == cur.Kind && prev.ID == cur.ID && prev.Action <= cur.Action)
		if !less {
			t.Fatalf("diff changes not sorted at index %d: %+v before %+v", i, prev, cur)
		}
	}
}

func TestDiffOperationSafetyRegressions(t *testing.T) {
	findOp := func(t *testing.T, p *Pack, id string) *Operation {
		t.Helper()
		for i := range p.Operations {
			if p.Operations[i].ID == id {
				return &p.Operations[i]
			}
		}
		t.Fatalf("operation %q not found", id)
		return nil
	}

	t.Run("commit_mode_downgrade_rmw_to_direct_is_breaking", func(t *testing.T) {
		oldP, newP := mustLoadKpMall(t), mustLoadKpMall(t)
		op := findOp(t, newP, "mall.product.set_level_price")
		op.Commit.Mode = "direct"

		changes := Diff(oldP, newP)
		ch := requireDiffChange(t, changes, KindOperation, "mall.product.set_level_price", diffActionModified)
		if !ch.Breaking {
			t.Fatalf("expected commit.mode downgrade from read_modify_write to direct to be breaking: %+v", ch)
		}
	})

	t.Run("commit_removed_or_added_is_breaking", func(t *testing.T) {
		oldP, newP := mustLoadKpMall(t), mustLoadKpMall(t)
		findOp(t, newP, "mall.product.create_basic").Commit = nil
		ch := requireDiffChange(t, Diff(oldP, newP), KindOperation, "mall.product.create_basic", diffActionModified)
		if !ch.Breaking {
			t.Fatalf("expected removing commit to be breaking: %+v", ch)
		}

		oldP2, newP2 := mustLoadKpMall(t), mustLoadKpMall(t)
		findOp(t, oldP2, "mall.product.create_basic").Commit = nil
		ch2 := requireDiffChange(t, Diff(oldP2, newP2), KindOperation, "mall.product.create_basic", diffActionModified)
		if !ch2.Breaking {
			t.Fatalf("expected adding commit to non-commit operation to be breaking: %+v", ch2)
		}
	})

	t.Run("commit_call_change_is_breaking", func(t *testing.T) {
		oldP, newP := mustLoadKpMall(t), mustLoadKpMall(t)
		findOp(t, newP, "mall.product.create_basic").Commit.Call = "mall.product.save_v2"

		ch := requireDiffChange(t, Diff(oldP, newP), KindOperation, "mall.product.create_basic", diffActionModified)
		if !ch.Breaking {
			t.Fatalf("expected commit.call change to be breaking: %+v", ch)
		}
	})

	t.Run("removed_rule_is_breaking", func(t *testing.T) {
		oldP, newP := mustLoadKpMall(t), mustLoadKpMall(t)
		op := findOp(t, newP, "mall.product.set_level_price")
		op.Rules = slices.DeleteFunc(op.Rules, func(r RuleDef) bool { return r.ID == "r_svip_le_vip" })

		ch := requireDiffChange(t, Diff(oldP, newP), KindOperation, "mall.product.set_level_price", diffActionModified)
		if !ch.Breaking {
			t.Fatalf("expected removing rule r_svip_le_vip to be breaking: %+v", ch)
		}
	})

	t.Run("removed_readback_is_breaking", func(t *testing.T) {
		oldP, newP := mustLoadKpMall(t), mustLoadKpMall(t)
		findOp(t, newP, "mall.product.set_level_price").Readback = nil

		ch := requireDiffChange(t, Diff(oldP, newP), KindOperation, "mall.product.set_level_price", diffActionModified)
		if !ch.Breaking {
			t.Fatalf("expected removing readback to be breaking: %+v", ch)
		}
	})

	t.Run("removed_optimistic_lock_is_breaking", func(t *testing.T) {
		oldP, newP := mustLoadKpMall(t), mustLoadKpMall(t)
		findOp(t, newP, "mall.product.set_level_price").Commit.OptimisticLock = nil

		ch := requireDiffChange(t, Diff(oldP, newP), KindOperation, "mall.product.set_level_price", diffActionModified)
		if !ch.Breaking {
			t.Fatalf("expected removing commit.optimistic_lock to be breaking: %+v", ch)
		}
	})

	t.Run("safety_hardening_remains_non_breaking", func(t *testing.T) {
		oldP, newP := mustLoadKpMall(t), mustLoadKpMall(t)
		op := findOp(t, newP, "mall.product.create_basic")
		op.Commit.Mode = "read_modify_write"
		op.Commit.OptimisticLock = &OptimisticLock{Field: "version"}
		op.Rules = append(op.Rules, RuleDef{ID: "r_extra_guard", Expr: "true", Message: "extra"})

		ch := requireDiffChange(t, Diff(oldP, newP), KindOperation, "mall.product.create_basic", diffActionModified)
		if ch.Breaking {
			t.Fatalf("expected upgrading to read_modify_write + adding optimistic_lock + adding rule to be non-breaking: %+v", ch)
		}
	})
}

func TestDiffHighRiskSemanticClassification(t *testing.T) {
	findOp := func(t *testing.T, p *Pack, id string) *Operation {
		t.Helper()
		for i := range p.Operations {
			if p.Operations[i].ID == id {
				return &p.Operations[i]
			}
		}
		t.Fatalf("operation %q not found", id)
		return nil
	}

	t.Run("new write or commit operation is high risk while new read op is low risk", func(t *testing.T) {
		oldP, newP := mustLoadKpMall(t), mustLoadKpMall(t)
		newP.Operations = append(newP.Operations,
			Operation{
				APIVersion: APIVersionV02,
				Kind:       KindOperation,
				ID:         "mall.product.bulk_delete",
				Role:       "delete",
				Title:      "Bulk Delete",
				Confirm:    "required",
				Commit:     &CommitSpec{Mode: "direct", Call: "mall.product.save"},
			},
			Operation{
				APIVersion: APIVersionV02,
				Kind:       KindOperation,
				ID:         "mall.product.quick_read",
				Role:       "get",
				Title:      "Quick Read",
			},
		)
		rep := DiffWithReport(oldP, newP)
		chWrite := requireDiffChange(t, rep.Changes, KindOperation, "mall.product.bulk_delete", diffActionAdded)
		if chWrite.RiskLevel != RiskLevelHigh || chWrite.Breaking {
			t.Fatalf("expected new write op high-risk non-breaking, got %+v", chWrite)
		}
		chRead := requireDiffChange(t, rep.Changes, KindOperation, "mall.product.quick_read", diffActionAdded)
		if chRead.RiskLevel != RiskLevelLow || chRead.Breaking {
			t.Fatalf("expected new read op low-risk non-breaking, got %+v", chRead)
		}
		if rep.HighestRisk != RiskLevelHigh || rep.HighRiskCount != 1 {
			t.Fatalf("unexpected DiffReport: %+v", rep)
		}
	})

	t.Run("permission_keys relaxation (removing key or switching ALL to ANY) is high risk", func(t *testing.T) {
		oldP, newP := mustLoadKpMall(t), mustLoadKpMall(t)
		op := findOp(t, newP, "mall.product.set_level_price")
		origKeys := append([]string(nil), op.PermissionKeys.AllOf...)
		if len(origKeys) == 0 {
			origKeys = []string{"price:set"}
			findOp(t, oldP, "mall.product.set_level_price").PermissionKeys.AllOf = origKeys
		}
		op.PermissionKeys.AllOf = nil
		op.PermissionKeys.AnyOf = origKeys

		rep := DiffWithReport(oldP, newP)
		ch := requireDiffChange(t, rep.Changes, KindOperation, "mall.product.set_level_price", diffActionModified)
		if ch.RiskLevel != RiskLevelHigh || !ch.Breaking {
			t.Fatalf("expected all_of -> any_of relaxation to be breaking+high-risk, got %+v", ch)
		}
		if rep.HighestRisk != RiskLevelHigh || rep.HighRiskCount == 0 {
			t.Fatalf("expected high-risk report, got %+v", rep)
		}
	})

	t.Run("guardrail rule expr modification is high risk", func(t *testing.T) {
		oldP, newP := mustLoadKpMall(t), mustLoadKpMall(t)
		op := findOp(t, newP, "mall.product.set_level_price")
		if len(op.Rules) == 0 {
			t.Fatal("expected kp-mall set_level_price to have rules")
		}
		op.Rules[0].Expr = "true"

		rep := DiffWithReport(oldP, newP)
		ch := requireDiffChange(t, rep.Changes, KindOperation, "mall.product.set_level_price", diffActionModified)
		if ch.RiskLevel != RiskLevelHigh {
			t.Fatalf("expected rule expr change to be high-risk, got %+v", ch)
		}
		if rep.HighestRisk != RiskLevelHigh || rep.HighRiskCount != 1 {
			t.Fatalf("unexpected DiffReport for rule expr change: %+v", rep)
		}
	})

	t.Run("UI-only change stays low risk", func(t *testing.T) {
		oldP, newP := mustLoadKpMall(t), mustLoadKpMall(t)
		newP.UISections[0].Title = "Updated Title"
		rep := DiffWithReport(oldP, newP)
		if rep.HighestRisk != RiskLevelLow || rep.HighRiskCount != 0 || rep.BreakingCount != 0 {
			t.Fatalf("expected UI-only change to be low risk, got %+v", rep)
		}
	})
}


