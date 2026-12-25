import type { Metadata } from "next";

export const metadata: Metadata = { title: "Ask · Aktenlens" };

export default function AskPage() {
  return (
    <>
      <h1 className="text-2xl font-semibold">Ask your documents</h1>
      <p className="mt-4">Questions and answers will be here soon.</p>
    </>
  );
}
