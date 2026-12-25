import { ApiError } from "./api/client";

/** authErrorMessage is what the sign-in and register forms show. */
export function authErrorMessage(error: Error): string {
  if (!(error instanceof ApiError)) return "Something went wrong. Try again.";

  switch (error.status) {
    case 401:
      return "Wrong e-mail or password.";
    case 409:
      return "An account with this e-mail already exists.";
    case 422:
      return "Check the highlighted fields.";
    case 429:
      return `Too many attempts. Try again ${waitText(error.retryAfterSeconds)}.`;
    default:
      return error.message;
  }
}

function waitText(seconds?: number): string {
  if (!seconds) return "later";

  const minutes = Math.ceil(seconds / 60);

  return minutes === 1 ? "in 1 minute" : `in ${minutes} minutes`;
}
