import type { ReactNode } from "react";
import { Logo } from "@/components/logo";

// A whole page with one message, for when there is no app screen to show.
export function StatusPage({ title, message, children }: { title: string; message: string; children: ReactNode }) {
  return (
    <main className="flex flex-1 flex-col items-center justify-center gap-4 p-6 text-center">
      <Logo />
      <h1 className="text-2xl font-semibold">{title}</h1>
      <p>{message}</p>
      <div className="flex flex-wrap items-center justify-center gap-4">{children}</div>
    </main>
  );
}
