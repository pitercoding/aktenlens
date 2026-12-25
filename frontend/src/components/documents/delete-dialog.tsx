"use client";

import { useMutation, useQueryClient } from "@tanstack/react-query";
import { Alert } from "@/components/ui/alert";
import { ConfirmDialog } from "@/components/ui/confirm-dialog";
import { deleteDocument } from "@/lib/api/documents";
import { ApiError } from "@/lib/api/client";
import type { Document } from "@/lib/api/types";

export function DeleteDialog({ document, onClose }: { document: Document; onClose: () => void }) {
  const queryClient = useQueryClient();

  function done() {
    void queryClient.invalidateQueries({ queryKey: ["documents"] });
    onClose();
  }

  const remove = useMutation({
    mutationFn: () => deleteDocument(document.id),
    onSuccess: done,
    onError: (error) => {
      // Someone else deleted it first: it is gone, which is what was asked.
      if (error instanceof ApiError && error.status === 404) done();
    },
  });

  return (
    <ConfirmDialog
      title="Delete document?"
      confirmLabel="Delete"
      pending={remove.isPending}
      onConfirm={() => remove.mutate()}
      onCancel={onClose}
    >
      <p>
        <strong className="break-all">{document.filename}</strong> and its extracted data will be removed. This cannot be undone.
      </p>
      {remove.error && <Alert variant="error">{remove.error.message}</Alert>}
    </ConfirmDialog>
  );
}
