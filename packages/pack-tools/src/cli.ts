import { resolve } from "node:path";
import { buildPackIndex } from "./builder.js";
import { lintPack } from "./linter.js";

const [, , command, rawTarget] = process.argv;

if (!command || !rawTarget) {
  console.error("Usage: cli.ts <build-index|lint-pack> <packDir>");
  process.exit(2);
}

const packDir = resolve(process.env.INIT_CWD ?? process.cwd(), rawTarget);

if (command === "build-index") {
  const { index } = buildPackIndex(packDir);
  console.log(`Built index for ${index.pack_name} (${index.module_count} modules).`);
  process.exit(0);
}

if (command === "lint-pack") {
  const report = lintPack(packDir);
  for (const warn of report.warnings) {
    console.warn(`WARN [${warn.code}]${warn.moduleId ? ` (${warn.moduleId})` : ""}: ${warn.message}`);
  }
  for (const err of report.errors) {
    console.error(`ERROR [${err.code}]${err.moduleId ? ` (${err.moduleId})` : ""}: ${err.message}`);
  }
  if (report.errors.length > 0) {
    process.exit(1);
  }
  console.log(`Lint passed for ${packDir} (${report.warnings.length} warning(s)).`);
  process.exit(0);
}

console.error(`Unknown command: ${command}`);
process.exit(2);
