import { apiFetch } from "./client";
import type { AskResponse } from "./types";

export function askQuestion(question: string): Promise<AskResponse> {
  return apiFetch<AskResponse>("/api/v1/ask", { method: "POST", json: { question } });
}
