export function formatSize(bytes: number): string {
  if (bytes < 1024) return `${bytes} B`;
  if (bytes < 1024 * 1024) return `${Math.round(bytes / 1024)} KB`;

  return `${(bytes / (1024 * 1024)).toFixed(1)} MB`;
}

const dateFormat = new Intl.DateTimeFormat("en-GB", { day: "numeric", month: "short", year: "numeric" });

/** formatDate writes a timestamp as "1 Dec 2026", in the visitor's time zone. */
export function formatDate(timestamp: string): string {
  return dateFormat.format(new Date(timestamp));
}
