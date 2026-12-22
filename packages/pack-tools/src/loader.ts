import { existsSync, readdirSync, readFileSync, statSync } from "node:fs";
import { join, relative } from "node:path";
import { parse as parseYaml } from "yaml";

export interface LoadedModuleFile {
  relDir: string;
  absDir: string;
  rawMeta: unknown;
  contractYaml: string | null;
  parsedContract: Record<string, unknown> | null;
  hasGuide: boolean;
  rawUiSpec: unknown | null;
  evalFiles: Array<{ filename: string; raw: unknown }>;
}

export interface LoadedPack {
  packDir: string;
  rawManifest: unknown;
  modules: LoadedModuleFile[];
}

function findModuleDirs(dir: string, acc: string[] = []): string[] {
  if (!existsSync(dir)) return acc;
  for (const entry of readdirSync(dir).sort()) {
    const full = join(dir, entry);
    const stat = statSync(full);
    if (stat.isDirectory()) {
      if (existsSync(join(full, "module.json"))) {
        acc.push(full);
      } else {
        findModuleDirs(full, acc);
      }
    }
  }
  return acc;
}

export function loadPack(packDir: string): LoadedPack {
  const manifestPath = join(packDir, "manifest.json");
  if (!existsSync(manifestPath)) {
    throw new Error(`Missing manifest.json in ${packDir}`);
  }
  const rawManifest = JSON.parse(readFileSync(manifestPath, "utf8"));
  const modulesRoot = join(packDir, "modules");
  const modDirs = findModuleDirs(modulesRoot);

  const modules: LoadedModuleFile[] = modDirs.map((absDir) => {
    const relDir = relative(packDir, absDir).replaceAll("\\", "/");
    const rawMeta = JSON.parse(readFileSync(join(absDir, "module.json"), "utf8"));

    const contractPath = join(absDir, "contract.yaml");
    const contractYaml = existsSync(contractPath) ? readFileSync(contractPath, "utf8") : null;
    const parsedContract = contractYaml
      ? ((parseYaml(contractYaml) as Record<string, unknown> | null) ?? null)
      : null;

    const hasGuide = existsSync(join(absDir, "guide.md"));

    const uiSpecPath = join(absDir, "ui-spec.json");
    const rawUiSpec = existsSync(uiSpecPath)
      ? JSON.parse(readFileSync(uiSpecPath, "utf8"))
      : null;

    const evalsDir = join(absDir, "evals");
    const evalFiles: Array<{ filename: string; raw: unknown }> = [];
    if (existsSync(evalsDir) && statSync(evalsDir).isDirectory()) {
      for (const fname of readdirSync(evalsDir).sort()) {
        if (fname.endsWith(".json")) {
          evalFiles.push({
            filename: fname,
            raw: JSON.parse(readFileSync(join(evalsDir, fname), "utf8")),
          });
        } else if (fname.endsWith(".yaml") || fname.endsWith(".yml")) {
          evalFiles.push({
            filename: fname,
            raw: parseYaml(readFileSync(join(evalsDir, fname), "utf8")),
          });
        }
      }
    }

    return {
      relDir,
      absDir,
      rawMeta,
      contractYaml,
      parsedContract,
      hasGuide,
      rawUiSpec,
      evalFiles,
    };
  });

  return { packDir, rawManifest, modules };
}
