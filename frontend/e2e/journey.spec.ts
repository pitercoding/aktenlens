import { join } from "node:path";
import { expect, test } from "@playwright/test";
import { newAccount, register, signIn, signOut } from "./accounts";

const SAMPLE = join(__dirname, "..", "public", "samples", "service-agreement.pdf");

test("a visitor without a session is sent to sign in", async ({ page }) => {
  await page.goto("/documents");

  await expect(page).toHaveURL(/\/login$/);
});

// The path of a recruiter, from a new account to a second person in the company.
test("upload, read, ask and share with a member", async ({ page }) => {
  const owner = newAccount();
  const member = newAccount();
  const row = page.getByRole("row", { name: /service-agreement\.pdf/ });

  await test.step("create an account and upload a sample", async () => {
    await register(page, owner);
    await expect(page.getByText("You have no documents yet.")).toBeVisible();

    await page.getByLabel("Upload PDF").setInputFiles(SAMPLE);

    // The worker reads it; the page follows without a reload.
    await expect(row).toContainText("Ready", { timeout: 60_000 });
  });

  await test.step("filter the list", async () => {
    await page.getByLabel("Type").selectOption("contract");
    await expect(page).toHaveURL(/type=contract/);
    await expect(row).toBeVisible();

    await page.getByLabel("Search by name").fill("nothing-like-this");
    await page.getByLabel("Search by name").press("Enter");
    await expect(page.getByText("No document matches these filters.")).toBeVisible();
    await page.getByRole("button", { name: "Clear filters" }).click();
  });

  await test.step("open the extracted data", async () => {
    await page.getByRole("link", { name: "service-agreement.pdf" }).click();

    await expect(page.getByRole("heading", { name: "service-agreement.pdf" })).toBeVisible();
    // The values of the fake AI.
    await expect(page.getByText("€12,500.00")).toBeVisible();
    await expect(page.getByText("90 days")).toBeVisible();
  });

  await test.step("ask a question and see the source", async () => {
    await page.getByRole("link", { name: "Ask" }).click();
    await page.getByLabel("Your question").fill("When does the agreement end?");
    await page.getByRole("button", { name: "Ask", exact: true }).click();

    await expect(page.getByText("This is a fake answer from the first excerpt.")).toBeVisible();
    await expect(page.getByRole("link", { name: "service-agreement.pdf" })).toBeVisible();
  });

  await test.step("add a member", async () => {
    await page.getByRole("link", { name: "Members" }).click();
    await page.getByRole("button", { name: "Add member" }).click();
    await page.getByLabel("E-mail").fill(member.email);
    await page.getByLabel("Initial password").fill(member.password);
    await page.getByRole("button", { name: "Add", exact: true }).click();

    await expect(page.getByRole("row", { name: new RegExp(member.email) })).toContainText("Member");
    await signOut(page);
  });

  await test.step("the member sees the document but cannot manage", async () => {
    await signIn(page, member);

    await expect(row).toBeVisible();
    await expect(page.getByRole("link", { name: "Members" })).toHaveCount(0);
    await expect(page.getByRole("button", { name: "Delete service-agreement.pdf" })).toHaveCount(0);
    await signOut(page);
  });

  await test.step("the owner deletes the document", async () => {
    await signIn(page, owner);
    await page.getByRole("button", { name: "Delete service-agreement.pdf" }).click();
    await page.getByRole("dialog").getByRole("button", { name: "Delete" }).click();

    await expect(page.getByText("You have no documents yet.")).toBeVisible();
  });
});
