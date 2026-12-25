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

// A day ("2027-12-31") has no time zone. Reading it as UTC and writing it as
// UTC keeps it the same day everywhere.
const dayFormat = new Intl.DateTimeFormat("en-GB", {
  day: "numeric",
  month: "short",
  year: "numeric",
  timeZone: "UTC",
});

export function formatDay(day: string): string {
  return dayFormat.format(new Date(`${day}T00:00:00Z`));
}

export function formatAmount(cents: number, currency: string): string {
  return new Intl.NumberFormat("en-IE", { style: "currency", currency }).format(cents / 100);
}

/** sentence writes the short lower-case messages of the API as a sentence. */
export function sentence(message: string): string {
  const text = message.charAt(0).toUpperCase() + message.slice(1);

  return text.endsWith(".") ? text : `${text}.`;
}
