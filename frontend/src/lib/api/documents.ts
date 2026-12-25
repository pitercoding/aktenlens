import { toSearchParams, type Filters } from "@/lib/documents/filters";
import { apiFetch } from "./client";
import type { Document, DocumentList } from "./types";

export function listDocuments(filters: Filters, cursor: string | null, signal?: AbortSignal): Promise<DocumentList> {
  const params = toSearchParams(filters);
  if (cursor) params.set("cursor", cursor);

  const query = params.toString();

  return apiFetch<DocumentList>(`/api/v1/documents${query ? `?${query}` : ""}`, { signal });
}

export function uploadDocument(file: File): Promise<Document> {
  const form = new FormData();
  form.append("file", file);

  return apiFetch<Document>("/api/v1/documents", { method: "POST", form });
}

export function deleteDocument(id: string): Promise<void> {
  return apiFetch(`/api/v1/documents/${encodeURIComponent(id)}`, { method: "DELETE" });
}
