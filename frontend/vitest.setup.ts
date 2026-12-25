import "@testing-library/jest-dom/vitest";
import { cleanup } from "@testing-library/react";
import { afterAll, afterEach, beforeAll } from "vitest";
import { server } from "./src/test/server";

// A request without a fake answer fails the test: no test talks to a real API.
beforeAll(() => server.listen({ onUnhandledFrame: "error" }));

// Each test starts with an empty page and no fake answers.
afterEach(() => {
  cleanup();
  server.resetHandlers();
});

afterAll(() => server.close());
