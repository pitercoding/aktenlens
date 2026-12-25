import Link from "next/link";
import type { AskResponse } from "@/lib/api/types";

// The answer comes from a model and the excerpts from a stranger's document:
// both are written as plain text, never as HTML or markdown.
export function Answer({ result }: { result: AskResponse }) {
  if (!result.answered) {
    return (
      <p className="rounded-2xl bg-linen p-5">
        Your documents do not say. Try other words, or check that the document is ready.
      </p>
    );
  }

  return (
    <article className="flex flex-col gap-5 rounded-2xl bg-linen p-5">
      <p className="text-lg leading-8 break-words whitespace-pre-wrap">{result.answer}</p>

      <section className="flex flex-col gap-3">
        <h2 className="font-semibold">Sources</h2>
        <ul className="flex flex-col gap-4">
          {result.citations.map((citation, index) => (
            <li key={index} className="flex flex-col gap-1">
              <Link
                href={`/documents/${citation.document_id}`}
                className="self-start font-medium break-all underline"
              >
                {citation.filename}
              </Link>
              <blockquote className="max-h-40 overflow-y-auto border-l-4 border-terracotta bg-cream p-3 text-sm break-words">
                {citation.excerpt}
              </blockquote>
            </li>
          ))}
        </ul>
      </section>

      <p className="text-sm">An AI wrote this answer: check it against the sources.</p>
    </article>
  );
}
