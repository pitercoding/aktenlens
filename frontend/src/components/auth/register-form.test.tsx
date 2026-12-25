import { fireEvent, screen } from "@testing-library/react";
import { http, HttpResponse } from "msw";
import { beforeEach, describe, expect, it, vi } from "vitest";
import { renderWithQuery } from "@/test/render";
import { server } from "@/test/server";
import { RegisterForm } from "./register-form";

const replace = vi.fn();
vi.mock("next/navigation", () => ({ useRouter: () => ({ replace }) }));

function submit() {
  fireEvent.change(screen.getByLabelText("Company name"), { target: { value: "Acme GmbH" } });
  fireEvent.change(screen.getByLabelText("E-mail"), { target: { value: "alice@example.com" } });
  fireEvent.change(screen.getByLabelText("Password"), { target: { value: "correct-horse-battery" } });
  fireEvent.click(screen.getByRole("button", { name: "Create account" }));
}

function problem(status: number, body: object = {}) {
  return HttpResponse.json(
    { status, ...body },
    { status, headers: { "Content-Type": "application/problem+json" } },
  );
}

describe("RegisterForm", () => {
  beforeEach(() => replace.mockReset());

  it("creates the account, signs in and opens the documents", async () => {
    const calls: unknown[] = [];
    server.use(
      http.post("*/api/v1/auth/register", async ({ request }) => {
        calls.push(await request.json());

        return HttpResponse.json({}, { status: 201 });
      }),
      http.post("*/api/v1/auth/login", async ({ request }) => {
        calls.push(await request.json());

        return new HttpResponse(null, { status: 204 });
      }),
    );
    renderWithQuery(<RegisterForm />);

    submit();

    await vi.waitFor(() => expect(replace).toHaveBeenCalledWith("/documents"));
    expect(calls).toEqual([
      { tenant_name: "Acme GmbH", email: "alice@example.com", password: "correct-horse-battery" },
      { email: "alice@example.com", password: "correct-horse-battery" },
    ]);
  });

  it("says when the e-mail already has an account", async () => {
    server.use(http.post("*/api/v1/auth/register", () => problem(409)));
    renderWithQuery(<RegisterForm />);

    submit();

    expect(await screen.findByRole("alert")).toHaveTextContent("An account with this e-mail already exists.");
  });

  it("shows the message of each invalid field next to it", async () => {
    server.use(
      http.post("*/api/v1/auth/register", () =>
        problem(422, { errors: { email: "is not a valid e-mail address" } }),
      ),
    );
    renderWithQuery(<RegisterForm />);

    submit();

    const email = screen.getByLabelText("E-mail");
    await vi.waitFor(() => expect(email).toHaveAttribute("aria-invalid", "true"));
    expect(email).toHaveAccessibleDescription("is not a valid e-mail address");
  });

  it("offers to sign in when only the automatic sign-in fails", async () => {
    server.use(
      http.post("*/api/v1/auth/register", () => HttpResponse.json({}, { status: 201 })),
      http.post("*/api/v1/auth/login", () => problem(429)),
    );
    renderWithQuery(<RegisterForm />);

    submit();

    expect(await screen.findByRole("status")).toHaveTextContent("Your account was created.");
    expect(screen.getByRole("link", { name: "Sign in to continue" })).toHaveAttribute("href", "/login");
    expect(replace).not.toHaveBeenCalled();
  });
});
