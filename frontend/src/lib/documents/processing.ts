import type { DocumentStatus } from "@/lib/api/types";

export const POLL_MS = 3000;

/** isProcessing is true while a worker still has something to do. */
export function isProcessing(status: DocumentStatus): boolean {
  return status !== "ready" && status !== "failed";
}
