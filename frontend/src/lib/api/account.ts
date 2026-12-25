import { apiFetch } from "./client";
import type { Account } from "./types";

export function getMe(signal?: AbortSignal): Promise<Account> {
  return apiFetch<Account>("/api/v1/me", { signal });
}

/** logout ends the session on the server and clears the cookie. */
export function logout(): Promise<void> {
  return apiFetch("/api/v1/auth/logout", { method: "POST" });
}
