import { useEffect, useState } from "react";

/** useSlow is true once pending has lasted longer than delayMs. */
export function useSlow(pending: boolean, delayMs = 4000): boolean {
  const [slow, setSlow] = useState(false);

  useEffect(() => {
    if (!pending) return;

    const timer = setTimeout(() => setSlow(true), delayMs);

    return () => {
      clearTimeout(timer);
      setSlow(false);
    };
  }, [pending, delayMs]);

  return pending && slow;
}
