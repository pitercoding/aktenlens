import { fireEvent, screen } from "@testing-library/react";
import { http, HttpResponse } from "msw";
import { beforeEach, describe, expect, it, vi } from "vitest";
import { renderWithQuery } from "@/test/render";
import { server } from "@/test/server";
import { LoginForm } from "./login-form";

const replace = vi.fn();
vi.mock("next/navigation", () => ({ useRouter: () => ({ replace }) }));

function submit(email = "alice@example.com", password = "correct-horse-battery") {
  fireEvent.change(screen.getByLabelText("E-mail"), { target: { value: email } });
  fireEvent.change(screen.getByLabelText("Password"), { target: { value: password } });
  fireEvent.click(screen.getByRole("button", { name: "Sign in" }));
}

function problem(status: number, headers: Record<string, string> = {}) {
  return HttpResponse.json(
    { status, detail: "from the API" },
    { status, headers: { "Content-Type": "application/problem+json", ...headers } },
  );
}

describe("LoginForm", () => {
  beforeEach(() => replace.mockReset());

  it("sends the credentials and opens the documents", async () => {
    let body: unknown;
    server.use(
      http.post("*/api/v1/auth/login", async ({ request }) => {
        body = await request.json();

        return new HttpResponse(null, { status: 204 });
      }),
    );
    const { queryClient } = renderWithQuery(<LoginForm />);
    // Data left by whoever used this tab before.
    queryClient.setQueryData(["me"], { email: "bob@example.com" });

    submit();

    await vi.waitFor(() => expect(replace).toHaveBeenCalledWith("/documents"));
    expect(body).toEqual({ email: "alice@example.com", password: "correct-horse-battery" });
    expect(queryClient.getQueryData(["me"])).toBeUndefined();
  });

  it("says when the e-mail or password is wrong", async () => {
    server.use(http.post("*/api/v1/auth/login", () => problem(401)));
    renderWithQuery(<LoginForm />);

    submit();

    expect(await screen.findByRole("alert")).toHaveTextContent("Wrong e-mail or password.");
    expect(replace).not.toHaveBeenCalled();
  });

  it("says how long to wait after too many attempts", async () => {
    server.use(http.post("*/api/v1/auth/login", () => problem(429, { "Retry-After": "90" })));
    renderWithQuery(<LoginForm />);

    submit();

    expect(await screen.findByRole("alert")).toHaveTextContent("Too many attempts. Try again in 2 minutes.");
  });

  it("disables the button while waiting", async () => {
    server.use(http.post("*/api/v1/auth/login", () => new Promise<never>(() => {})));
    renderWithQuery(<LoginForm />);

    submit();

    expect(await screen.findByRole("button", { name: "Signing in…" })).toBeDisabled();
  });
});
