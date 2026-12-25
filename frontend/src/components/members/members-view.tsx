"use client";

import { keepPreviousData, useQuery } from "@tanstack/react-query";
import { ChevronLeft, ChevronRight, UserPlus } from "lucide-react";
import { useState } from "react";
import { Alert } from "@/components/ui/alert";
import { Button } from "@/components/ui/button";
import { Spinner } from "@/components/ui/spinner";
import { useMe } from "@/hooks/use-me";
import { listMembers } from "@/lib/api/members";
import type { Role } from "@/lib/api/types";
import { formatDate } from "@/lib/format";
import { AddMemberForm } from "./add-member-form";

const ROLES: Record<Role, string> = { owner: "Owner", admin: "Admin", member: "Member" };

export function MembersView() {
  const { data: account } = useMe();

  return (
    <div className="flex max-w-3xl flex-col gap-6">
      <h1 className="text-2xl font-semibold">Members</h1>
      {/* The API refuses a member; here the request is not even made. */}
      {account?.role === "member" && <p>Only owners and admins can manage members.</p>}
      {account && account.role !== "member" && <Manager role={account.role} />}
    </div>
  );
}

function Manager({ role }: { role: Role }) {
  // The API pages with cursors, which only go forward: keeping the ones already
  // used is what makes "Previous" possible.
  const [cursors, setCursors] = useState<(string | null)[]>([null]);
  const [adding, setAdding] = useState(false);
  const [added, setAdded] = useState<string | null>(null);
  const cursor = cursors[cursors.length - 1];

  const list = useQuery({
    queryKey: ["members", cursor],
    queryFn: ({ signal }) => listMembers(cursor, signal),
    // The current page stays on screen while the next one arrives.
    placeholderData: keepPreviousData,
  });
  const next = list.isPlaceholderData ? null : list.data?.next_cursor;

  return (
    <>
      {adding ? (
        <AddMemberForm
          role={role}
          onCancel={() => setAdding(false)}
          onAdded={(member) => {
            setAdding(false);
            setAdded(member.email);
          }}
        />
      ) : (
        <Button
          className="self-start"
          onClick={() => {
            setAdded(null);
            setAdding(true);
          }}
        >
          <UserPlus aria-hidden="true" className="size-4" />
          Add member
        </Button>
      )}
      {added && (
        <Alert variant="success">
          {added} was added. Give them the password yourself. The list shows the newest people last.
        </Alert>
      )}

      {list.error && (
        <div className="flex flex-col items-start gap-3">
          <Alert variant="error">{list.error.message}</Alert>
          <Button onClick={() => list.refetch()} pending={list.isFetching}>
            Try again
          </Button>
        </div>
      )}
      {list.isPending && (
        <p role="status" className="flex items-center gap-2">
          <Spinner /> Loading members…
        </p>
      )}

      {list.data && (
        <>
          <table className="w-full text-left text-sm">
            <thead className="border-b border-graphite/20">
              <tr>
                {["E-mail", "Role", "Joined"].map((title) => (
                  <th key={title} scope="col" className="px-2 py-2 font-medium">
                    {title}
                  </th>
                ))}
              </tr>
            </thead>
            <tbody>
              {list.data.members.map((member) => (
                <tr key={member.user_id} className="border-b border-graphite/10">
                  <td className="px-2 py-3 break-all">{member.email}</td>
                  <td className="px-2 py-3">{ROLES[member.role]}</td>
                  <td className="px-2 py-3 whitespace-nowrap">{formatDate(member.joined_at)}</td>
                </tr>
              ))}
            </tbody>
          </table>

          <nav aria-label="Pages" className="flex items-center justify-center gap-4">
            <Button variant="secondary" disabled={cursors.length === 1} onClick={() => setCursors(cursors.slice(0, -1))}>
              <ChevronLeft aria-hidden="true" className="size-4" />
              Previous
            </Button>
            <span className="text-sm">Page {cursors.length}</span>
            <Button variant="secondary" disabled={!next} onClick={() => next && setCursors([...cursors, next])}>
              Next
              <ChevronRight aria-hidden="true" className="size-4" />
            </Button>
          </nav>
        </>
      )}
    </>
  );
}
