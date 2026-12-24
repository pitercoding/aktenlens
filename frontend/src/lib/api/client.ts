// The only door from the frontend to the API. Every call is relative
// ("/api/..."): Next.js forwards it to the backend, so the browser sees one
// site and sends the session cookie by itself.

/** ApiError is every way a call can fail. */
export class ApiError extends Error {
  constructor(
    /** HTTP status, or 0 when the server could not be reached. */
    readonly status: number,
    /** Safe to show to the user. */
    message: string,
    /** One message per invalid field (422). */
    readonly fieldErrors: Record<string, string> = {},
    /** How long to wait before trying again (429). */
    readonly retryAfterSeconds?: number,
  ) {
    super(message);
    this.name = "ApiError";
  }
}

const NETWORK_MESSAGE = "Could not reach the server. Check your connection.";
const SERVER_MESSAGE = "The server could not handle the request. Try again.";

type Options = {
  method?: "GET" | "POST" | "DELETE";
  /** Sent as a JSON body. */
  json?: unknown;
  /** Sent as multipart/form-data (file upload). */
  form?: FormData;
  signal?: AbortSignal;
};

/**
 * apiFetch calls the API and returns the body, or throws an ApiError. The path
 * must start with "/api/", so the session cookie cannot be sent anywhere else.
 */
export async function apiFetch<T = void>(path: `/api/${string}`, options: Options = {}): Promise<T> {
  const { method = "GET", json, form, signal } = options;

  // For a form the browser writes Content-Type itself, with the boundary.
  const init: RequestInit = { method, signal, body: form };
  if (json !== undefined) {
    init.headers = { "Content-Type": "application/json" };
    init.body = JSON.stringify(json);
  }

  let response: Response;
  try {
    response = await fetch(path, init);
  } catch (error) {
    // A cancelled request is not a failure: let the caller see the abort.
    if (signal?.aborted) throw error;
    throw new ApiError(0, NETWORK_MESSAGE);
  }

  if (!response.ok) throw await toApiError(response);
  if (response.status === 204) return undefined as T;

  try {
    return (await response.json()) as T;
  } catch {
    throw new ApiError(response.status, SERVER_MESSAGE);
  }
}

// toApiError reads an RFC 9457 problem. Anything else (an HTML page of a proxy,
// for example) is not shown to the user.
async function toApiError(response: Response): Promise<ApiError> {
  const isProblem = response.headers.get("Content-Type")?.startsWith("application/problem+json");
  const problem: { detail?: string; errors?: Record<string, string> } = isProblem
    ? await response.json().catch(() => ({}))
    : {};

  const retryAfter = Number(response.headers.get("Retry-After"));

  return new ApiError(
    response.status,
    problem.detail ?? SERVER_MESSAGE,
    problem.errors,
    retryAfter > 0 ? retryAfter : undefined,
  );
}
