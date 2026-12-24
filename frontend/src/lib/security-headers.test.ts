import { describe, expect, it } from "vitest";
import { securityHeaders } from "./security-headers";

function headers(isDev = false): Record<string, string> {
  return Object.fromEntries(securityHeaders(isDev).map(({ key, value }) => [key, value]));
}

// csp splits the policy: directive name -> its sources.
function csp(isDev = false): Record<string, string[]> {
  return Object.fromEntries(
    headers(isDev)["Content-Security-Policy"]
      .split("; ")
      .map((directive) => directive.split(" "))
      .map(([name, ...sources]) => [name, sources]),
  );
}

describe("securityHeaders", () => {
  it("loads and calls only this site", () => {
    expect(csp()["default-src"]).toEqual(["'self'"]);
    expect(csp()["connect-src"]).toEqual(["'self'"]);
    expect(csp()["object-src"]).toEqual(["'none'"]);
    expect(csp()["base-uri"]).toEqual(["'self'"]);
    expect(csp()["form-action"]).toEqual(["'self'"]);
  });

  it("cannot be framed by another page", () => {
    expect(csp()["frame-ancestors"]).toEqual(["'none'"]);
    expect(headers()["X-Frame-Options"]).toBe("DENY");
  });

  it("stops type sniffing and leaks of the address", () => {
    expect(headers()["X-Content-Type-Options"]).toBe("nosniff");
    expect(headers()["Referrer-Policy"]).toBe("same-origin");
    expect(headers()["Permissions-Policy"]).toBe("camera=(), microphone=(), geolocation=()");
  });

  it("allows eval and websockets only in development", () => {
    expect(csp()["script-src"]).not.toContain("'unsafe-eval'");
    expect(csp(true)["script-src"]).toContain("'unsafe-eval'");
    expect(csp(true)["connect-src"]).toContain("ws:");
  });
});
