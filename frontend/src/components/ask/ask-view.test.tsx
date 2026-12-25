import { fireEvent, screen } from "@testing-library/react";
import { http, HttpResponse } from "msw";
import { describe, expect, it } from "vitest";
import type { AskResponse } from "@/lib/api/types";
import { renderWithQuery } from "@/test/render";
import { server } from "@/test/server";
import { AskView } from "./ask-view";

const answered: AskResponse = {
  answered: true,
  answer: "The contract ends on 31 December 2027.",
  citations: [
    { document_id: "d1", filename: "contract.pdf", excerpt: "This agreement ends on <b>31 December 2027</b>." },
  ],
};

function answers(body: object, status = 200) {
  const questions: unknown[] = [];
  server.use(
    http.post("*/api/v1/ask", async ({ request }) => {
      questions.push(await request.json());

      return HttpResponse.json(body, {
        status,
        headers: status >= 400 ? { "Content-Type": "application/problem+json" } : {},
      });
    }),
  );

  return questions;
}

function ask(question = "When does the contract end?") {
  fireEvent.change(screen.getByLabelText("Your question"), { target: { value: question } });
  fireEvent.click(screen.getByRole("button", { name: "Ask" }));
}

describe("AskView", () => {
  it("shows the answer with its sources", async () => {
    const questions = answers(answered);
    renderWithQuery(<AskView />);

    ask("  When does the contract end?  ");

    expect(await screen.findByText("The contract ends on 31 December 2027.")).toBeInTheDocument();
    expect(screen.getByRole("link", { name: "contract.pdf" })).toHaveAttribute("href", "/documents/d1");
    expect(screen.getByText(/check it against the sources/)).toBeInTheDocument();
    expect(questions).toEqual([{ question: "When does the contract end?" }]);
  });

  it("shows excerpts as text, never as HTML", async () => {
    answers(answered);
    const { container } = renderWithQuery(<AskView />);

    ask();

    expect(await screen.findByText("This agreement ends on <b>31 December 2027</b>.")).toBeInTheDocument();
    expect(container.querySelector("blockquote b")).toBeNull();
  });

  it("says when the documents do not answer", async () => {
    answers({ answered: false, answer: "", citations: [] });
    renderWithQuery(<AskView />);

    ask();

    expect(await screen.findByText(/Your documents do not say/)).toBeInTheDocument();
  });

  it("sends nothing while the question is blank", () => {
    renderWithQuery(<AskView />);

    fireEvent.change(screen.getByLabelText("Your question"), { target: { value: "   " } });

    expect(screen.getByRole("button", { name: "Ask" })).toBeDisabled();
  });

  it("sends with Enter and keeps Shift+Enter for a new line", async () => {
    const questions = answers(answered);
    renderWithQuery(<AskView />);
    const box = screen.getByLabelText("Your question");
    fireEvent.change(box, { target: { value: "When?" } });

    fireEvent.keyDown(box, { key: "Enter", shiftKey: true });
    fireEvent.keyDown(box, { key: "Enter" });

    await screen.findByText(answered.answer);
    expect(questions).toHaveLength(1);
  });

  it("counts the characters", () => {
    renderWithQuery(<AskView />);

    fireEvent.change(screen.getByLabelText("Your question"), { target: { value: "abc" } });

    expect(screen.getByText("3 / 500")).toBeInTheDocument();
  });

  it.each([
    [429, "the daily limit of questions was reached", "The daily limit of questions was reached."],
    [503, "the AI is not available, try again later", "The AI is not available, try again later."],
  ])("explains a %i answer and keeps the question", async (status, detail, message) => {
    answers({ status, detail }, status);
    renderWithQuery(<AskView />);

    ask("When?");

    expect(await screen.findByRole("alert")).toHaveTextContent(message);
    expect(screen.getByLabelText("Your question")).toHaveValue("When?");
  });
});
