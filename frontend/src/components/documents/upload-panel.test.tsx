import { fireEvent, screen } from "@testing-library/react";
import { http, HttpResponse } from "msw";
import { describe, expect, it, vi } from "vitest";
import { renderWithQuery } from "@/test/render";
import { server } from "@/test/server";
import { UploadPanel } from "./upload-panel";

const pdf = (name = "contract.pdf") => new File(["%PDF-1.4"], name, { type: "application/pdf" });

function uploadAnswers(status: number, detail?: string) {
  const calls: string[] = [];
  server.use(
    http.post("*/api/v1/documents", ({ request }) => {
      calls.push(request.headers.get("Content-Type") ?? "");

      return HttpResponse.json(
        { status, detail },
        { status, headers: status >= 400 ? { "Content-Type": "application/problem+json" } : {} },
      );
    }),
  );

  return calls;
}

const choose = (...files: File[]) => fireEvent.change(screen.getByLabelText("Upload PDF"), { target: { files } });

describe("UploadPanel", () => {
  it("sends the chosen file and refreshes the list", async () => {
    const calls = uploadAnswers(202);
    const { queryClient } = renderWithQuery(<UploadPanel />);
    const invalidate = vi.spyOn(queryClient, "invalidateQueries");

    choose(pdf());

    expect(await screen.findByRole("status")).toHaveTextContent("contract.pdf was uploaded.");
    expect(calls).toHaveLength(1);
    expect(calls[0]).toMatch(/^multipart\/form-data/);
    expect(invalidate).toHaveBeenCalledWith({ queryKey: ["documents"] });
  });

  it("accepts a file dropped on it", async () => {
    const calls = uploadAnswers(202);
    renderWithQuery(<UploadPanel />);

    fireEvent.drop(screen.getByRole("group", { name: "Upload" }), { dataTransfer: { files: [pdf()] } });

    await screen.findByRole("status");
    expect(calls).toHaveLength(1);
  });

  it("does not send a file that is not a PDF, nor several at once", async () => {
    const calls = uploadAnswers(202);
    renderWithQuery(<UploadPanel />);

    choose(new File(["x"], "photo.png", { type: "image/png" }));
    expect(screen.getByRole("alert")).toHaveTextContent("Only PDF files are accepted.");

    choose(pdf("a.pdf"), pdf("b.pdf"));
    expect(screen.getByRole("alert")).toHaveTextContent("Upload one file at a time.");
    expect(calls).toHaveLength(0);
  });

  it.each([
    [409, "this file was already uploaded", "This file was already uploaded."],
    [409, "a company can keep at most 50 documents, delete one first", "A company can keep at most 50 documents, delete one first."],
    [429, "too many uploads, try again in a moment", "Too many uploads, try again in a moment."],
  ])("shows what the API says on a %i answer", async (status, detail, message) => {
    uploadAnswers(status, detail);
    renderWithQuery(<UploadPanel />);

    choose(pdf());

    expect(await screen.findByRole("alert")).toHaveTextContent(message);
  });

  it.each([
    [413, "The file is larger than 10 MB."],
    [415, "Only PDF files are accepted."],
  ])("explains a %i answer", async (status, message) => {
    uploadAnswers(status);
    renderWithQuery(<UploadPanel />);

    choose(pdf());

    expect(await screen.findByRole("alert")).toHaveTextContent(message);
  });
});
