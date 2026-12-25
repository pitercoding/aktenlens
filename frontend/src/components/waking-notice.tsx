"use client";

import { Alert } from "@/components/ui/alert";
import { useSlow } from "@/hooks/use-slow";

// The free server sleeps when nobody uses it. Without a notice, the first
// request looks frozen.
export function WakingNotice({ pending }: { pending: boolean }) {
  if (!useSlow(pending)) return null;

  return <Alert variant="info">Waking up the server… the first request can take about a minute.</Alert>;
}
