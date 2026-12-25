import { CircleAlert, CircleCheck, Clock, LoaderCircle } from "lucide-react";
import type { DocumentStatus } from "@/lib/api/types";
import { STATUSES } from "@/lib/documents/filters";

const styles = {
  uploaded: { icon: Clock, className: "" },
  text_extracted: { icon: LoaderCircle, className: "" },
  analyzed: { icon: LoaderCircle, className: "" },
  ready: { icon: CircleCheck, className: "text-moss" },
  failed: { icon: CircleAlert, className: "text-brick" },
};

// Icon and text together: the status never depends on color alone.
export function StatusBadge({ status }: { status: DocumentStatus }) {
  const { icon: Icon, className } = styles[status];
  const spinning = Icon === LoaderCircle ? "animate-spin" : "";

  return (
    <span className={`inline-flex items-center gap-1.5 ${className}`}>
      <Icon aria-hidden="true" className={`size-4 ${spinning}`} />
      {STATUSES[status]}
    </span>
  );
}
