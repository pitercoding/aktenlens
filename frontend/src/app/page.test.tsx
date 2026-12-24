import { render, screen } from "@testing-library/react";
import { describe, expect, it } from "vitest";
import Home from "./page";

describe("home page", () => {
  it("shows the product name as the main heading", () => {
    render(<Home />);

    expect(screen.getByRole("heading", { level: 1, name: "Aktenlens" })).toBeInTheDocument();
  });

  it("links to the sign-in and register pages", () => {
    render(<Home />);

    expect(screen.getByRole("link", { name: "Sign in" })).toHaveAttribute("href", "/login");
    expect(screen.getByRole("link", { name: "Create account" })).toHaveAttribute("href", "/register");
  });

  it("warns visitors to upload only fictitious documents", () => {
    render(<Home />);

    expect(screen.getByText(/only fictitious documents/i)).toBeInTheDocument();
  });
});
