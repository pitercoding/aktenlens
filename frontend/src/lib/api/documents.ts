import { toSearchParams, type Filters } from "@/lib/documents/filters";
import { apiFetch } from "./client";
import type { DocumentList } from "./types";

export function listDocuments(filters: Filters, cursor: string | null, signal?: AbortSignal): Promise<DocumentList> {
  const params = toSearchParams(filters);
  if (cursor) params.set("cursor", cursor);

  const query = params.toString();

  return apiFetch<DocumentList>(`/api/v1/documents${query ? `?${query}` : ""}`, { signal });
}
