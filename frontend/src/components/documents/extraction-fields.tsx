import type { Extraction } from "@/lib/api/types";
import { TYPES } from "@/lib/documents/filters";
import { formatAmount, formatDay } from "@/lib/format";

// Everything here was read by a model from a stranger's document: React writes
// it as plain text. Never render it as HTML.
export function ExtractionFields({ extraction }: { extraction: Extraction }) {
  const { doc_type, parties, amount_cents, currency, start_date, end_date, notice_period_days } = extraction;

  const fields = [
    ["Type", TYPES[doc_type]],
    [
      "Parties",
      parties.length > 0 && (
        <ul>
          {parties.map((party, index) => (
            <li key={index} className="break-words">
              {party}
            </li>
          ))}
        </ul>
      ),
    ],
    ["Amount", amount_cents !== null && currency !== null && formatAmount(amount_cents, currency)],
    ["Starts", start_date && formatDay(start_date)],
    ["Ends", end_date && formatDay(end_date)],
    ["Notice period", notice_period_days !== null && `${notice_period_days} days`],
  ] as const;

  return (
    <section className="flex flex-col gap-3">
      <dl className="grid gap-x-8 gap-y-1 sm:grid-cols-[10rem_1fr] sm:gap-y-3">
        {fields.map(([label, value]) => (
          <div key={label} className="contents">
            <dt className="text-sm font-medium max-sm:mt-3">{label}</dt>
            <dd>{value || <span className="text-graphite/60">Not stated</span>}</dd>
          </div>
        ))}
      </dl>
      <p className="text-sm text-graphite/70">Read by AI: check the original before relying on it.</p>
    </section>
  );
}
