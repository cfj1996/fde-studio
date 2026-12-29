package mcp

import (
	"context"
	"testing"

	"github.com/cfj1996/fde-studio/hub/internal/approval"
	"github.com/cfj1996/fde-studio/hub/internal/auth"
	"github.com/cfj1996/fde-studio/hub/internal/pack"
	"github.com/cfj1996/fde-studio/hub/internal/storage"
)

func TestDiscoverCAPv1Tools_AnnotationsAndHubChangeGet(t *testing.T) {
	reg := NewTenantPackRegistry()
	scope, _ := storage.NewTenantEnvScope("t_acme", "prod")
	reg.Register(scope, RegisteredCAPCapability{
		CapabilityID:  "wms.inventory.adjust",
		Description:   "暂存库存调账计划",
		SystemID:      "wms-api",
		ObjectID:      "wms.inventory",
		Domain:        "inventory",
		ApprovalPhase: "prepare",
		ExecutionMode: pack.ExecutionModeDeclarative,
		EvidenceTier:  pack.EvidenceTierRuntimeValidated,
		PackDigest:    "sha256:p1",
	})
	reg.Register(scope, RegisteredCAPCapability{
		CapabilityID:  "wms.inventory.adjust.apply",
		Description:   "不可向对话暴露的 apply 工具",
		SystemID:      "wms-api",
		ObjectID:      "wms.inventory",
		Domain:        "inventory",
		ApprovalPhase: "apply",
		ExecutionMode: pack.ExecutionModeDeclarative,
		EvidenceTier:  pack.EvidenceTierRuntimeValidated,
		PackDigest:    "sha256:p1",
	})

	p := &auth.Principal{Sub: "u1", TenantID: "t_acme", Env: "prod", PolicyEpoch: 1}
	tools, err := DiscoverCAPv1Tools(p, reg, "wms.inventory")
	if err != nil {
		t.Fatalf("discover failed: %v", err)
	}
	if len(tools) != 2 {
		t.Fatalf("expected stage tool + hub.change.get (apply hidden), got %d: %+v", len(tools), tools)
	}
	if tools[0].Name != "wms.inventory.adjust.stage" {
		t.Fatalf("unexpected tool name: %s", tools[0].Name)
	}
	xfde, ok := tools[0].Annotations["x-fde"].(map[string]any)
	if !ok || xfde["protocol"] != "fde.cap.v1" || xfde["approval_phase"] != "prepare" || xfde["object_id"] != "wms.inventory" {
		t.Fatalf("unexpected x-fde annotations: %+v", tools[0].Annotations)
	}

	// Verify read-only hub.change.get returns identical canonical review.digest
	store := approval.NewMemoryTenantApprovalStore()
	svc, err := approval.NewCAPv1Service(store, nil, nil, nil)
	if err != nil {
		t.Fatalf("new cap svc: %v", err)
	}
	staged, err := svc.StagePlan(context.Background(), p, &approval.CAPv1Plan{
		ChangeID:     "chg_9f2a4c10",
		Kind:         "wms.inventory.adjust",
		SnapshotHash: "sha256:s1",
		ApprovalURL:  "https://hub.example/h5/approve/chg_9f2a4c10",
	})
	if err != nil {
		t.Fatalf("stage: %v", err)
	}
	fetched, err := HandleHubChangeGet(context.Background(), p, svc, "chg_9f2a4c10")
	if err != nil {
		t.Fatalf("hub.change.get failed: %v", err)
	}
	if fetched.Review.Digest != staged.Review.Digest || fetched.Review.Digest == "" {
		t.Fatalf("review.digest mismatch: fetched=%q staged=%q", fetched.Review.Digest, staged.Review.Digest)
	}
}
