import {
  EvalSuiteSchema,
  ModuleMetaSchema,
  PackManifestSchema,
  UiSpecSchema,
  type ModuleMeta,
  type UiSpec,
} from "@fde/protocol";
import { loadPack, type LoadedModuleFile } from "./loader.js";

export interface LintIssue {
  code: string;
  severity: "error" | "warning";
  moduleId?: string;
  message: string;
}

export interface LintReport {
  errors: LintIssue[];
  warnings: LintIssue[];
}

function extractOpenApiResponseProps(contract: Record<string, unknown> | null): Set<string> {
  const props = new Set<string>();
  if (!contract) return props;

  const paths = contract.paths as Record<string, Record<string, unknown>> | undefined;
  if (paths && typeof paths === "object") {
    for (const pathItem of Object.values(paths)) {
      if (!pathItem || typeof pathItem !== "object") continue;
      for (const op of Object.values(pathItem)) {
        if (!op || typeof op !== "object") continue;
        const responses = (op as Record<string, unknown>).responses as
          | Record<string, unknown>
          | undefined;
        const ok = responses?.["200"] as Record<string, unknown> | undefined;
        const content = ok?.content as Record<string, unknown> | undefined;
        const json = content?.["application/json"] as Record<string, unknown> | undefined;
        const schema = json?.schema as Record<string, unknown> | undefined;
        const schemaProps = schema?.properties as Record<string, unknown> | undefined;
        if (schemaProps && typeof schemaProps === "object") {
          for (const key of Object.keys(schemaProps)) {
            props.add(key);
          }
        }
      }
    }
  }
  return props;
}

function extractReadbackProps(
  contract: Record<string, unknown> | null,
  loadedById: Map<string, { meta: ModuleMeta; file: LoadedModuleFile }>,
): Set<string> {
  const props = new Set<string>();
  if (!contract) return props;

  const xFde = contract["x-fde"] as Record<string, unknown> | undefined;
  const readback = xFde?.readback as Record<string, unknown> | undefined;
  const responseSchema = readback?.response_schema as Record<string, unknown> | undefined;
  const schemaProps = responseSchema?.properties as Record<string, unknown> | undefined;
  if (schemaProps && typeof schemaProps === "object") {
    for (const key of Object.keys(schemaProps)) {
      props.add(key);
    }
  }

  const readbackModule = xFde?.readback_module;
  if (typeof readbackModule === "string") {
    const target = loadedById.get(readbackModule);
    if (target) {
      for (const prop of extractOpenApiResponseProps(target.file.parsedContract)) {
        props.add(prop);
      }
    }
  }

  return props;
}

function detectUpstreamCycles(
  loadedById: Map<string, { meta: ModuleMeta; file: LoadedModuleFile }>,
): string[][] {
  const state = new Map<string, "visiting" | "visited">();
  const cycles: string[][] = [];

  const dfs = (id: string, stack: string[]) => {
    state.set(id, "visiting");
    const entry = loadedById.get(id);
    if (entry) {
      for (const up of entry.meta.upstream) {
        if (!loadedById.has(up)) continue;
        const st = state.get(up);
        if (st === "visiting") {
          const idx = stack.indexOf(up);
          cycles.push([...stack.slice(idx), up]);
        } else if (!st) {
          dfs(up, [...stack, up]);
        }
      }
    }
    state.set(id, "visited");
  };

  for (const id of loadedById.keys()) {
    if (!state.has(id)) {
      dfs(id, [id]);
    }
  }
  return cycles;
}

