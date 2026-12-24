import { setupServer } from "msw/node";

// A fake API for the tests: it intercepts fetch. Each test registers the
// answers it needs with server.use().
export const server = setupServer();
