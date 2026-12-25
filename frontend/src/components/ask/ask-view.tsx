"use client";

import { useMutation } from "@tanstack/react-query";
import { useState, type FormEvent, type KeyboardEvent } from "react";
import { Alert } from "@/components/ui/alert";
import { Button } from "@/components/ui/button";
import { WakingNotice } from "@/components/waking-notice";
import { askQuestion } from "@/lib/api/ask";
import { Answer } from "./answer";

const MAX_QUESTION = 500;

// The API writes short lower-case messages: show them as a sentence.
function sentence(message: string): string {
  const text = message.charAt(0).toUpperCase() + message.slice(1);

  return text.endsWith(".") ? text : `${text}.`;
}

export function AskView() {
  const [question, setQuestion] = useState("");
  const ask = useMutation({ mutationFn: askQuestion });
  const blank = question.trim() === "";

  function onSubmit(event: FormEvent) {
    event.preventDefault();
    // Every question costs money: never send a second one while waiting.
    if (!blank && !ask.isPending) ask.mutate(question.trim());
  }

  function onKeyDown(event: KeyboardEvent<HTMLTextAreaElement>) {
    // isComposing: Enter that only confirms a character of an input method.
    if (event.key !== "Enter" || event.shiftKey || event.nativeEvent.isComposing) return;

    event.preventDefault();
    event.currentTarget.form?.requestSubmit();
  }

  return (
    <div className="flex max-w-3xl flex-col gap-6">
      <h1 className="text-2xl font-semibold">Ask your documents</h1>

      <form onSubmit={onSubmit} className="flex flex-col gap-2">
        <label htmlFor="question" className="text-sm font-medium">
          Your question
        </label>
        <textarea
          id="question"
          value={question}
          onChange={(event) => setQuestion(event.target.value)}
          onKeyDown={onKeyDown}
          maxLength={MAX_QUESTION}
          rows={3}
          placeholder="When does the service contract end?"
          aria-describedby="question-count"
          className="rounded-lg border border-graphite/30 bg-white px-3 py-2"
        />
        <div className="flex items-center justify-between gap-3">
          <span id="question-count" className="text-sm text-graphite/70">
            {question.length} / {MAX_QUESTION}
          </span>
          <Button type="submit" disabled={blank} pending={ask.isPending}>
            Ask
          </Button>
        </div>
      </form>

      {ask.isPending && <p role="status">Reading your documents…</p>}
      <WakingNotice pending={ask.isPending} />
      {ask.error && <Alert variant="error">{sentence(ask.error.message)}</Alert>}
      {ask.data && !ask.isPending && (
        <>
          {/* The box may have changed since: say what was answered. */}
          <p className="font-medium break-words">{ask.variables}</p>
          <Answer result={ask.data} />
        </>
      )}
    </div>
  );
}
