import { readFileSync } from "node:fs";
import { join } from "node:path";
import { expect, test } from "@playwright/test";
import { newAccount, register } from "./accounts";

const SAMPLE = join(__dirname, "..", "public", "samples", "service-agreement.pdf");

// A small phone. jsdom has no layout, so only a real browser can check this.
test.use({ viewport: { width: 320, height: 740 }, isMobile: true, hasTouch: true });

test("the documents page fits a phone", async ({ page }) => {
  // One word the browser cannot break on its own.
  const name = `${"service_agreement_".repeat(5)}final.pdf`;

  await register(page, newAccount());
  await page.getByLabel("Upload PDF").setInputFiles({ name, mimeType: "application/pdf", buffer: readFileSync(SAMPLE) });
  await expect(page.getByRole("status").filter({ hasText: "was uploaded" })).toBeVisible();

  const overflow = await page.evaluate(() => document.documentElement.scrollWidth - document.documentElement.clientWidth);
  expect(overflow, "pixels the page scrolls sideways").toBe(0);

  // Safari on iPhone zooms the page when a field under 16px gets the focus.
  for (const label of ["Search by name", "Type", "Status", "Ends after", "Ends before"]) {
    await expect(page.getByLabel(label), label).toHaveCSS("font-size", "16px");
  }
});
