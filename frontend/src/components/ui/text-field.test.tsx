import { fireEvent, render, screen } from "@testing-library/react";
import { describe, expect, it } from "vitest";
import { TextField } from "./text-field";

describe("TextField", () => {
  it("shows and hides a password", () => {
    render(<TextField label="Password" type="password" />);
    const input = screen.getByLabelText("Password");

    fireEvent.click(screen.getByRole("button", { name: "Show password" }));
    expect(input).toHaveAttribute("type", "text");

    fireEvent.click(screen.getByRole("button", { name: "Hide password" }));
    expect(input).toHaveAttribute("type", "password");
  });

  it("has no such button on other fields", () => {
    render(<TextField label="E-mail" type="email" />);

    expect(screen.queryByRole("button")).not.toBeInTheDocument();
  });
});
