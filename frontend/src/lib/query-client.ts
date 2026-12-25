import { MutationCache, QueryCache, QueryClient } from "@tanstack/react-query";
import { ApiError } from "./api/client";

/** The cache key of "who is signed in". */
export const ME_KEY = ["me"] as const;

/**
 * A request the API refused (4xx) gives the same answer every time, so only
 * server and network failures are tried again (up to 2 more times).
 */
export function shouldRetry(failureCount: number, error: Error): boolean {
  if (error instanceof ApiError && error.status >= 400 && error.status < 500) return false;

  return failureCount < 2;
}

export function createQueryClient(): QueryClient {
  // A 401 anywhere means the session may have ended: ask who is signed in
  // again, and the protected layout sends the visitor to sign in.
  function onError(error: Error, key?: unknown) {
    if (error instanceof ApiError && error.status === 401 && key !== ME_KEY[0]) {
      void client.invalidateQueries({ queryKey: ME_KEY });
    }
  }

  const client: QueryClient = new QueryClient({
    queryCache: new QueryCache({ onError: (error, query) => onError(error, query.queryKey[0]) }),
    mutationCache: new MutationCache({ onError: (error) => onError(error) }),
    defaultOptions: {
      queries: { retry: shouldRetry, staleTime: 30_000 },
    },
  });

  return client;
}
