"use client";

import { useMutation, useQueryClient } from "@tanstack/react-query";
import { Upload } from "lucide-react";
import { useState, type DragEvent } from "react";
import { Alert } from "@/components/ui/alert";
import { Spinner } from "@/components/ui/spinner";
import { ApiError } from "@/lib/api/client";
import { uploadDocument } from "@/lib/api/documents";
import { checkFile, NOT_PDF, TOO_LARGE } from "@/lib/documents/check-file";
import { sentence } from "@/lib/format";

function uploadErrorMessage(error: Error): string {
  if (!(error instanceof ApiError)) return "Something went wrong. Try again.";
  // Two reasons (same file, or too many documents): the API says which one.
  if (error.status === 409 || error.status === 429) return sentence(error.message);
  if (error.status === 413) return TOO_LARGE;
  if (error.status === 415) return NOT_PDF;

  return error.message;
}

export function UploadPanel() {
  const queryClient = useQueryClient();
  const [refusal, setRefusal] = useState<string | null>(null);
  const [dragging, setDragging] = useState(false);
  const upload = useMutation({
    mutationFn: uploadDocument,
    // The list then follows the new document until it is ready.
    onSuccess: () => queryClient.invalidateQueries({ queryKey: ["documents"] }),
  });

  function send(files: FileList | File[]) {
    if (upload.isPending || files.length === 0) return;

    const problem = files.length > 1 ? "Upload one file at a time." : checkFile(files[0]);
    setRefusal(problem);
    upload.reset();
    if (!problem) upload.mutate(files[0]);
  }

  function onDrop(event: DragEvent) {
    // Without this the browser would open the file instead.
    event.preventDefault();
    setDragging(false);
    send(event.dataTransfer.files);
  }

  const error = refusal ?? (upload.error && uploadErrorMessage(upload.error));

  return (
    <div className="flex flex-col gap-3">
      <div
        role="group"
        aria-label="Upload"
        onDragOver={(event) => {
          event.preventDefault();
          setDragging(true);
        }}
        onDragLeave={() => setDragging(false)}
        onDrop={onDrop}
        className={`flex flex-wrap items-center gap-3 rounded-2xl border-2 border-dashed p-4 ${
          dragging ? "border-terracotta bg-linen" : "border-graphite/20"
        }`}
      >
        {/* The label is the button; the file input stays reachable by keyboard. */}
        <label className="inline-flex cursor-pointer items-center gap-2 rounded-lg bg-terracotta px-5 py-3 font-medium hover:brightness-105 has-focus-visible:outline-2 has-disabled:cursor-not-allowed has-disabled:opacity-60">
          {upload.isPending ? <Spinner /> : <Upload aria-hidden="true" className="size-4" />}
          Upload PDF
          <input
            type="file"
            accept="application/pdf,.pdf"
            disabled={upload.isPending}
            onChange={(event) => {
              send(Array.from(event.target.files ?? []));
              // Lets the same file be chosen again after an error.
              event.target.value = "";
            }}
            className="sr-only"
          />
        </label>
        <p className="text-sm">or drop a file here. PDF only, up to 10 MB.</p>
      </div>

      {error && <Alert variant="error">{error}</Alert>}
      {!error && upload.isSuccess && <Alert variant="success">{upload.variables.name} was uploaded.</Alert>}
    </div>
  );
}
