import { createPgRedisApprovalStoreFromEnv } from "./pg-redis-store.js";
import { createApprovalCenterServer } from "./server.js";

const port = Number(process.env.PORT ?? 4003);
const host = process.env.HOST ?? "0.0.0.0";

const databaseUrl = process.env.DATABASE_URL;
const redisUrl = process.env.REDIS_URL;
const pgRedisStore =
  databaseUrl && redisUrl ? createPgRedisApprovalStoreFromEnv(databaseUrl, redisUrl) : undefined;

const app = createApprovalCenterServer({
  authCenterUrl: process.env.AUTH_CENTER_URL ?? "http://127.0.0.1:4001",
  mallApiUrl: process.env.MALL_API_URL ?? "http://127.0.0.1:4002",
  approvalUiBaseUrl: process.env.APPROVAL_UI_BASE_URL ?? "http://localhost:5173",
  logger: true,
});

if (pgRedisStore) {
  app.addHook("onClose", async () => {
    await pgRedisStore.close();
  });
}

try {
  await app.listen({ port, host });
  console.log(
    `approval-center listening on http://${host}:${port} (storage=${pgRedisStore ? "pg+redis" : "in-memory"})`,
  );
} catch (err) {
  app.log.error(err);
  await pgRedisStore?.close();
  process.exit(1);
}
