import { AppShell } from "@/components/shell/app-shell";

// Every page of the "(app)" folder needs a session. The folder name is not
// part of the address.
export default function ProtectedLayout({ children }: LayoutProps<"/">) {
  return <AppShell>{children}</AppShell>;
}
