import { render, screen } from "@testing-library/react";
import { existsSync, readFileSync, statSync } from "node:fs";
import { join } from "node:path";
import { describe, expect, it } from "vitest";
import { SAMPLES, SampleFiles } from "./sample-files";

const onDisk = (href: string) => join(process.cwd(), "public", href);

describe("SampleFiles", () => {
  it("offers three sample PDFs to download", () => {
    render(<SampleFiles />);

    const links = screen.getAllByRole("link");
    expect(links).toHaveLength(3);
    for (const link of links) expect(link).toHaveAttribute("download");
  });

  it("links only to small PDF files that exist", () => {
    for (const sample of SAMPLES) {
      expect(existsSync(onDisk(sample.href)), sample.href).toBe(true);
      expect(readFileSync(onDisk(sample.href)).subarray(0, 5).toString()).toBe("%PDF-");
      expect(statSync(onDisk(sample.href)).size).toBeLessThan(20_000);
    }
  });
});
