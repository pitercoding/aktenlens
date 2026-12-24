import { QueryClient } from "@tanstack/react-query";
import { ApiError } from "./api/client";

/**
 * A request the API refused (4xx) gives the same answer every time, so only
 * server and network failures are tried again (up to 2 more times).
 */
export function shouldRetry(failureCount: number, error: Error): boolean {
  if (error instanceof ApiError && error.status >= 400 && error.status < 500) return false;

  return failureCount < 2;
}

export function createQueryClient(): QueryClient {
  return new QueryClient({
    defaultOptions: {
      queries: { retry: shouldRetry, staleTime: 30_000 },
    },
  });
}
