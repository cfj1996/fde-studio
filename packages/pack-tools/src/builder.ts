import { createHash } from "node:crypto";
import { mkdirSync, readdirSync, readFileSync, statSync, writeFileSync } from "node:fs";
import { join, relative } from "node:path";
import {
  computeContractDigest,
  ModuleMetaSchema,
  PackManifestSchema,
  type ModuleMeta,
} from "@fde/protocol";
import { loadPack } from "./loader.js";

export interface PackIndexEntry extends ModuleMeta {
  path: string;
  contract_digest: string;
  has_guide: boolean;
  has_ui_spec: boolean;
  has_contract: boolean;
  eval_file_count: number;
}

export interface PackIndex {
  pack_name: string;
  system_id: string;
  version: string;
  module_count: number;
  modules: PackIndexEntry[];
}

function sha256File(filePath: string): string {
  return createHash("sha256").update(readFileSync(filePath)).digest("hex");
}

function walkFiles(dir: string, acc: string[] = []): string[] {
  for (const entry of readdirSync(dir).sort()) {
    const full = join(dir, entry);
    if (statSync(full).isDirectory()) {
      walkFiles(full, acc);
    } else {
      acc.push(full);
    }
  }
  return acc;
}

export function buildPackIndex(packDir: string): {
  index: PackIndex;
  checksums: Record<string, string>;
} {
  const loaded = loadPack(packDir);
  const manifest = PackManifestSchema.parse(loaded.rawManifest);

  const checksums: Record<string, string> = {
    "manifest.json": sha256File(join(packDir, "manifest.json")),
  };

  const modules: PackIndexEntry[] = loaded.modules.map((modFile) => {
    const meta = ModuleMetaSchema.parse(modFile.rawMeta);
    const contractDigest = modFile.contractYaml
      ? computeContractDigest(modFile.contractYaml)
      : "sha256:0000000000000000";

    for (const filePath of walkFiles(modFile.absDir)) {
      const rel = relative(packDir, filePath).replaceAll("\\", "/");
      checksums[rel] = sha256File(filePath);
    }

    return {
      ...meta,
      path: modFile.relDir,
      contract_digest: contractDigest,
      has_guide: modFile.hasGuide,
      has_ui_spec: modFile.rawUiSpec !== null,
      has_contract: modFile.contractYaml !== null,
      eval_file_count: modFile.evalFiles.length,
    };
  });

  const index: PackIndex = {
    pack_name: manifest.pack_name,
    system_id: manifest.system_id,
    version: manifest.version,
    module_count: modules.length,
    modules,
  };

  const registryDir = join(packDir, "registry");
  mkdirSync(registryDir, { recursive: true });
  writeFileSync(
    join(registryDir, "modules.index.json"),
    `${JSON.stringify(index, null, 2)}\n`,
    "utf8",
  );
  writeFileSync(
    join(registryDir, "checksums.json"),
    `${JSON.stringify(checksums, null, 2)}\n`,
    "utf8",
  );

  return { index, checksums };
}
