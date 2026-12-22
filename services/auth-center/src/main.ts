import { createAuthCenterServer } from "./server.js";

const port = Number.parseInt(process.env.PORT ?? "4001", 10);
const host = process.env.HOST ?? "0.0.0.0";

const server = await createAuthCenterServer({
  issuer: process.env.AUTH_ISSUER,
  logger: true,
});

try {
  await server.listen({ port, host });
} catch (err) {
  server.log.error(err);
  process.exit(1);
}
