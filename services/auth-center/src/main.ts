import { createPgRedisAuthStoreFromEnv } from "./pg-redis-store.js";
import { createAuthCenterServer } from "./server.js";
import { InMemoryAuthStore } from "./store.js";

const port = Number.parseInt(process.env.PORT ?? "4001", 10);
const host = process.env.HOST ?? "0.0.0.0";

const databaseUrl = process.env.DATABASE_URL;
const redisUrl = process.env.REDIS_URL;

const pgRedisStore =
  databaseUrl && redisUrl ? createPgRedisAuthStoreFromEnv(databaseUrl, redisUrl) : undefined;
const store = pgRedisStore ?? new InMemoryAuthStore();

const server = await createAuthCenterServer({
  store,
  issuer: process.env.AUTH_ISSUER,
  logger: true,
});

if (pgRedisStore) {
  server.addHook("onClose", async () => {
    await pgRedisStore.close();
  });
}

try {
  await server.listen({ port, host });
} catch (err) {
  server.log.error(err);
  await pgRedisStore?.close();
  process.exit(1);
}
