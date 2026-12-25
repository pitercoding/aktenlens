// @vitest-environment node
import { NextRequest } from "next/server";
import { afterEach, describe, expect, it, vi } from "vitest";
import { proxy } from "./proxy";

// forwarded returns the headers that the proxy sends on to the API. Next.js
// describes them in "x-middleware-request-*" headers of the answer.
function forwarded(incoming: Record<string, string>): Record<string, string> {
  const response = proxy(new NextRequest("https://site.example/api/v1/auth/login", { headers: incoming }));
  const prefix = "x-middleware-request-";

  return Object.fromEntries(
    [...response.headers]
      .filter(([name]) => name.startsWith(prefix))
      .map(([name, value]) => [name.slice(prefix.length), value]),
  );
}

const secret = "0123456789abcdef0123456789abcdef";

describe("proxy", () => {
  afterEach(() => {
    vi.unstubAllEnvs();
  });

  it("tells the API who the visitor is", () => {
    vi.stubEnv("PROXY_SECRET", secret);

    const headers = forwarded({ "x-real-ip": "203.0.113.7", cookie: "a=1" });

    expect(headers["x-client-ip"]).toBe("203.0.113.7");
    expect(headers["x-proxy-secret"]).toBe(secret);
    expect(headers.cookie).toBe("a=1");
  });

  it("never passes on what the visitor claims", () => {
    vi.stubEnv("PROXY_SECRET", "");

    const headers = forwarded({ "x-client-ip": "192.0.2.1", "x-proxy-secret": "guess", accept: "*/*" });

    expect(headers).not.toHaveProperty("x-client-ip");
    expect(headers).not.toHaveProperty("x-proxy-secret");
    expect(headers.accept).toBe("*/*");
  });

  it("replaces an invented address with the real one", () => {
    vi.stubEnv("PROXY_SECRET", secret);

    const headers = forwarded({ "x-real-ip": "203.0.113.7", "x-client-ip": "192.0.2.1" });

    expect(headers["x-client-ip"]).toBe("203.0.113.7");
  });
});
