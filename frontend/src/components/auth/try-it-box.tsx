import { SampleFiles } from "@/components/sample-files";

const QUESTIONS = [
  "When does the service agreement end, and what is the notice period?",
  "How much is due on the invoice, and by when?",
  "What is the deductible of the insurance policy?",
];

// The guide for whoever is visiting the project for the first time.
export function TryItBox() {
  return (
    <aside className="rounded-2xl bg-linen p-6 sm:p-8">
      <h2 className="text-lg font-semibold">Try it yourself</h2>
      <ol className="mt-4 list-decimal space-y-3 pl-5">
        <li>Create your own account. No e-mail confirmation is needed.</li>
        <li>
          Download the sample documents and upload them:
          <div className="mt-2">
            <SampleFiles />
          </div>
        </li>
        <li>
          Open one to see what was extracted, then ask:
          <ul className="mt-2 list-disc space-y-1 pl-5 text-sm">
            {QUESTIONS.map((question) => (
              <li key={question}>{question}</li>
            ))}
          </ul>
        </li>
      </ol>
      <ul className="mt-6 space-y-1 text-sm">
        <li>Each company can process 5 documents and ask 5 questions per day.</li>
        <li>The free server sleeps when idle, so the first request can take a minute.</li>
        <li>This is a portfolio project: upload only fictitious documents.</li>
      </ul>
    </aside>
  );
}
