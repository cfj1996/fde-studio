import { createApprovalCenterServer } from "./server.js";

const port = Number(process.env.PORT ?? 4003);
const host = process.env.HOST ?? "0.0.0.0";

const app = createApprovalCenterServer({
  authCenterUrl: process.env.AUTH_CENTER_URL ?? "http://127.0.0.1:4001",
  mallApiUrl: process.env.MALL_API_URL ?? "http://127.0.0.1:4002",
  approvalUiBaseUrl: process.env.APPROVAL_UI_BASE_URL ?? "http://localhost:5173",
  logger: true,
});

try {
  await app.listen({ port, host });
  console.log(`approval-center listening on http://${host}:${port}`);
} catch (err) {
  app.log.error(err);
  process.exit(1);
}
