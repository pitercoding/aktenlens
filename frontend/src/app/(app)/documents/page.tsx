import type { Metadata } from "next";

export const metadata: Metadata = { title: "Documents · Aktenlens" };

export default function DocumentsPage() {
  return (
    <>
      <h1 className="text-2xl font-semibold">Documents</h1>
      <p className="mt-4">Your documents will appear here soon.</p>
    </>
  );
}
