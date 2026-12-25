import { toSearchParams, type Filters } from "@/lib/documents/filters";
import { apiFetch } from "./client";
import type { Document, DocumentDetail, DocumentList, DownloadLink } from "./types";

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
  return apiFetch(documentPath(id), { method: "DELETE" });
}

const documentPath = (id: string) => `/api/v1/documents/${encodeURIComponent(id)}` as const;

export function getDocument(id: string, signal?: AbortSignal): Promise<DocumentDetail> {
  return apiFetch<DocumentDetail>(documentPath(id), { signal });
}

/** getDownloadLink answers a link that works for a couple of minutes. */
export function getDownloadLink(id: string): Promise<DownloadLink> {
  return apiFetch<DownloadLink>(`${documentPath(id)}/download`);
}

export function reprocessDocument(id: string): Promise<Document> {
  return apiFetch<Document>(`${documentPath(id)}/reprocess`, { method: "POST" });
}
