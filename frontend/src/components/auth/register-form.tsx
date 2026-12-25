"use client";

import { useMutation, useQueryClient } from "@tanstack/react-query";
import Link from "next/link";
import { useRouter } from "next/navigation";
import type { FormEvent } from "react";
import { Alert } from "@/components/ui/alert";
import { Button } from "@/components/ui/button";
import { TextField } from "@/components/ui/text-field";
import { login, register } from "@/lib/api/auth";
import { ApiError } from "@/lib/api/client";
import type { RegisterRequest } from "@/lib/api/types";
import { authErrorMessage } from "@/lib/auth-messages";
import { WakingNotice } from "@/components/waking-notice";

// createAndSignIn creates the account and then signs in, since the API does
// not do both. When only the second step fails the account exists, so sending
// the form again would be wrong.
async function createAndSignIn(input: RegisterRequest): Promise<{ signedIn: boolean }> {
  await register(input);

  try {
    await login({ email: input.email, password: input.password });
  } catch {
    return { signedIn: false };
  }

  return { signedIn: true };
}

export function RegisterForm() {
  const router = useRouter();
  const queryClient = useQueryClient();
  const mutation = useMutation({
    mutationFn: createAndSignIn,
    onSuccess: ({ signedIn }) => {
      if (!signedIn) return;

      queryClient.clear();
      router.replace("/documents");
    },
  });

  function onSubmit(event: FormEvent<HTMLFormElement>) {
    event.preventDefault();
    const data = new FormData(event.currentTarget);
    mutation.mutate({
      tenant_name: String(data.get("tenant_name")),
      email: String(data.get("email")),
      password: String(data.get("password")),
    });
  }

  if (mutation.data?.signedIn === false) {
    return (
      <Alert variant="success">
        Your account was created.{" "}
        <Link href="/login" className="font-medium underline">
          Sign in to continue
        </Link>
      </Alert>
    );
  }

  const busy = mutation.isPending || mutation.isSuccess;
  const errors = mutation.error instanceof ApiError ? mutation.error.fieldErrors : {};

  return (
    <form method="post" onSubmit={onSubmit} className="flex flex-col gap-4">
      {mutation.error && <Alert variant="error">{authErrorMessage(mutation.error)}</Alert>}
      <TextField
        label="Company name"
        name="tenant_name"
        autoComplete="organization"
        maxLength={100}
        required
        error={errors.tenant_name}
      />
      <TextField
        label="E-mail"
        name="email"
        type="email"
        autoComplete="email"
        maxLength={254}
        required
        error={errors.email}
      />
      <TextField
        label="Password"
        name="password"
        type="password"
        autoComplete="new-password"
        minLength={12}
        maxLength={128}
        required
        hint="At least 12 characters."
        error={errors.password}
      />
      <Button type="submit" pending={busy}>
        {busy ? "Creating account…" : "Create account"}
      </Button>
      <WakingNotice pending={mutation.isPending} />
    </form>
  );
}
