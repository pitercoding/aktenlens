import Link from "next/link";
import { TryItBox } from "@/components/auth/try-it-box";
import { Logo } from "@/components/logo";

// Shared by sign-in and register. The "(auth)" folder name is not part of the
// address.
export default function AuthLayout({ children }: LayoutProps<"/">) {
  return (
    <div className="flex flex-1 flex-col p-6">
      <header>
        <Link href="/">
          <Logo />
        </Link>
      </header>
      {/* The form comes first, so on a phone the guide is below it. */}
      <div className="mx-auto grid w-full max-w-4xl flex-1 content-center items-start gap-8 py-8 lg:grid-cols-2">
        <main className="p-2 sm:p-8">{children}</main>
        <div className="lg:order-first">
          <TryItBox />
        </div>
      </div>
    </div>
  );
}
