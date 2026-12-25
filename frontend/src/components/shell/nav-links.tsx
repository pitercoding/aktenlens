import { FileText, MessageCircleQuestion, Users } from "lucide-react";
import Link from "next/link";
import type { Role } from "@/lib/api/types";

const links = [
  { href: "/documents", label: "Documents", icon: FileText },
  { href: "/ask", label: "Ask", icon: MessageCircleQuestion },
  { href: "/members", label: "Members", icon: Users, managersOnly: true },
];

type Props = { role: Role; pathname: string };

export function NavLinks({ role, pathname }: Props) {
  // Hiding a link is only comfort: the API refuses a member anyway.
  const visible = links.filter((link) => !link.managersOnly || role !== "member");

  return (
    <nav aria-label="Main">
      <ul className="flex flex-col gap-1">
        {visible.map(({ href, label, icon: Icon }) => {
          const current = pathname === href || pathname.startsWith(`${href}/`);

          return (
            <li key={href}>
              <Link
                href={href}
                aria-current={current ? "page" : undefined}
                className="flex items-center gap-3 rounded-lg border-l-4 border-transparent px-3 py-2 hover:bg-cream aria-[current=page]:border-terracotta aria-[current=page]:bg-cream aria-[current=page]:font-medium"
              >
                <Icon aria-hidden="true" className="size-4" />
                {label}
              </Link>
            </li>
          );
        })}
      </ul>
    </nav>
  );
}
