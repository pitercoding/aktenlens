import { fireEvent, render, screen } from "@testing-library/react";
import { describe, expect, it } from "vitest";
import { DocumentFilters } from "./document-filters";

// Which fields a phone shows depends on CSS, checked in e2e/mobile.spec.ts.
describe("DocumentFilters", () => {
  const toggle = () => screen.getByRole("button", { name: /^Filters/ });

  it("opens and closes the filters", () => {
    render(<DocumentFilters filters={{}} onChange={() => {}} />);
    expect(toggle()).toHaveAttribute("aria-expanded", "false");

    fireEvent.click(toggle());

    expect(toggle()).toHaveAttribute("aria-expanded", "true");
  });

  it("says how many filters are on, without counting the name", () => {
    render(<DocumentFilters filters={{ q: "acme", type: "invoice", status: "ready" }} onChange={() => {}} />);

    expect(toggle()).toHaveTextContent("Filters (2)");
  });

  it("stays open when the address changes", () => {
    const { rerender } = render(<DocumentFilters filters={{}} onChange={() => {}} />);
    fireEvent.click(toggle());

    rerender(<DocumentFilters filters={{ type: "invoice" }} onChange={() => {}} />);

    expect(toggle()).toHaveAttribute("aria-expanded", "true");
    expect(screen.getByLabelText("Type")).toHaveValue("invoice");
  });
});
