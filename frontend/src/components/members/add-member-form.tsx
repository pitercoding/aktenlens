"use client";

import { useMutation, useQueryClient } from "@tanstack/react-query";
import type { FormEvent } from "react";
import { Alert } from "@/components/ui/alert";
import { Button } from "@/components/ui/button";
import { TextField } from "@/components/ui/text-field";
import { ApiError } from "@/lib/api/client";
import { addMember } from "@/lib/api/members";
import type { AddMemberRequest, Member, Role } from "@/lib/api/types";
import { sentence } from "@/lib/format";

type Props = { role: Role; onAdded: (member: Member) => void; onCancel: () => void };

export function AddMemberForm({ role, onAdded, onCancel }: Props) {
  const queryClient = useQueryClient();
  const add = useMutation({
    mutationFn: addMember,
    onSuccess: (member) => {
      void queryClient.invalidateQueries({ queryKey: ["members"] });
      onAdded(member);
    },
    // The password must not stay in memory after the form is gone.
    gcTime: 0,
  });
  const errors = add.error instanceof ApiError ? add.error.fieldErrors : {};

  function onSubmit(event: FormEvent<HTMLFormElement>) {
    event.preventDefault();
    const data = new FormData(event.currentTarget);
    add.mutate({
      email: String(data.get("email")),
      password: String(data.get("password")),
      role: String(data.get("role")) as AddMemberRequest["role"],
    });
  }

  return (
    <form method="post" onSubmit={onSubmit} className="flex max-w-md flex-col gap-4 rounded-2xl bg-linen p-5">
      {add.error && (
        <Alert variant="error">
          {Object.keys(errors).length > 0 ? "Check the highlighted fields." : sentence(add.error.message)}
        </Alert>
      )}
      {/* The browser must not fill in the person's own saved account here. */}
      <TextField label="E-mail" name="email" type="email" autoComplete="off" maxLength={254} required error={errors.email} />
      <TextField
        label="Initial password"
        name="password"
        type="password"
        autoComplete="new-password"
        minLength={12}
        maxLength={128}
        required
        hint="At least 12 characters. No e-mail is sent: give it to the person yourself."
        error={errors.password}
      />
      <label className="flex flex-col gap-1 text-sm font-medium">
        Role
        <select name="role" className="rounded-lg border border-graphite/30 bg-white px-3 py-2 text-base font-normal">
          <option value="member">Member</option>
          {/* Only the owner creates admins; the API enforces it. */}
          {role === "owner" && <option value="admin">Admin</option>}
        </select>
      </label>
      <div className="flex gap-3">
        <Button type="submit" pending={add.isPending}>
          Add
        </Button>
        <Button type="button" variant="secondary" onClick={onCancel} disabled={add.isPending}>
          Cancel
        </Button>
      </div>
    </form>
  );
}
