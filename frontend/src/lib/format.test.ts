import { describe, expect, it } from "vitest";
import { formatAmount, formatDay, formatSize } from "./format";

describe("format", () => {
  it("writes sizes", () => {
    expect([formatSize(26), formatSize(84_000), formatSize(2_621_440)]).toEqual(["26 B", "82 KB", "2.5 MB"]);
  });

  it("writes a calendar day without moving it to another time zone", () => {
    expect(formatDay("2027-12-31")).toBe("31 Dec 2027");
    expect(formatDay("2027-01-01")).toBe("1 Jan 2027");
  });

  it("writes cents as money", () => {
    expect(formatAmount(1_250_000, "EUR")).toBe("€12,500.00");
  });
});
