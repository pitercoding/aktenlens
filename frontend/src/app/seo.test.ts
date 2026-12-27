import { describe, expect, it } from "vitest";
import robots from "./robots";
import sitemap from "./sitemap";

const SITE = "https://aktenlens.vercel.app";

describe("robots.txt", () => {
  it("keeps the pages behind the sign-in and the API out of search engines", () => {
    expect(robots().rules).toEqual({
      userAgent: "*",
      allow: "/",
      disallow: ["/api/", "/ask", "/documents", "/members"],
    });
  });

  it("points to the sitemap", () => {
    expect(robots().sitemap).toBe(`${SITE}/sitemap.xml`);
  });
});

describe("sitemap.xml", () => {
  it("lists only the public pages", () => {
    expect(sitemap().map((entry) => entry.url)).toEqual([`${SITE}/`, `${SITE}/login`, `${SITE}/register`]);
  });
});
