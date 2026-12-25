import { apiFetch } from "./client";
import type { Account, LoginRequest, RegisterRequest } from "./types";

export function register(input: RegisterRequest): Promise<Account> {
  return apiFetch<Account>("/api/v1/auth/register", { method: "POST", json: input });
}

/** login starts a session: the API answers with a cookie and no body. */
export function login(input: LoginRequest): Promise<void> {
  return apiFetch("/api/v1/auth/login", { method: "POST", json: input });
}
