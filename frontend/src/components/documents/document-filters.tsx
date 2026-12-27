"use client";

import { Search } from "lucide-react";
import type { FormEvent } from "react";
import { parseFilters, STATUSES, TYPES, type Filters } from "@/lib/documents/filters";

// 16px on phones: Safari zooms the page when a smaller field gets the focus.
const field = "rounded-lg border border-graphite/30 bg-white px-3 py-2 text-base md:text-sm";

type Props = { filters: Filters; onChange: (filters: Filters) => void };

// The fields are not controlled by React: the parent gives the form a new key
// when the address changes, which fills them again.
export function DocumentFilters({ filters, onChange }: Props) {
  function apply(form: HTMLFormElement) {
    const data = new FormData(form);
    onChange(parseFilters({ get: (name) => data.get(name) as string | null }));
  }

  function onSubmit(event: FormEvent<HTMLFormElement>) {
    event.preventDefault();
    apply(event.currentTarget);
  }

  return (
    // A choice in a list applies at once; text and dates apply on Enter or on
    // the button, not at every key.
    <form
      role="search"
      onSubmit={onSubmit}
      onChange={(event) => {
        if (event.target instanceof HTMLSelectElement) apply(event.currentTarget);
      }}
      className="flex flex-wrap items-end gap-3"
    >
      <label className="flex min-w-48 flex-1 flex-col gap-1 text-sm font-medium">
        Search by name
        <input name="q" type="search" maxLength={100} defaultValue={filters.q} className={`${field} font-normal`} />
      </label>
      <label className="flex flex-col gap-1 text-sm font-medium">
        Type
        <select name="type" defaultValue={filters.type ?? ""} className={`${field} font-normal`}>
          <option value="">All types</option>
          {Object.entries(TYPES).map(([value, label]) => (
            <option key={value} value={value}>
              {label}
            </option>
          ))}
        </select>
      </label>
      <label className="flex flex-col gap-1 text-sm font-medium">
        Status
        <select name="status" defaultValue={filters.status ?? ""} className={`${field} font-normal`}>
          <option value="">All statuses</option>
          {Object.entries(STATUSES).map(([value, label]) => (
            <option key={value} value={value}>
              {label}
            </option>
          ))}
        </select>
      </label>
      <label className="flex flex-col gap-1 text-sm font-medium">
        Ends after
        <input name="expires_after" type="date" defaultValue={filters.expires_after} className={`${field} font-normal`} />
      </label>
      <label className="flex flex-col gap-1 text-sm font-medium">
        Ends before
        <input name="expires_before" type="date" defaultValue={filters.expires_before} className={`${field} font-normal`} />
      </label>
      <button type="submit" className="flex items-center gap-2 rounded-lg border border-graphite px-4 py-2 text-sm font-medium hover:bg-linen">
        <Search aria-hidden="true" className="size-4" />
        Search
      </button>
    </form>
  );
}
