// The filters of the document list live in the address, so a filtered list can
// be reloaded, shared and reached with "back".
import type { DocumentStatus, Extraction } from "@/lib/api/types";

export type DocType = Extraction["doc_type"];

export type Filters = {
  q?: string;
  status?: DocumentStatus;
  type?: DocType;
  expires_after?: string;
  expires_before?: string;
};

export const STATUSES: Record<DocumentStatus, string> = {
  uploaded: "Waiting",
  text_extracted: "Reading",
  analyzed: "Indexing",
  ready: "Ready",
  failed: "Failed",
};

export const TYPES: Record<DocType, string> = {
  contract: "Contract",
  invoice: "Invoice",
  employment: "Employment",
  insurance: "Insurance",
  report: "Report",
  other: "Other",
};

const DATE = /^\d{4}-\d{2}-\d{2}$/;

/**
 * parseFilters reads the address. Anyone can edit it, so what the API would
 * refuse is dropped here (the API validates again).
 */
export function parseFilters(params: { get(name: string): string | null }): Filters {
  const filters: Filters = {};

  const q = params.get("q")?.trim().slice(0, 100);
  if (q) filters.q = q;

  const status = params.get("status");
  if (status && Object.hasOwn(STATUSES, status)) filters.status = status as DocumentStatus;

  const type = params.get("type");
  if (type && Object.hasOwn(TYPES, type)) filters.type = type as DocType;

  for (const name of ["expires_after", "expires_before"] as const) {
    const day = params.get(name);
    if (day && DATE.test(day)) filters[name] = day;
  }

  return filters;
}

export function toSearchParams(filters: Filters): URLSearchParams {
  return new URLSearchParams(Object.entries(filters).filter(([, value]) => value));
}

export function hasFilters(filters: Filters): boolean {
  return Object.values(filters).some(Boolean);
}
