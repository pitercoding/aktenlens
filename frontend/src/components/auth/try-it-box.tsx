// The guide for whoever is visiting the project for the first time.
export function TryItBox() {
  return (
    <aside className="rounded-2xl bg-linen p-6 sm:p-8">
      <h2 className="text-lg font-semibold">Try it yourself</h2>
      <ol className="mt-4 list-decimal space-y-2 pl-5">
        <li>Create your own account. No e-mail confirmation is needed.</li>
        <li>Upload a PDF, such as a contract or an invoice.</li>
        <li>Ask a question about it and check the cited sources.</li>
      </ol>
      <ul className="mt-6 space-y-1 text-sm">
        <li>The AI is limited to a few documents and questions per day.</li>
        <li>The free server sleeps when idle, so the first request can take a minute.</li>
        <li>This is a portfolio project: upload only fictitious documents.</li>
      </ul>
    </aside>
  );
}
