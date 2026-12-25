// The same limits as the API. Checking here only saves a useless upload: the
// API reads the content and decides.
export const MAX_FILE_BYTES = 10 * 1024 * 1024;

export const NOT_PDF = "Only PDF files are accepted.";
export const TOO_LARGE = "The file is larger than 10 MB.";

/** checkFile returns why the file cannot be sent, or null. */
export function checkFile(file: { name: string; type: string; size: number }): string | null {
  if (file.type !== "application/pdf" && !file.name.toLowerCase().endsWith(".pdf")) return NOT_PDF;
  if (file.size === 0) return "The file is empty.";
  if (file.size > MAX_FILE_BYTES) return TOO_LARGE;

  return null;
}
