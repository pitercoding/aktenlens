"use client";

import { Search, SlidersHorizontal } from "lucide-react";
import { useId, useState, type FormEvent } from "react";
import { parseFilters, STATUSES, TYPES, toSearchParams, type Filters } from "@/lib/documents/filters";

// 16px on phones: Safari zooms the page when a smaller field gets the focus.
const field = "rounded-lg border border-graphite/30 bg-white px-3 py-2 text-base md:text-sm";
const button = "flex items-center gap-2 rounded-lg border border-graphite px-4 py-2 text-sm font-medium hover:bg-linen";

type Props = { filters: Filters; onChange: (filters: Filters) => void };

// The fields are not controlled by React: the form gets a new key when the
// address changes, which fills them again. On a phone all but the search by name
// wait behind a button.
export function DocumentFilters({ filters, onChange }: Props) {
  // Outside the keyed form, so a choice does not close the panel.
  const [open, setOpen] = useState(false);
  const panel = useId();
  const active = [filters.type, filters.status, filters.expires_after, filters.expires_before].filter(Boolean).length;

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
      key={toSearchParams(filters).toString()}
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
      <button type="button" onClick={() => setOpen(!open)} aria-expanded={open} aria-controls={panel} className={`${button} md:hidden`}>
        <SlidersHorizontal aria-hidden="true" className="size-4" />
        {active ? `Filters (${active})` : "Filters"}
      </button>
      {/* "contents" keeps the desktop layout; on a phone it is a row of its own, below the buttons. */}
      <div id={panel} className={`contents ${open ? "max-md:order-last max-md:flex max-md:w-full max-md:flex-wrap max-md:gap-3" : "max-md:hidden"}`}>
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
      </div>
      <button type="submit" className={button}>
        <Search aria-hidden="true" className="size-4" />
        Search
      </button>
    </form>
  );
}
