import { FileText } from "lucide-react";
import type { Document } from "@/lib/api/types";
import { formatDate, formatSize } from "@/lib/format";
import { StatusBadge } from "./status-badge";

// One table for both screens: on a phone each row is drawn as a card. The
// explicit roles keep it a table for screen readers despite the CSS.
export function DocumentTable({ documents }: { documents: Document[] }) {
  return (
    <table role="table" className="w-full text-left text-sm max-md:block">
      <thead role="rowgroup" className="border-b border-graphite/20 max-md:sr-only">
        <tr role="row">
          {["Name", "Status", "Size", "Added"].map((title) => (
            <th key={title} role="columnheader" scope="col" className="px-3 py-2 font-medium">
              {title}
            </th>
          ))}
        </tr>
      </thead>
      <tbody role="rowgroup" className="max-md:flex max-md:flex-col max-md:gap-3">
        {documents.map((document) => (
          <tr
            key={document.id}
            role="row"
            className="border-b border-graphite/10 max-md:flex max-md:flex-wrap max-md:items-center max-md:gap-x-4 max-md:rounded-xl max-md:border max-md:bg-white max-md:p-3"
          >
            {/* The name comes from the upload: React writes it as plain text. */}
            <td role="cell" className="px-3 py-3 max-md:w-full max-md:p-0 max-md:pb-2">
              <span className="flex items-center gap-2 font-medium">
                <FileText aria-hidden="true" className="size-4 shrink-0" />
                <span className="min-w-0 break-all">{document.filename}</span>
              </span>
            </td>
            <td role="cell" className="px-3 py-3 max-md:p-0">
              <StatusBadge status={document.status} />
            </td>
            <td role="cell" className="px-3 py-3 whitespace-nowrap max-md:p-0">
              {formatSize(document.size_bytes)}
            </td>
            <td role="cell" className="px-3 py-3 whitespace-nowrap max-md:p-0">
              {formatDate(document.created_at)}
            </td>
          </tr>
        ))}
      </tbody>
    </table>
  );
}
