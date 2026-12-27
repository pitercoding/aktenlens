"use client";

import Link from "next/link";
import { StatusPage } from "@/components/status-page";
import { Button } from "@/components/ui/button";

// The error boundary of every page. The error itself stays out of the screen:
// its message may hold internal details.
export default function ErrorPage({ retry }: { error: unknown; retry: () => void }) {
  return (
    <StatusPage title="Something went wrong" message="The page could not be shown.">
      <Button onClick={() => retry()}>Try again</Button>
      <Link href="/" className="underline">
        Go to the home page
      </Link>
    </StatusPage>
  );
}
