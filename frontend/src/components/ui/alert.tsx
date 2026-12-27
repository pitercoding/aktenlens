import { CircleAlert, CircleCheck, Info } from "lucide-react";
import type { ReactNode } from "react";

const variants = {
  error: { icon: CircleAlert, color: "border-brick text-brick", role: "alert" },
  success: { icon: CircleCheck, color: "border-moss text-moss", role: "status" },
  info: { icon: Info, color: "border-graphite/30", role: "status" },
} as const;

// Alert always has an icon and a text: color alone is not enough.
export function Alert({ variant, children }: { variant: keyof typeof variants; children: ReactNode }) {
  const { icon: Icon, color, role } = variants[variant];

  return (
    <div role={role} className={`flex items-start gap-2 rounded-lg border bg-cream p-3 text-sm ${color}`}>
      <Icon aria-hidden="true" className="mt-0.5 size-4 shrink-0" />
      {/* A long file name or e-mail has no space to wrap at. */}
      <div className="min-w-0 break-words">{children}</div>
    </div>
  );
}
