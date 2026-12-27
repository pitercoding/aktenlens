import { randomUUID } from "node:crypto";
import { expect, type Page } from "@playwright/test";

/** newAccount makes values no other run has used, for a throwaway account. */
export function newAccount() {
  const id = randomUUID();

  return { company: "E2E GmbH", email: `e2e-${id.slice(0, 8)}@example.com`, password: randomUUID() };
}

export type NewAccount = ReturnType<typeof newAccount>;

export async function register(page: Page, account: NewAccount) {
  await page.goto("/register");
  await page.getByLabel("Company name").fill(account.company);
  await page.getByLabel("E-mail").fill(account.email);
  await page.getByLabel("Password", { exact: true }).fill(account.password);
  await page.getByRole("button", { name: "Create account" }).click();
  await expect(page).toHaveURL(/\/documents$/);
}

export async function signIn(page: Page, account: Pick<NewAccount, "email" | "password">) {
  await page.goto("/login");
  await page.getByLabel("E-mail").fill(account.email);
  await page.getByLabel("Password", { exact: true }).fill(account.password);
  await page.getByRole("button", { name: "Sign in" }).click();
  await expect(page).toHaveURL(/\/documents$/);
}

export async function signOut(page: Page) {
  await page.getByRole("button", { name: "Sign out" }).click();
  await expect(page).toHaveURL(/\/login$/);
}
