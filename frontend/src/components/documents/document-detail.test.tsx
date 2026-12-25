import { fireEvent, screen, within } from "@testing-library/react";
import { http, HttpResponse } from "msw";
import { beforeEach, describe, expect, it, vi } from "vitest";
import type { DocumentDetail as Detail, Extraction } from "@/lib/api/types";
import { openDownload } from "@/lib/open-download";
import { renderWithQuery } from "@/test/render";
import { server } from "@/test/server";
import { DocumentDetail } from "./document-detail";

const router = { replace: vi.fn() };
vi.mock("next/navigation", () => ({ useRouter: () => router }));
vi.mock("@/lib/open-download", () => ({ openDownload: vi.fn() }));

const extraction: Extraction = {
  doc_type: "contract",
  parties: ["Acme GmbH", "<img src=x onerror=alert(1)>"],
  amount_cents: 1_250_000,
  currency: "EUR",
  start_date: null,
  end_date: "2027-12-31",
  notice_period_days: 90,
  model: "fake",
  created_at: "2026-12-01T10:00:00Z",
};

function detail(changes: Partial<Detail> = {}): Detail {
  return {
    id: "d1",
    filename: "contract.pdf",
    status: "ready",
    size_bytes: 84_000,
    sha256: "0".repeat(64),
    uploaded_by: "u1",
    created_at: "2026-12-01T10:00:00Z",
    extraction,
    ...changes,
  };
}

function problem(status: number, detailText: string) {
  return HttpResponse.json(
    { status, detail: detailText },
    { status, headers: { "Content-Type": "application/problem+json" } },
  );
}

function api(document: Detail, role: "owner" | "member" = "owner") {
  server.use(
    http.get("*/api/v1/me", () =>
      HttpResponse.json({ user_id: "u1", tenant_id: "t1", email: "alice@example.com", role }),
    ),
    http.get("*/api/v1/documents/d1", () => HttpResponse.json(document)),
  );
}

// The value written next to a label of the list of fields.
const field = (label: string) => screen.getByText(label, { selector: "dt" }).nextElementSibling;

describe("DocumentDetail", () => {
  beforeEach(() => {
    router.replace.mockReset();
    vi.mocked(openDownload).mockReset();
  });

  it("shows what the AI found", async () => {
    api(detail());
    renderWithQuery(<DocumentDetail id="d1" />);

    expect(await screen.findByRole("heading", { name: "contract.pdf" })).toBeInTheDocument();
    expect(field("Type")).toHaveTextContent("Contract");
    expect(field("Amount")).toHaveTextContent("€12,500.00");
    expect(field("Starts")).toHaveTextContent("Not stated");
    expect(field("Ends")).toHaveTextContent("31 Dec 2027");
    expect(field("Notice period")).toHaveTextContent("90 days");
  });

  it("shows extracted text as text, never as HTML", async () => {
    api(detail());
    const { container } = renderWithQuery(<DocumentDetail id="d1" />);

    expect(await screen.findByText("<img src=x onerror=alert(1)>")).toBeInTheDocument();
    expect(container.querySelector("img")).toBeNull();
  });

  it.each([
    ["uploaded", "still being processed"],
    ["failed", "could not be processed"],
  ] as const)("explains a %s document with no data", async (status, text) => {
    api(detail({ status, extraction: null }));
    renderWithQuery(<DocumentDetail id="d1" />);

    expect(await screen.findByText(new RegExp(text))).toBeInTheDocument();
  });

  it("says when the document does not exist", async () => {
    server.use(
      http.get("*/api/v1/me", () => problem(401, "x")),
      http.get("*/api/v1/documents/d1", () => problem(404, "document not found")),
    );
    renderWithQuery(<DocumentDetail id="d1" />);

    expect(await screen.findByText("This document does not exist.")).toBeInTheDocument();
    expect(screen.getByRole("link", { name: "Back to documents" })).toHaveAttribute("href", "/documents");
  });

  it("asks for a fresh link and downloads the file", async () => {
    api(detail());
    server.use(
      http.get("*/api/v1/documents/d1/download", () =>
        HttpResponse.json({ url: "https://files.example.com/x?sig=1", expires_at: "2026-12-01T10:02:00Z" }),
      ),
    );
    renderWithQuery(<DocumentDetail id="d1" />);

    fireEvent.click(await screen.findByRole("button", { name: "Download" }));

    await vi.waitFor(() => expect(openDownload).toHaveBeenCalledWith("https://files.example.com/x?sig=1"));
  });

  it("shows why a download is not possible", async () => {
    api(detail());
    server.use(
      http.get("*/api/v1/documents/d1/download", () => problem(501, "downloads are not available on this server")),
    );
    renderWithQuery(<DocumentDetail id="d1" />);

    fireEvent.click(await screen.findByRole("button", { name: "Download" }));

    expect(await screen.findByRole("alert")).toHaveTextContent("downloads are not available on this server");
    expect(openDownload).not.toHaveBeenCalled();
  });

  it("lets an owner reprocess a failed document", async () => {
    api(detail({ status: "failed", extraction: null }));
    let calls = 0;
    server.use(
      http.post("*/api/v1/documents/d1/reprocess", () => {
        calls++;
        api(detail({ status: "uploaded", extraction: null }));

        return HttpResponse.json({}, { status: 202 });
      }),
    );
    renderWithQuery(<DocumentDetail id="d1" />);

    fireEvent.click(await screen.findByRole("button", { name: "Process again" }));

    expect(await screen.findByText(/still being processed/)).toBeInTheDocument();
    expect(calls).toBe(1);
  });

  it.each([
    ["a member", detail({ status: "failed", extraction: null }), "member" as const],
    ["a ready document", detail(), "owner" as const],
  ])("offers no reprocessing to %s", async (_, document, role) => {
    api(document, role);
    renderWithQuery(<DocumentDetail id="d1" />);

    await screen.findByRole("button", { name: "Delete" });
    expect(screen.queryByRole("button", { name: "Process again" })).not.toBeInTheDocument();
  });

  it("goes back to the list after deleting", async () => {
    api(detail());
    server.use(http.delete("*/api/v1/documents/d1", () => new HttpResponse(null, { status: 204 })));
    renderWithQuery(<DocumentDetail id="d1" />);

    fireEvent.click(await screen.findByRole("button", { name: "Delete" }));
    fireEvent.click(within(screen.getByRole("dialog")).getByRole("button", { name: "Delete" }));

    await vi.waitFor(() => expect(router.replace).toHaveBeenCalledWith("/documents"));
  });
});
