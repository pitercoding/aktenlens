import { describe, expect, it } from "vitest";
import { ApiError } from "./api/client";
import { createQueryClient, shouldRetry } from "./query-client";

describe("shouldRetry", () => {
  it("never repeats a request the API refused", () => {
    for (const status of [400, 401, 403, 404, 409, 422, 429]) {
      expect(shouldRetry(0, new ApiError(status, "no"))).toBe(false);
    }
  });

  it("repeats a server or network failure twice", () => {
    for (const status of [0, 500, 502, 503]) {
      expect(shouldRetry(0, new ApiError(status, "no"))).toBe(true);
      expect(shouldRetry(1, new ApiError(status, "no"))).toBe(true);
      expect(shouldRetry(2, new ApiError(status, "no"))).toBe(false);
    }
  });
});

describe("an expired session", () => {
  it("checks who is signed in again when any request answers 401", async () => {
    const client = createQueryClient();
    client.setQueryData(["me"], { email: "alice@example.com" });

    await client
      .fetchQuery({ queryKey: ["documents"], queryFn: () => Promise.reject(new ApiError(401, "x")) })
      .catch(() => {});

    expect(client.getQueryState(["me"])?.isInvalidated).toBe(true);
  });
});
