import { resolve } from "node:path";
import { describe, expect, it } from "vitest";
import { ModuleMetaSchema, PackManifestSchema } from "@fde/protocol";
import { lintPack, loadPack } from "../src/index.js";

const REPO_ROOT = resolve(import.meta.dirname, "..", "..", "..");
const MALL_PACK_DIR = resolve(REPO_ROOT, "packs", "mall-agent-pack");
const WMS_PACK_DIR = resolve(REPO_ROOT, "packs", "wms-agent-pack");

describe("multi-pack isolation and validation", () => {
  it("loads and lints both mall-agent-pack and wms-agent-pack with zero errors", () => {
    const mallReport = lintPack(MALL_PACK_DIR);
    expect(mallReport.errors).toEqual([]);

    const wmsReport = lintPack(WMS_PACK_DIR);
    expect(wmsReport.errors).toEqual([]);
    expect(wmsReport.warnings).toEqual([]);

    const mallPack = loadPack(MALL_PACK_DIR);
    const wmsPack = loadPack(WMS_PACK_DIR);

    const mallManifest = PackManifestSchema.parse(mallPack.rawManifest);
    const wmsManifest = PackManifestSchema.parse(wmsPack.rawManifest);

    expect(mallManifest.system_id).toBe("mall");
    expect(wmsManifest.system_id).toBe("wms");
    expect(mallManifest.pack_name).toBe("mall-agent-pack");
    expect(wmsManifest.pack_name).toBe("wms-agent-pack");
    expect(mallPack.modules.length).toBeGreaterThanOrEqual(5);
    expect(wmsPack.modules).toHaveLength(3);
  });

  it("ensures zero module_id and keyword overlap between mall and wms packs", () => {
    const mallPack = loadPack(MALL_PACK_DIR);
    const wmsPack = loadPack(WMS_PACK_DIR);

    const mallMetas = mallPack.modules.map((m) => ModuleMetaSchema.parse(m.rawMeta));
    const wmsMetas = wmsPack.modules.map((m) => ModuleMetaSchema.parse(m.rawMeta));

    const mallIds = new Set(mallMetas.map((m) => m.module_id));
    const wmsIds = new Set(wmsMetas.map((m) => m.module_id));

    for (const id of wmsIds) {
      expect(id.startsWith("wms.")).toBe(true);
      expect(mallIds.has(id)).toBe(false);
    }
    for (const id of mallIds) {
      expect(id.startsWith("mall.")).toBe(true);
      expect(wmsIds.has(id)).toBe(false);
    }

    const mallKeywords = new Set(
      mallMetas.flatMap((m) => m.keywords.map((kw) => kw.trim().toLowerCase())),
    );
    const wmsKeywords = new Set(
      wmsMetas.flatMap((m) => m.keywords.map((kw) => kw.trim().toLowerCase())),
    );

    const overlappingKeywords = [...wmsKeywords].filter((kw) => mallKeywords.has(kw));
    expect(overlappingKeywords).toEqual([]);
  });
});
