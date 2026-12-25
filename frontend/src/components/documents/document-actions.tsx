"use client";

import { useMutation, useQueryClient } from "@tanstack/react-query";
import { Download, RotateCw, Trash2 } from "lucide-react";
import { useRouter } from "next/navigation";
import { useState } from "react";
import { Alert } from "@/components/ui/alert";
import { Button } from "@/components/ui/button";
import { useMe } from "@/hooks/use-me";
import { getDownloadLink, reprocessDocument } from "@/lib/api/documents";
import type { DocumentDetail } from "@/lib/api/types";
import { canDelete } from "@/lib/documents/permissions";
import { openDownload } from "@/lib/open-download";
import { DeleteDialog } from "./delete-dialog";

export function DocumentActions({ document }: { document: DocumentDetail }) {
  const router = useRouter();
  const queryClient = useQueryClient();
  const { data: account } = useMe();
  const [confirming, setConfirming] = useState(false);

  // A mutation, not a query: a signed link must never be cached.
  const download = useMutation({
    mutationFn: () => getDownloadLink(document.id),
    onSuccess: (link) => openDownload(link.url),
    gcTime: 0,
  });
  const reprocess = useMutation({
    mutationFn: () => reprocessDocument(document.id),
    onSuccess: () =>
      Promise.all([
        queryClient.invalidateQueries({ queryKey: ["document", document.id] }),
        queryClient.invalidateQueries({ queryKey: ["documents"] }),
      ]),
  });

  const manager = account !== undefined && account.role !== "member";
  const error = download.error ?? reprocess.error;

  return (
    <div className="flex flex-col gap-3">
      <div className="flex flex-wrap gap-3">
        <Button onClick={() => download.mutate()} pending={download.isPending}>
          <Download aria-hidden="true" className="size-4" />
          Download
        </Button>
        {manager && document.status === "failed" && (
          <Button variant="secondary" onClick={() => reprocess.mutate()} pending={reprocess.isPending}>
            <RotateCw aria-hidden="true" className="size-4" />
            Process again
          </Button>
        )}
        {canDelete(account, document) && (
          <Button variant="secondary" className="text-brick" onClick={() => setConfirming(true)}>
            <Trash2 aria-hidden="true" className="size-4" />
            Delete
          </Button>
        )}
      </div>

      {error && <Alert variant="error">{error.message}</Alert>}

      {confirming && (
        <DeleteDialog
          document={document}
          onClose={() => setConfirming(false)}
          onDeleted={() => router.replace("/documents")}
        />
      )}
    </div>
  );
}
