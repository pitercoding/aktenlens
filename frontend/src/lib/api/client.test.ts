import { http, HttpResponse } from "msw";
import { describe, expect, it } from "vitest";
import { server } from "@/test/server";
import { apiFetch, ApiError } from "./client";

// fail returns the ApiError of a call that must not succeed.
async function fail(call: Promise<unknown>): Promise<ApiError> {
  const error = await call.then(
    () => undefined,
    (reason: unknown) => reason,
  );
  expect(error).toBeInstanceOf(ApiError);

  return error as ApiError;
}

function problem(status: number, body: object, headers?: Record<string, string>) {
  return HttpResponse.json(body, {
    status,
    headers: { "Content-Type": "application/problem+json", ...headers },
  });
}

describe("apiFetch", () => {
  it("returns the JSON of a successful answer", async () => {
    server.use(http.get("*/api/v1/me", () => HttpResponse.json({ email: "a@example.com" })));

    await expect(apiFetch("/api/v1/me")).resolves.toEqual({ email: "a@example.com" });
  });

  it("returns nothing for 204", async () => {
    server.use(http.post("*/api/v1/auth/logout", () => new HttpResponse(null, { status: 204 })));

    await expect(apiFetch("/api/v1/auth/logout", { method: "POST" })).resolves.toBeUndefined();
  });

  it("sends an object as JSON", async () => {
    let contentType: string | null = null;
    let body: unknown;
    server.use(
      http.post("*/api/v1/ask", async ({ request }) => {
        contentType = request.headers.get("Content-Type");
        body = await request.json();

        return HttpResponse.json({});
      }),
    );

    await apiFetch("/api/v1/ask", { method: "POST", json: { question: "When?" } });

    expect(contentType).toBe("application/json");
    expect(body).toEqual({ question: "When?" });
  });

  it("lets the browser set the type of a file upload", async () => {
    let contentType: string | null = null;
    server.use(
      http.post("*/api/v1/documents", ({ request }) => {
        contentType = request.headers.get("Content-Type");

        return HttpResponse.json({}, { status: 202 });
      }),
    );
    const form = new FormData();
    form.append("file", new Blob(["%PDF-"]), "a.pdf");

    await apiFetch("/api/v1/documents", { method: "POST", form });

    expect(contentType).toMatch(/^multipart\/form-data; boundary=/);
  });

  it("turns a problem into an ApiError", async () => {
    server.use(
      http.get("*/api/v1/me", () =>
        problem(401, { title: "Unauthorized", status: 401, detail: "authentication required" }),
      ),
    );

    const error = await fail(apiFetch("/api/v1/me"));

    expect(error.status).toBe(401);
    expect(error.message).toBe("authentication required");
    expect(error.fieldErrors).toEqual({});
  });

  it("keeps the message of each invalid field", async () => {
    server.use(
      http.post("*/api/v1/auth/register", () =>
        problem(422, { status: 422, detail: "one or more fields are invalid", errors: { email: "is not a valid e-mail address" } }),
      ),
    );

    const error = await fail(apiFetch("/api/v1/auth/register", { method: "POST", json: {} }));

    expect(error.fieldErrors).toEqual({ email: "is not a valid e-mail address" });
  });

  it("reads Retry-After of a 429", async () => {
    server.use(http.post("*/api/v1/auth/login", () => problem(429, { status: 429 }, { "Retry-After": "30" })));

    const error = await fail(apiFetch("/api/v1/auth/login", { method: "POST", json: {} }));

    expect(error.retryAfterSeconds).toBe(30);
  });

  it("does not show the body of an answer that is not a problem", async () => {
    // What a proxy answers when the API is down.
    server.use(http.get("*/api/v1/me", () => HttpResponse.html("<h1>upstream 10.0.0.5</h1>", { status: 502 })));

    const error = await fail(apiFetch("/api/v1/me"));

    expect(error.status).toBe(502);
    expect(error.message).toBe("The server could not handle the request. Try again.");
  });

  it("reports a network failure as status 0", async () => {
    server.use(http.get("*/api/v1/me", () => HttpResponse.error()));

    const error = await fail(apiFetch("/api/v1/me"));

    expect(error.status).toBe(0);
    expect(error.message).toBe("Could not reach the server. Check your connection.");
  });
});
