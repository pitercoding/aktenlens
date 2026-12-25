import type { Account, Document } from "@/lib/api/types";

// A member deletes only what they uploaded. The API enforces the rule; here it
// only hides a button that would fail.
export function canDelete(account: Account | undefined, document: Document): boolean {
  return account !== undefined && (account.role !== "member" || document.uploaded_by === account.user_id);
}
