import type { Metadata } from "next";
import Link from "next/link";
import { LoginForm } from "@/components/auth/login-form";

export const metadata: Metadata = { title: "Sign in · Aktenlens" };

export default function LoginPage() {
  return (
    <>
      <h1 className="mb-6 text-2xl font-semibold">Sign in</h1>
      <LoginForm />
      <p className="mt-6 text-sm">
        No account yet?{" "}
        <Link href="/register" className="font-medium text-terracotta-dark underline">
          Create one
        </Link>
      </p>
    </>
  );
}
