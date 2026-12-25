import { describe, expect, it } from "vitest";
import { checkFile, MAX_FILE_BYTES } from "./check-file";

const file = (name: string, type: string, size = 100) => ({ name, type, size });

describe("checkFile", () => {
  it("accepts a PDF up to 10 MiB, even when the system gives no type", () => {
    expect(checkFile(file("a.pdf", "application/pdf", MAX_FILE_BYTES))).toBeNull();
    expect(checkFile(file("A.PDF", ""))).toBeNull();
  });

  it("refuses what the API would refuse, before sending it", () => {
    expect(checkFile(file("a.png", "image/png"))).toBe("Only PDF files are accepted.");
    expect(checkFile(file("a.pdf", "application/pdf", MAX_FILE_BYTES + 1))).toBe("The file is larger than 10 MB.");
    expect(checkFile(file("a.pdf", "application/pdf", 0))).toBe("The file is empty.");
  });
});
