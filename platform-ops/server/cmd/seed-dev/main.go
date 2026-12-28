package main

import (
	"context"
	"flag"
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/cfj1996/fde-studio/platform-ops/server/internal/crypto"
	"github.com/cfj1996/fde-studio/platform-ops/server/internal/store"
)

func main() {
	envFile := flag.String("env-file", "", "Path to .env file (default: <repo-root>/.env)")
	force := flag.Bool("force", false, "Overwrite existing dev seed records (scenes/models/providers)")
	updateKeys := flag.Bool("update-keys", false, "Re-encrypt provider_accounts API keys from current env vars")
	flag.Parse()

	cfg := loadSeedConfig(*envFile, *force, *updateKeys)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	// 1. Ensure fde_ops & fde_hub databases exist.
	for _, dsn := range []string{cfg.OpsDSN, cfg.HubDSN} {
		dbName, created, err := ensureDatabaseExists(ctx, dsn)
		if err != nil {
			fatalf("ensure database: %v", err)
		}
		if created {
			fmt.Printf("[DB]  Created database %s\n", dbName)
		}
	}

	// 2. Seed fde_ops
	cipher, err := crypto.NewEnvelopeCipherFromHex(cfg.MasterKeyHex)
	if err != nil {
		fatalf("invalid PLATFORM_MASTER_KEY_HEX: %v", err)
	}
	opsPool, err := store.OpenPool(ctx, cfg.OpsDSN)
	if err != nil {
		fatalf("open fde_ops: %v", err)
	}
	defer opsPool.Close()

	if err := store.ApplySchema(ctx, opsPool); err != nil {
		fatalf("apply fde_ops schema: %v", err)
	}
	opsStore := store.NewPostgresStore(opsPool)
	opsRep, err := seedOps(ctx, opsStore, cipher, cfg)
	if err != nil {
		fatalf("seed fde_ops: %v", err)
	}

	// 3. Seed fde_hub
	hubRep, err := seedHub(ctx, cfg.HubDSN, cfg)
	if err != nil {
		fatalf("seed fde_hub: %v", err)
	}

	printSummary(cfg, opsRep, hubRep)
}

func printSummary(cfg seedConfig, opsRep opsSeedReport, hubRep hubSeedReport) {
	fmt.Println("=== FDE Studio Dev Seed Completed ===")
	fmt.Printf("[Ops] admin_created=%v tenant_created=%v fx=%d providers_upserted=%d providers_skipped=%d models=%d scenes=%d\n",
		opsRep.AdminCreated, opsRep.TenantCreated, opsRep.FxRatesUpserted,
		opsRep.ProvidersUpserted, opsRep.ProvidersSkipped, opsRep.ModelsUpserted, opsRep.ScenesUpserted)
	fmt.Printf("[Hub] schema_applied=%v org_node_created=%v users_created=%d users_skipped=%d\n",
		hubRep.SchemaApplied, hubRep.OrgNodeCreated, hubRep.UsersCreated, hubRep.UsersSkipped)
	fmt.Println("")
	fmt.Println("Default Dev Accounts:")
	fmt.Printf("  - FDE Ops (/ops/):  user=%s  password=%s\n", cfg.VendorAdminUser, cfg.VendorAdminPass)
	fmt.Printf("  - FDE Hub (/hub/):  tenant=%s  admin=test1@qq.com  dev=fed-test1@qq.com  password=%s\n", devTenantID, cfg.DevUserPass)
	if len(opsRep.MissingAPIKeyHints) > 0 {
		fmt.Printf("\n[Hint] Set %s in .env and rerun with -update-keys to enable upstream LLM calls.\n",
			strings.Join(opsRep.MissingAPIKeyHints, ", "))
	}
}

func fatalf(format string, args ...any) {
	fmt.Fprintf(os.Stderr, "seed-dev: "+format+"\n", args...)
	os.Exit(1)
}
