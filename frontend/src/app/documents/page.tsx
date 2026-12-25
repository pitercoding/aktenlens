import type { Metadata } from "next";
import { Logo } from "@/components/logo";

export const metadata: Metadata = { title: "Documents · Aktenlens" };

// Where sign-in leads. The menu and the protected layout come next, and then
// the list itself.
export default function DocumentsPage() {
  return (
    <main className="flex flex-1 flex-col items-center justify-center gap-4 p-6 text-center">
      <Logo />
      <h1 className="text-2xl font-semibold">Documents</h1>
      <p>Your documents will appear here soon.</p>
    </main>
  );
}