export function lintPack(packDir: string): LintReport {
  const errors: LintIssue[] = [];
  const warnings: LintIssue[] = [];

  let loaded;
  try {
    loaded = loadPack(packDir);
  } catch (err) {
    errors.push({
      code: "PACK_LOAD_ERROR",
      severity: "error",
      message: err instanceof Error ? err.message : String(err),
    });
    return { errors, warnings };
  }

  const manifestParsed = PackManifestSchema.safeParse(loaded.rawManifest);
  if (!manifestParsed.success) {
    errors.push({
      code: "INVALID_MANIFEST",
      severity: "error",
      message: manifestParsed.error.issues.map((i) => `${i.path.join(".")}: ${i.message}`).join("; "),
    });
    return { errors, warnings };
  }
  const systemId = manifestParsed.data.system_id;

  const loadedById = new Map<string, { meta: ModuleMeta; file: LoadedModuleFile; uiSpec?: UiSpec }>();
  const keywordOwners = new Map<string, string[]>();

  for (const modFile of loaded.modules) {
    const parsed = ModuleMetaSchema.safeParse(modFile.rawMeta);
    if (!parsed.success) {
      errors.push({
        code: "INVALID_MODULE_META",
        severity: "error",
        message: `${modFile.relDir}: ${parsed.error.issues.map((i) => `${i.path.join(".")}: ${i.message}`).join("; ")}`,
      });
      continue;
    }

    const meta = parsed.data;
    const moduleId = meta.module_id;

    if (loadedById.has(moduleId)) {
      errors.push({
        code: "DUPLICATE_MODULE_ID",
        severity: "error",
        moduleId,
        message: `Duplicate module_id '${moduleId}' in ${modFile.relDir}`,
      });
      continue;
    }

    if (!moduleId.startsWith(`${systemId}.`)) {
      errors.push({
        code: "SYSTEM_PREFIX_MISMATCH",
        severity: "error",
        moduleId,
        message: `module_id '${moduleId}' must start with '${systemId}.'`,
      });
    }

    if (!modFile.contractYaml) {
      errors.push({
        code: "MISSING_CONTRACT",
        severity: "error",
        moduleId,
        message: `Missing contract.yaml for ${moduleId}`,
      });
    }

    if (!modFile.hasGuide) {
      errors.push({
        code: "MISSING_GUIDE",
        severity: "error",
        moduleId,
        message: `Missing guide.md for ${moduleId}`,
      });
    }

    if (modFile.evalFiles.length === 0) {
      errors.push({
        code: "MISSING_EVALS",
        severity: "error",
        moduleId,
        message: `Missing evals/ test cases for ${moduleId}`,
      });
    } else {
      for (const ef of modFile.evalFiles) {
        const evalRes = EvalSuiteSchema.safeParse(ef.raw);
        if (!evalRes.success) {
          errors.push({
            code: "INVALID_EVAL_SUITE",
            severity: "error",
            moduleId,
            message: `${ef.filename}: ${evalRes.error.issues.map((i) => `${i.path.join(".")}: ${i.message}`).join("; ")}`,
          });
        } else if (evalRes.data.module_id !== moduleId) {
          errors.push({
            code: "EVAL_MODULE_MISMATCH",
            severity: "error",
            moduleId,
            message: `${ef.filename} declares module_id '${evalRes.data.module_id}', expected '${moduleId}'`,
          });
        }
      }
    }

    let uiSpec: UiSpec | undefined;
    if (modFile.rawUiSpec !== null) {
      const uiRes = UiSpecSchema.safeParse(modFile.rawUiSpec);
      if (!uiRes.success) {
        errors.push({
          code: "INVALID_UI_SPEC",
          severity: "error",
          moduleId,
          message: uiRes.error.issues.map((i) => `${i.path.join(".")}: ${i.message}`).join("; "),
        });
      } else if (uiRes.data.module_id !== moduleId) {
        errors.push({
          code: "UI_SPEC_MODULE_MISMATCH",
          severity: "error",
          moduleId,
          message: `ui-spec.json module_id '${uiRes.data.module_id}' does not match '${moduleId}'`,
        });
      } else {
        uiSpec = uiRes.data;
      }
    } else if (meta.kind === "mutation") {
      errors.push({
        code: "MISSING_UI_SPEC",
        severity: "error",
        moduleId,
        message: `Mutation module '${moduleId}' requires ui-spec.json`,
      });
    }

    if (meta.kind === "mutation" && !meta.idempotent && meta.risk_level === "funds") {
      if (meta.status === "published" && !meta.business_signoff) {
        errors.push({
          code: "SIGN_OFF_REQUIRED",
          severity: "error",
          moduleId,
          message: `Non-idempotent funds mutation '${moduleId}' cannot be published without business_signoff`,
        });
      } else if (!meta.business_signoff) {
        warnings.push({
          code: "SIGN_OFF_REQUIRED",
          severity: "warning",
          moduleId,
          message: `Non-idempotent funds mutation '${moduleId}' requires business owner sign-off before publishing`,
        });
      }
    }

    for (const kw of meta.keywords) {
      const key = kw.trim().toLowerCase();
      const owners = keywordOwners.get(key) ?? [];
      owners.push(moduleId);
      keywordOwners.set(key, owners);
    }

    loadedById.set(moduleId, { meta, file: modFile, uiSpec });
  }

  // Referential integrity for intra-pack upstream/downstream & x-fde.readback_module
  for (const [moduleId, { meta, file }] of loadedById) {
    for (const refType of ["upstream", "downstream"] as const) {
      for (const target of meta[refType]) {
        if (target.startsWith(`${systemId}.`) && !loadedById.has(target)) {
          errors.push({
            code: "BROKEN_REFERENCE",
            severity: "error",
            moduleId,
            message: `Broken ${refType} reference '${target}' in ${moduleId}`,
          });
        }
      }
    }
    const xFde = file.parsedContract?.["x-fde"] as Record<string, unknown> | undefined;
    const readbackModule = xFde?.readback_module;
    if (
      typeof readbackModule === "string" &&
      readbackModule.startsWith(`${systemId}.`) &&
      !loadedById.has(readbackModule)
    ) {
      errors.push({
        code: "BROKEN_REFERENCE",
        severity: "error",
        moduleId,
        message: `Broken x-fde.readback_module reference '${readbackModule}' in ${moduleId}`,
      });
    }
  }

  // Cycle detection on upstream dependencies
  for (const cycle of detectUpstreamCycles(loadedById)) {
    errors.push({
      code: "UPSTREAM_CYCLE",
      severity: "error",
      moduleId: cycle[0],
      message: `Circular upstream dependency detected: ${cycle.join(" -> ")}`,
    });
  }

  // Keyword collisions
  for (const [kw, owners] of keywordOwners) {
    if (owners.length > 1) {
      errors.push({
        code: "KEYWORD_COLLISION",
        severity: "error",
        message: `Keyword collision '${kw}' across modules: ${owners.join(", ")}`,
      });
    }
  }

  // Static validation of ui-spec data bindings against upstream & readback contracts
  for (const [moduleId, { meta, file, uiSpec }] of loadedById) {
    if (!uiSpec) continue;

    // Build lookup of upstream action slug (normalized hyphen->underscore) -> matching modules & response properties
    const upstreamMatchesBySlug = new Map<string, Array<{ upId: string; props: Set<string> }>>();
    for (const upId of meta.upstream) {
      const upEntry = loadedById.get(upId);
      if (!upEntry) continue;
      const actionSlug = upId.split(".")[2].replaceAll("-", "_");
      const list = upstreamMatchesBySlug.get(actionSlug) ?? [];
      list.push({ upId, props: extractOpenApiResponseProps(upEntry.file.parsedContract) });
      upstreamMatchesBySlug.set(actionSlug, list);
    }

    const inputFields = uiSpec.views.input_form?.fields ?? [];
    for (const field of inputFields) {
      for (const binding of [field.max_from, field.options_from]) {
        if (!binding) continue;
        const parts = binding.split(".");
        if (parts.length !== 3 || parts[0] !== "upstream") {
          errors.push({
            code: "DANGLING_UI_BINDING",
            severity: "error",
            moduleId,
            message: `Field '${field.id}' has invalid upstream binding '${binding}' (expected upstream.<action_slug>.<field>)`,
          });
          continue;
        }
        const [, slug, propName] = parts;
        const matches = upstreamMatchesBySlug.get(slug);
        if (!matches || matches.length === 0) {
          errors.push({
            code: "DANGLING_UI_BINDING",
            severity: "error",
            moduleId,
            message: `Field '${field.id}' binding '${binding}' not found in declared upstream contracts`,
          });
        } else if (matches.length > 1) {
          errors.push({
            code: "AMBIGUOUS_UI_BINDING",
            severity: "error",
            moduleId,
            message: `Field '${field.id}' binding '${binding}' matches multiple upstreams: ${matches.map((m) => m.upId).join(", ")}`,
          });
        } else if (!matches[0].props.has(propName)) {
          errors.push({
            code: "DANGLING_UI_BINDING",
            severity: "error",
            moduleId,
            message: `Field '${field.id}' binding '${binding}' not found in declared upstream contracts`,
          });
        }
      }
    }

    const truthBindings = uiSpec.views.result_card?.truth_bindings ?? [];
    if (truthBindings.length > 0) {
      const readbackProps = extractReadbackProps(file.parsedContract, loadedById);
      for (const binding of truthBindings) {
        const parts = binding.split(".");
        if (parts.length !== 2 || parts[0] !== "readback" || !readbackProps.has(parts[1])) {
          errors.push({
            code: "DANGLING_UI_BINDING",
            severity: "error",
            moduleId,
            message: `truth_binding '${binding}' not found in readback contract response schema`,
          });
        }
      }
    }
  }

  return { errors, warnings };
}
