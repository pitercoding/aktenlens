import Link from "next/link";
import { LogoMark } from "@/components/logo";

export default function Home() {
  return (
    <main className="flex flex-1 items-center justify-center p-6">
      <div className="w-full max-w-xl rounded-2xl bg-linen p-8 sm:p-12">
        <div className="flex items-center gap-3">
          <LogoMark size={44} />
          <h1 className="text-3xl font-semibold tracking-tight sm:text-4xl">Aktenlens</h1>
        </div>
        <p className="mt-4 text-lg leading-8">
          Upload contracts and invoices, see their key data and ask questions about them.
        </p>

        {/* Side by side on wide screens, stacked on a phone. */}
        <div className="mt-8 flex flex-col gap-3 sm:flex-row">
          <Link
            href="/login"
            className="rounded-lg bg-terracotta px-5 py-3 text-center font-medium hover:brightness-105"
          >
            Sign in
          </Link>
          <Link
            href="/register"
            className="rounded-lg border border-graphite px-5 py-3 text-center font-medium hover:bg-cream"
          >
            Create account
          </Link>
        </div>

        <p className="mt-8 text-sm">
          This is a portfolio project: upload only fictitious documents.
        </p>
      </div>
    </main>
  );
}
