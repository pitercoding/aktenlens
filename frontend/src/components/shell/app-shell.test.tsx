import { fireEvent, screen, within } from "@testing-library/react";
import { http, HttpResponse } from "msw";
import { beforeEach, describe, expect, it, vi } from "vitest";
import { renderWithQuery } from "@/test/render";
import { server } from "@/test/server";
import { AppShell } from "./app-shell";

const router = { replace: vi.fn() };
vi.mock("next/navigation", () => ({
  useRouter: () => router,
  usePathname: () => "/documents",
}));

function signedInAs(role: "owner" | "admin" | "member") {
  server.use(
    http.get("*/api/v1/me", () =>
      HttpResponse.json({ user_id: "u1", tenant_id: "t1", email: "alice@example.com", role }),
    ),
  );
}

function problem(status: number) {
  return HttpResponse.json({ status }, { status, headers: { "Content-Type": "application/problem+json" } });
}

function renderShell() {
  return renderWithQuery(
    <AppShell>
      <p>Secret page</p>
    </AppShell>,
  );
}

describe("AppShell", () => {
  beforeEach(() => router.replace.mockReset());

  it("shows the page, the menu and who is signed in", async () => {
    signedInAs("owner");
    renderShell();

    expect(await screen.findByText("Secret page")).toBeInTheDocument();
    expect(screen.getByText("alice@example.com")).toBeInTheDocument();
    expect(screen.getByRole("link", { name: "Documents" })).toHaveAttribute("aria-current", "page");
    expect(screen.getByRole("link", { name: "Ask" })).not.toHaveAttribute("aria-current");
    expect(screen.getByRole("link", { name: "Members" })).toHaveAttribute("href", "/members");
  });

  it("hides the members link from a plain member", async () => {
    signedInAs("member");
    renderShell();

    await screen.findByText("Secret page");
    expect(screen.queryByRole("link", { name: "Members" })).not.toBeInTheDocument();
  });

  it("sends a visitor without a session to sign in, showing nothing", async () => {
    server.use(http.get("*/api/v1/me", () => problem(401)));
    renderShell();

    await vi.waitFor(() => expect(router.replace).toHaveBeenCalledWith("/login"));
    expect(screen.queryByText("Secret page")).not.toBeInTheDocument();
  });

  it("offers to try again when the server fails", async () => {
    server.use(http.get("*/api/v1/me", () => problem(500)));
    renderShell();

    expect(await screen.findByRole("alert")).toBeInTheDocument();
    expect(router.replace).not.toHaveBeenCalled();

    signedInAs("owner");
    fireEvent.click(screen.getByRole("button", { name: "Try again" }));

    expect(await screen.findByText("Secret page")).toBeInTheDocument();
  });

  it("signs out, forgetting the data of the account", async () => {
    signedInAs("owner");
    server.use(http.post("*/api/v1/auth/logout", () => new HttpResponse(null, { status: 204 })));
    const { queryClient } = renderShell();
    await screen.findByText("Secret page");
    queryClient.setQueryData(["documents"], ["contract.pdf"]);

    fireEvent.click(screen.getByRole("button", { name: "Sign out" }));

    await vi.waitFor(() => expect(router.replace).toHaveBeenCalledWith("/login"));
    expect(queryClient.getQueryData(["documents"])).toBeUndefined();
  });

  it("stays and warns when signing out fails", async () => {
    signedInAs("owner");
    server.use(http.post("*/api/v1/auth/logout", () => problem(500)));
    renderShell();
    await screen.findByText("Secret page");

    fireEvent.click(screen.getByRole("button", { name: "Sign out" }));

    expect(await screen.findByRole("alert")).toHaveTextContent("You are still signed in.");
    expect(router.replace).not.toHaveBeenCalled();
  });

  it("opens the menu on a small screen and closes it after a choice", async () => {
    signedInAs("owner");
    renderShell();
    await screen.findByText("Secret page");

    fireEvent.click(screen.getByRole("button", { name: "Open menu" }));
    const drawer = screen.getByRole("dialog", { name: "Menu" });
    fireEvent.click(within(drawer).getByRole("link", { name: "Ask" }));

    expect(screen.queryByRole("dialog")).not.toBeInTheDocument();
  });
});
