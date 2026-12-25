import { FileDown } from "lucide-react";

// Fictitious documents in public/samples, so a visitor has something to upload.
export const SAMPLES = [
  { href: "/samples/service-agreement.pdf", label: "Service agreement" },
  { href: "/samples/invoice.pdf", label: "Invoice" },
  { href: "/samples/insurance-policy.pdf", label: "Insurance policy" },
];

export function SampleFiles() {
  return (
    <ul className="flex flex-col gap-1">
      {SAMPLES.map((sample) => (
        <li key={sample.href}>
          {/* A plain link: these are files, not pages of the app. */}
          <a href={sample.href} download className="inline-flex items-center gap-2 font-medium underline">
            <FileDown aria-hidden="true" className="size-4" />
            {sample.label} (PDF)
          </a>
        </li>
      ))}
    </ul>
  );
}
