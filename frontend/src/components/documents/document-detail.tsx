"use client";

import { useQuery } from "@tanstack/react-query";
import { ChevronLeft } from "lucide-react";
import Link from "next/link";
import { Alert } from "@/components/ui/alert";
import { Button } from "@/components/ui/button";
import { Spinner } from "@/components/ui/spinner";
import { WakingNotice } from "@/components/waking-notice";
import { ApiError } from "@/lib/api/client";
import { getDocument } from "@/lib/api/documents";
import type { DocumentDetail as Detail } from "@/lib/api/types";
import { isProcessing, POLL_MS } from "@/lib/documents/processing";
import { formatDate, formatSize } from "@/lib/format";
import { DocumentActions } from "./document-actions";
import { ExtractionFields } from "./extraction-fields";
import { StatusBadge } from "./status-badge";

export function DocumentDetail({ id }: { id: string }) {
  const query = useQuery({
    queryKey: ["document", id],
    queryFn: ({ signal }) => getDocument(id, signal),
    refetchInterval: ({ state }) => (state.data && isProcessing(state.data.status) ? POLL_MS : false),
  });
  const missing = query.error instanceof ApiError && query.error.status === 404;

  return (
    <div className="flex max-w-3xl flex-col gap-6">
      <Link href="/documents" className="inline-flex items-center gap-1 self-start text-sm hover:underline">
        <ChevronLeft aria-hidden="true" className="size-4" />
        Back to documents
      </Link>

      {missing ? (
        <p>This document does not exist.</p>
      ) : (
        <>
          {query.error && (
            <div className="flex flex-col items-start gap-3">
              <Alert variant="error">{query.error.message}</Alert>
              <Button onClick={() => query.refetch()} pending={query.isFetching}>
                Try again
              </Button>
            </div>
          )}
          {query.isPending && (
            <p role="status" className="flex items-center gap-2">
              <Spinner /> Loading document…
            </p>
          )}
          <WakingNotice pending={query.isPending} />
          {query.data && <Content document={query.data} />}
        </>
      )}
    </div>
  );
}

function Content({ document }: { document: Detail }) {
  return (
    <>
      <header className="flex flex-col gap-2">
        <h1 className="text-2xl font-semibold break-all">{document.filename}</h1>
        <p className="flex flex-wrap items-center gap-x-4 gap-y-1 text-sm">
          <StatusBadge status={document.status} />
          <span>{formatSize(document.size_bytes)}</span>
          <span>Added {formatDate(document.created_at)}</span>
        </p>
      </header>

      <DocumentActions document={document} />

      {document.status === "failed" && (
        <Alert variant="error">
          This document could not be processed. The PDF may be damaged or protected, or the daily AI limit was reached.
        </Alert>
      )}
      {isProcessing(document.status) && (
        <Alert variant="info">The document is still being processed. This page updates by itself.</Alert>
      )}
      {document.extraction && <ExtractionFields extraction={document.extraction} />}
    </>
  );
}
