import type { Metadata } from "next";
import { Suspense } from "react";
import { DocumentsView } from "@/components/documents/documents-view";

export const metadata: Metadata = { title: "Documents · Aktenlens" };

export default function DocumentsPage() {
  // The view reads the address, which only the browser knows: Next.js requires
  // this boundary to build the page ahead of time.
  return (
    <Suspense>
      <DocumentsView />
    </Suspense>
  );
}
