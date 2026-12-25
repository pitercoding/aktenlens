import { apiFetch } from "./client";
import type { AddMemberRequest, Member, MemberList } from "./types";

export const PAGE_SIZE = 10;

export function listMembers(cursor: string | null, signal?: AbortSignal): Promise<MemberList> {
  const params = new URLSearchParams({ limit: String(PAGE_SIZE) });
  if (cursor) params.set("cursor", cursor);

  return apiFetch<MemberList>(`/api/v1/members?${params}`, { signal });
}

export function addMember(input: AddMemberRequest): Promise<Member> {
  return apiFetch<Member>("/api/v1/members", { method: "POST", json: input });
}
