import path from "node:path";
import { fileURLToPath } from "node:url";
import { createStudioApiServer } from "./server.js";

const __dirname = path.dirname(fileURLToPath(import.meta.url));
const repoRoot = path.resolve(__dirname, "../../..");

const port = Number(process.env.PORT ?? 4004);
const host = process.env.HOST ?? "0.0.0.0";

const app = createStudioApiServer({ workspaceRoot: repoRoot });

app
  .listen({ port, host })
  .then((address) => {
    console.log(`[studio-api] listening on ${address}`);
  })
  .catch((err) => {
    console.error("[studio-api] failed to start:", err);
    process.exit(1);
  });
