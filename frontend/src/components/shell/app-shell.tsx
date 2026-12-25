"use client";

import { useMutation, useQueryClient } from "@tanstack/react-query";
import { LogOut } from "lucide-react";
import { usePathname, useRouter } from "next/navigation";
import { useEffect, type ReactNode } from "react";
import { Logo } from "@/components/logo";
import { Alert } from "@/components/ui/alert";
import { Button } from "@/components/ui/button";
import { Spinner } from "@/components/ui/spinner";
import { WakingNotice } from "@/components/waking-notice";
import { useMe } from "@/hooks/use-me";
import { logout } from "@/lib/api/account";
import { ApiError } from "@/lib/api/client";
import { MobileMenu } from "./mobile-menu";
import { NavLinks } from "./nav-links";

// AppShell surrounds every page that needs a session: it asks the API who is
// signed in and shows nothing of the page before knowing. The real protection
// is in the API, which checks the session on every request.
export function AppShell({ children }: { children: ReactNode }) {
  const router = useRouter();
  const pathname = usePathname();
  const queryClient = useQueryClient();
  const me = useMe();
  const signOut = useMutation({
    mutationFn: logout,
    onSuccess: () => {
      // The next person on this browser must not see this account's data.
      queryClient.clear();
      router.replace("/login");
    },
  });

  // Checked before the data: a cached account stays in memory after the
  // session expires.
  const signedOut = me.error instanceof ApiError && me.error.status === 401;

  useEffect(() => {
    if (signedOut) router.replace("/login");
  }, [signedOut, router]);

  const account = signedOut ? undefined : me.data;

  if (!account) {
    return (
      <main className="flex flex-1 flex-col items-center justify-center gap-4 p-6">
        {me.error && !signedOut ? (
          <>
            <Alert variant="error">{me.error.message}</Alert>
            <Button onClick={() => me.refetch()} pending={me.isFetching}>
              Try again
            </Button>
          </>
        ) : (
          <p role="status" className="flex items-center gap-2">
            <Spinner /> Loading…
          </p>
        )}
        <WakingNotice pending={me.isFetching} />
      </main>
    );
  }

  const footer = (
    <div className="mt-auto flex flex-col gap-2 text-sm">
      <p className="truncate" title={account.email}>
        {account.email}
      </p>
      <button
        type="button"
        onClick={() => signOut.mutate()}
        disabled={signOut.isPending}
        className="flex items-center gap-2 rounded-lg px-3 py-2 hover:bg-cream disabled:opacity-60"
      >
        <LogOut aria-hidden="true" className="size-4" />
        Sign out
      </button>
      {signOut.isError && <Alert variant="error">Could not sign out. You are still signed in.</Alert>}
    </div>
  );

  return (
    <div className="flex flex-1 flex-col md:flex-row">
      <header className="flex items-center gap-3 bg-linen p-3 md:hidden">
        <MobileMenu>
          <NavLinks role={account.role} pathname={pathname} />
          {footer}
        </MobileMenu>
        <Logo />
      </header>

      <aside className="sticky top-0 hidden h-dvh w-60 shrink-0 flex-col gap-8 bg-linen p-4 md:flex">
        <Logo />
        <NavLinks role={account.role} pathname={pathname} />
        {footer}
      </aside>

      <main className="min-w-0 flex-1 p-4 sm:p-8">{children}</main>
    </div>
  );
}
