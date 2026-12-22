import { createMockMallServer } from "./server.js";

const port = Number(process.env.PORT ?? 4002);
const host = process.env.HOST ?? "0.0.0.0";

const app = createMockMallServer({
  authCenterUrl: process.env.AUTH_CENTER_URL ?? "http://127.0.0.1:4001",
  timeoutBehavior:
    process.env.TIMEOUT_BEHAVIOR === "applied_silently" ? "applied_silently" : "not_applied",
  logger: true,
});

try {
  await app.listen({ port, host });
  console.log(`mock-mall listening on http://${host}:${port}`);
} catch (err) {
  app.log.error(err);
  process.exit(1);
}
