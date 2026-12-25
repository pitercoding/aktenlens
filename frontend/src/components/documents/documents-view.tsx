"use client";

import { useInfiniteQuery } from "@tanstack/react-query";
import { useRouter, useSearchParams } from "next/navigation";
import { useState } from "react";
import { SampleFiles } from "@/components/sample-files";
import { Alert } from "@/components/ui/alert";
import { Button } from "@/components/ui/button";
import { Spinner } from "@/components/ui/spinner";
import { WakingNotice } from "@/components/waking-notice";
import { useMe } from "@/hooks/use-me";
import { listDocuments } from "@/lib/api/documents";
import type { Document, DocumentList } from "@/lib/api/types";
import { hasFilters, parseFilters, toSearchParams, type Filters } from "@/lib/documents/filters";
import { canDelete } from "@/lib/documents/permissions";
import { isProcessing, POLL_MS } from "@/lib/documents/processing";
import { DeleteDialog } from "./delete-dialog";
import { DocumentFilters } from "./document-filters";
import { DocumentTable } from "./document-table";
import { UploadPanel } from "./upload-panel";

/** pollInterval asks again every 3 s while a document is being processed. */
export function pollInterval(pages: DocumentList[] | undefined): number | false {
  const processing = pages?.some((page) => page.items.some((document) => isProcessing(document.status)));

  return processing ? POLL_MS : false;
}

export function DocumentsView() {
  const router = useRouter();
  const filters = parseFilters(useSearchParams());
  const address = toSearchParams(filters).toString();
  const { data: account } = useMe();
  const [toDelete, setToDelete] = useState<Document | null>(null);


  const list = useInfiniteQuery({
    queryKey: ["documents", filters],
    queryFn: ({ pageParam, signal }) => listDocuments(filters, pageParam, signal),
    initialPageParam: null as string | null,
    getNextPageParam: (lastPage) => lastPage.next_cursor,
    refetchInterval: (query) => pollInterval(query.state.data?.pages),
  });

  // replace, not push: "back" leaves the list instead of undoing each filter.
  function setFilters(next: Filters) {
    const query = toSearchParams(next).toString();
    router.replace(query ? `/documents?${query}` : "/documents", { scroll: false });
  }

  const documents = list.data?.pages.flatMap((page) => page.items) ?? [];

  return (
    <div className="flex flex-col gap-6">
      <h1 className="text-2xl font-semibold">Documents</h1>
      <UploadPanel />
      <DocumentFilters key={address} filters={filters} onChange={setFilters} />

      {/* A failure while there is data keeps the data on screen. */}
      {list.error && (
        <div className="flex flex-col items-start gap-3">
          <Alert variant="error">{list.error.message}</Alert>
          <Button onClick={() => (list.isFetchNextPageError ? list.fetchNextPage() : list.refetch())} pending={list.isFetching}>
            Try again
          </Button>
        </div>
      )}

      {list.isPending && (
        <p role="status" className="flex items-center gap-2">
          <Spinner /> Loading documents…
        </p>
      )}
      <WakingNotice pending={list.isPending} />

      {list.isSuccess && documents.length === 0 && (
        <div className="flex flex-col items-center gap-3 rounded-2xl bg-linen p-10 text-center">
          {hasFilters(filters) ? (
            <>
              <p>No document matches these filters.</p>
              <Button onClick={() => setFilters({})}>Clear filters</Button>
            </>
          ) : (
            <>
              <p>You have no documents yet.</p>
              <p className="text-sm">Upload a PDF to start. Use only fictitious documents, such as these:</p>
              <div className="text-sm">
                <SampleFiles />
              </div>
            </>
          )}
        </div>
      )}

      {documents.length > 0 && (
        <DocumentTable documents={documents} canDelete={(document) => canDelete(account, document)} onDelete={setToDelete} />
      )}
      {toDelete && <DeleteDialog document={toDelete} onClose={() => setToDelete(null)} />}

      {list.hasNextPage && (
        <Button className="self-center" onClick={() => list.fetchNextPage()} pending={list.isFetchingNextPage}>
          Load more
        </Button>
      )}
    </div>
  );
}
