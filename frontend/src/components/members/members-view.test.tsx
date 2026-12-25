import { fireEvent, screen } from "@testing-library/react";
import { http, HttpResponse } from "msw";
import { describe, expect, it } from "vitest";
import type { Member, Role } from "@/lib/api/types";
import { renderWithQuery } from "@/test/render";
import { server } from "@/test/server";
import { MembersView } from "./members-view";

const person = (email: string, role: Role = "member"): Member => ({
  user_id: email,
  email,
  role,
  joined_at: "2026-12-01T10:00:00Z",
});

function signedInAs(role: Role) {
  server.use(
    http.get("*/api/v1/me", () =>
      HttpResponse.json({ user_id: "u1", tenant_id: "t1", email: "alice@example.com", role }),
    ),
  );
}

// Two pages, and a record of what was asked.
function members() {
  const calls: string[] = [];
  server.use(
    http.get("*/api/v1/members", ({ request }) => {
      const params = new URL(request.url).searchParams;
      calls.push(params.toString());

      return HttpResponse.json(
        params.get("cursor")
          ? { members: [person("eleven@example.com")], next_cursor: null }
          : { members: [person("alice@example.com", "owner")], next_cursor: "abc" },
      );
    }),
  );

  return calls;
}

function addAnswers(status: number, body: object = {}) {
  const sent: unknown[] = [];
  server.use(
    http.post("*/api/v1/members", async ({ request }) => {
      sent.push(await request.json());

      return HttpResponse.json(body, {
        status,
        headers: status >= 400 ? { "Content-Type": "application/problem+json" } : {},
      });
    }),
  );

  return sent;
}

async function fillForm(role = "member") {
  fireEvent.click(await screen.findByRole("button", { name: "Add member" }));
  fireEvent.change(screen.getByLabelText("E-mail"), { target: { value: "carol@example.com" } });
  fireEvent.change(screen.getByLabelText("Initial password"), { target: { value: "correct-horse-battery" } });
  fireEvent.change(screen.getByLabelText("Role"), { target: { value: role } });
  fireEvent.click(screen.getByRole("button", { name: "Add" }));
}

describe("MembersView", () => {
  it("lists e-mail, role and date", async () => {
    signedInAs("owner");
    members();
    renderWithQuery(<MembersView />);

    const row = await screen.findByRole("row", { name: /alice@example\.com/ });

    expect(row).toHaveTextContent("Owner");
    expect(row).toHaveTextContent("1 Dec 2026");
  });

  it("goes to the next page and back", async () => {
    signedInAs("owner");
    const calls = members();
    renderWithQuery(<MembersView />);
    await screen.findByText("alice@example.com");
    expect(screen.getByRole("button", { name: "Previous" })).toBeDisabled();

    fireEvent.click(screen.getByRole("button", { name: "Next" }));
    expect(await screen.findByText("eleven@example.com")).toBeInTheDocument();
    expect(screen.getByText("Page 2")).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "Next" })).toBeDisabled();

    fireEvent.click(screen.getByRole("button", { name: "Previous" }));
    expect(await screen.findByText("alice@example.com")).toBeInTheDocument();
    expect(calls.slice(0, 2)).toEqual(["limit=10", "limit=10&cursor=abc"]);
  });

  it("adds a member and says to hand over the password", async () => {
    signedInAs("owner");
    members();
    const sent = addAnswers(201, person("carol@example.com", "admin"));
    renderWithQuery(<MembersView />);

    await fillForm("admin");

    expect(await screen.findByRole("status")).toHaveTextContent("carol@example.com was added.");
    expect(sent).toEqual([{ email: "carol@example.com", password: "correct-horse-battery", role: "admin" }]);
    expect(screen.queryByLabelText("Initial password")).not.toBeInTheDocument();
  });

  it("offers the admin role only to the owner", async () => {
    signedInAs("admin");
    members();
    renderWithQuery(<MembersView />);

    fireEvent.click(await screen.findByRole("button", { name: "Add member" }));

    expect(screen.queryByRole("option", { name: "Admin" })).not.toBeInTheDocument();
    expect(screen.getByRole("option", { name: "Member" })).toBeInTheDocument();
  });

  it.each(["an account with this e-mail already exists", "a company can have at most 50 members"])(
    "keeps the form and shows the reason: %s",
    async (detail) => {
      signedInAs("owner");
      members();
      addAnswers(409, { status: 409, detail });
      renderWithQuery(<MembersView />);

      await fillForm();

      expect(await screen.findByRole("alert")).toHaveTextContent(new RegExp(detail, "i"));
      expect(screen.getByLabelText("E-mail")).toHaveValue("carol@example.com");
    },
  );

  it("shows the message of an invalid field next to it", async () => {
    signedInAs("owner");
    members();
    addAnswers(422, { status: 422, errors: { email: "is not a valid e-mail address" } });
    renderWithQuery(<MembersView />);

    await fillForm();

    await screen.findByRole("alert");
    expect(screen.getByLabelText("E-mail")).toHaveAccessibleDescription("is not a valid e-mail address");
  });

  it("does not ask for the list on behalf of a plain member", async () => {
    signedInAs("member");
    // No fake answer for /members: a request would fail the test.
    renderWithQuery(<MembersView />);

    expect(await screen.findByText("Only owners and admins can manage members.")).toBeInTheDocument();
  });
});
