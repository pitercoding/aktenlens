import type { Metadata } from "next";
import Link from "next/link";
import { StatusPage } from "@/components/status-page";

export const metadata: Metadata = { title: "Page not found · Aktenlens" };

// Shown for every address the app does not have.
export default function NotFound() {
  return (
    <StatusPage title="Page not found" message="This address does not lead anywhere.">
      <Link href="/" className="underline">
        Go to the home page
      </Link>
    </StatusPage>
  );
}
