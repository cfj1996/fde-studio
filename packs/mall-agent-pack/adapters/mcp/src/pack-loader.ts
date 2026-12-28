import { existsSync, readFileSync } from "node:fs";
import path from "node:path";
import { fileURLToPath } from "node:url";
import type { LoadedModule, PackIndex, UiSpec } from "./types.ts";

export interface LoadedPack {
  packDir: string;
  index: PackIndex;
  systemRules: string;
  modules: Map<string, LoadedModule>;
}

export function resolveDefaultPackDir(): string {
  const here = path.dirname(fileURLToPath(import.meta.url));
  return path.resolve(here, "../../..");
}

export function loadMallPack(packDir: string = resolveDefaultPackDir()): LoadedPack {
  const indexPath = path.join(packDir, "registry", "modules.index.json");
  if (!existsSync(indexPath)) {
    throw new Error(`Missing pack index at ${indexPath}. Run scripts/build_index.py first.`);
  }
  const index = JSON.parse(readFileSync(indexPath, "utf8")) as PackIndex;
  const rulesPath = path.join(packDir, "SYSTEM_RULES.md");
  const systemRules = existsSync(rulesPath) ? readFileSync(rulesPath, "utf8") : "";

  const modules = new Map<string, LoadedModule>();
  for (const meta of index.modules) {
    const modDir = path.join(packDir, meta.path);
    const guidePath = path.join(modDir, "guide.md");
    const uiSpecPath = path.join(modDir, "ui-spec.json");
    const contractJsonPath = path.join(modDir, "contract.json");
    const contractYamlPath = path.join(modDir, "contract.yaml");

    const guide = existsSync(guidePath) ? readFileSync(guidePath, "utf8") : "";
    const ui_spec = existsSync(uiSpecPath)
      ? (JSON.parse(readFileSync(uiSpecPath, "utf8")) as UiSpec)
      : null;

    let contract_raw: string | null = null;
    if (existsSync(contractYamlPath)) {
      contract_raw = readFileSync(contractYamlPath, "utf8");
    } else if (existsSync(contractJsonPath)) {
      contract_raw = readFileSync(contractJsonPath, "utf8");
    }

    modules.set(meta.module_id, {
      meta,
      guide,
      ui_spec,
      contract_raw,
    });
  }

  return { packDir, index, systemRules, modules };
}
