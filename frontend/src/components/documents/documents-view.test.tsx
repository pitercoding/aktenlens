import { fireEvent, screen, within } from "@testing-library/react";
import { http, HttpResponse } from "msw";
import { beforeEach, describe, expect, it, vi } from "vitest";
import type { Document, DocumentStatus } from "@/lib/api/types";
import { renderWithQuery } from "@/test/render";
import { server } from "@/test/server";
import { DocumentsView, pollInterval } from "./documents-view";

const router = { replace: vi.fn() };
let address = "";
vi.mock("next/navigation", () => ({
  useRouter: () => router,
  useSearchParams: () => new URLSearchParams(address),
}));

function doc(id: string, filename: string, status: DocumentStatus = "ready"): Document {
  return {
    id,
    filename,
    status,
    size_bytes: 84_000,
    sha256: "0".repeat(64),
    uploaded_by: "u1",
    created_at: "2026-12-01T10:00:00Z",
  };
}

function signedInAs(role: "owner" | "member") {
  server.use(
    http.get("*/api/v1/me", () =>
      HttpResponse.json({ user_id: "u1", tenant_id: "t1", email: "alice@example.com", role }),
    ),
  );
}

// listReturns answers the list and records the query string of each call.
function listReturns(answer: (params: URLSearchParams) => { items: Document[]; next_cursor: string | null }) {
  const calls: string[] = [];
  server.use(
    http.get("*/api/v1/documents", ({ request }) => {
      const params = new URL(request.url).searchParams;
      calls.push(params.toString());

      return HttpResponse.json(answer(params));
    }),
  );

  return calls;
}

describe("DocumentsView", () => {
  beforeEach(() => {
    router.replace.mockReset();
    address = "";
    signedInAs("owner");
  });

  it("lists name, status, size and date", async () => {
    listReturns(() => ({ items: [doc("1", "contract.pdf")], next_cursor: null }));
    renderWithQuery(<DocumentsView />);

    const row = await screen.findByRole("row", { name: /contract\.pdf/ });

    expect(row).toHaveTextContent("Ready");
    expect(row).toHaveTextContent("82 KB");
    expect(row).toHaveTextContent("1 Dec 2026");
    expect(screen.getByRole("link", { name: "contract.pdf" })).toHaveAttribute("href", "/documents/1");
    expect(screen.queryByRole("button", { name: "Load more" })).not.toBeInTheDocument();
  });

  it("loads the next page with the cursor, keeping the previous one", async () => {
    address = "status=ready";
    const calls = listReturns((params) =>
      params.get("cursor")
        ? { items: [doc("2", "second.pdf")], next_cursor: null }
        : { items: [doc("1", "first.pdf")], next_cursor: "abc" },
    );
    renderWithQuery(<DocumentsView />);

    fireEvent.click(await screen.findByRole("button", { name: "Load more" }));

    expect(await screen.findByText("second.pdf")).toBeInTheDocument();
    expect(screen.getByText("first.pdf")).toBeInTheDocument();
    expect(calls).toEqual(["status=ready", "status=ready&cursor=abc"]);
  });

  it("puts the chosen filters in the address", async () => {
    listReturns(() => ({ items: [], next_cursor: null }));
    renderWithQuery(<DocumentsView />);

    fireEvent.change(screen.getByLabelText("Search by name"), { target: { value: "acme" } });
    fireEvent.change(screen.getByLabelText("Type"), { target: { value: "invoice" } });

    expect(router.replace).toHaveBeenLastCalledWith("/documents?q=acme&type=invoice", { scroll: false });
  });

  it("tells an empty account apart from filters with no match", async () => {
    listReturns(() => ({ items: [], next_cursor: null }));
    const first = renderWithQuery(<DocumentsView />);
    expect(await screen.findByText("You have no documents yet.")).toBeInTheDocument();
    first.unmount();

    address = "q=zzz";
    renderWithQuery(<DocumentsView />);
    expect(await screen.findByText("No document matches these filters.")).toBeInTheDocument();
    fireEvent.click(screen.getByRole("button", { name: "Clear filters" }));
    expect(router.replace).toHaveBeenLastCalledWith("/documents", { scroll: false });
  });

  it("offers to try again after a failure", async () => {
    server.use(http.get("*/api/v1/documents", () => new HttpResponse(null, { status: 500 })));
    renderWithQuery(<DocumentsView />);
    expect(await screen.findByRole("alert")).toBeInTheDocument();

    listReturns(() => ({ items: [doc("1", "contract.pdf")], next_cursor: null }));
    fireEvent.click(screen.getByRole("button", { name: "Try again" }));

    expect(await screen.findByText("contract.pdf")).toBeInTheDocument();
  });

  it("lets a member delete only their own documents", async () => {
    signedInAs("member");
    listReturns(() => ({
      items: [doc("1", "mine.pdf"), { ...doc("2", "theirs.pdf"), uploaded_by: "u2" }],
      next_cursor: null,
    }));
    renderWithQuery(<DocumentsView />);

    expect(await screen.findByRole("button", { name: "Delete mine.pdf" })).toBeInTheDocument();
    expect(screen.queryByRole("button", { name: "Delete theirs.pdf" })).not.toBeInTheDocument();
  });

  it("deletes only after a confirmation", async () => {
    let items = [doc("1", "contract.pdf")];
    const deleted: string[] = [];
    listReturns(() => ({ items, next_cursor: null }));
    server.use(
      http.delete("*/api/v1/documents/:id", ({ params }) => {
        deleted.push(String(params.id));
        items = [];

        return new HttpResponse(null, { status: 204 });
      }),
    );
    renderWithQuery(<DocumentsView />);

    fireEvent.click(await screen.findByRole("button", { name: "Delete contract.pdf" }));
    fireEvent.click(within(screen.getByRole("dialog")).getByRole("button", { name: "Cancel" }));
    expect(screen.queryByRole("dialog")).not.toBeInTheDocument();
    expect(deleted).toEqual([]);

    fireEvent.click(screen.getByRole("button", { name: "Delete contract.pdf" }));
    fireEvent.click(within(screen.getByRole("dialog")).getByRole("button", { name: "Delete" }));

    expect(await screen.findByText("You have no documents yet.")).toBeInTheDocument();
    expect(screen.queryByRole("dialog")).not.toBeInTheDocument();
    expect(deleted).toEqual(["1"]);
  });

  it("keeps the confirmation open when deleting fails", async () => {
    listReturns(() => ({ items: [doc("1", "contract.pdf")], next_cursor: null }));
    server.use(http.delete("*/api/v1/documents/:id", () => new HttpResponse(null, { status: 500 })));
    renderWithQuery(<DocumentsView />);

    fireEvent.click(await screen.findByRole("button", { name: "Delete contract.pdf" }));
    fireEvent.click(within(screen.getByRole("dialog")).getByRole("button", { name: "Delete" }));

    expect(await within(screen.getByRole("dialog")).findByRole("alert")).toBeInTheDocument();
  });

  it("asks again only while some document is still being processed", () => {
    const page = (status: DocumentStatus) => ({ items: [doc("1", "a.pdf", status)], next_cursor: null });

    expect(pollInterval([page("uploaded")])).toBe(3000);
    expect(pollInterval([page("ready"), page("analyzed")])).toBe(3000);
    expect(pollInterval([page("ready"), page("failed")])).toBe(false);
    expect(pollInterval(undefined)).toBe(false);
  });
});
