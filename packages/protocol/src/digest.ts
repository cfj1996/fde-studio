import { createHash } from "node:crypto";
import { parse } from "yaml";

function sortKeysDeep(value: unknown): unknown {
  if (Array.isArray(value)) {
    return value.map(sortKeysDeep);
  }
  if (value !== null && typeof value === "object") {
    const record = value as Record<string, unknown>;
    const sorted: Record<string, unknown> = {};
    for (const key of Object.keys(record).sort()) {
      sorted[key] = sortKeysDeep(record[key]);
    }
    return sorted;
  }
  return value;
}

export function computeContractDigest(yamlContent: string): string {
  const parsed = parse(yamlContent);
  const canonical = JSON.stringify(sortKeysDeep(parsed));
  const hash = createHash("sha256").update(canonical, "utf8").digest("hex").slice(0, 16);
  return `sha256:${hash}`;
}
