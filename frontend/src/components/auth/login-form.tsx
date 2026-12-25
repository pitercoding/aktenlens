"use client";

import { useMutation, useQueryClient } from "@tanstack/react-query";
import { useRouter } from "next/navigation";
import type { FormEvent } from "react";
import { Alert } from "@/components/ui/alert";
import { Button } from "@/components/ui/button";
import { TextField } from "@/components/ui/text-field";
import { login } from "@/lib/api/auth";
import { authErrorMessage } from "@/lib/auth-messages";
import { WakingNotice } from "@/components/waking-notice";

export function LoginForm() {
  const router = useRouter();
  const queryClient = useQueryClient();
  const mutation = useMutation({
    mutationFn: login,
    onSuccess: () => {
      // Nothing cached for a previous account may be shown to this one.
      queryClient.clear();
      router.replace("/documents");
    },
  });

  function onSubmit(event: FormEvent<HTMLFormElement>) {
    event.preventDefault();
    const data = new FormData(event.currentTarget);
    mutation.mutate({ email: String(data.get("email")), password: String(data.get("password")) });
  }

  // Stays busy after success too, while the next page loads.
  const busy = mutation.isPending || mutation.isSuccess;

  return (
    // method="post": if the script has not loaded yet, the browser must never
    // put the password in the address.
    <form method="post" onSubmit={onSubmit} className="flex flex-col gap-4">
      {mutation.error && <Alert variant="error">{authErrorMessage(mutation.error)}</Alert>}
      <TextField label="E-mail" name="email" type="email" autoComplete="email" maxLength={254} required />
      <TextField
        label="Password"
        name="password"
        type="password"
        autoComplete="current-password"
        maxLength={128}
        required
      />
      <Button type="submit" pending={busy}>
        {busy ? "Signing in…" : "Sign in"}
      </Button>
      <WakingNotice pending={mutation.isPending} />
    </form>
  );
}
