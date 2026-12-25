import { describe, expect, it } from "vitest";
import { hasFilters, parseFilters, toSearchParams } from "./filters";

describe("document filters", () => {
  it("reads the filters of the address", () => {
    const params = new URLSearchParams("q=acme&status=ready&type=contract&expires_after=2026-01-01&expires_before=2027-01-01");

    expect(parseFilters(params)).toEqual({
      q: "acme",
      status: "ready",
      type: "contract",
      expires_after: "2026-01-01",
      expires_before: "2027-01-01",
    });
  });

  it("drops what the API would refuse, since anyone can edit an address", () => {
    const params = new URLSearchParams(`status=deleted&type=secret&expires_before=tomorrow&q=${"a".repeat(101)}&limit=1000`);

    expect(parseFilters(params)).toEqual({ q: "a".repeat(100) });
    expect(parseFilters(new URLSearchParams("q=%20%20"))).toEqual({});
  });

  it("writes only the filters that are set", () => {
    expect(toSearchParams({ q: "a&b", status: "failed" }).toString()).toBe("q=a%26b&status=failed");
    expect(hasFilters({})).toBe(false);
    expect(hasFilters({ type: "invoice" })).toBe(true);
  });
});
