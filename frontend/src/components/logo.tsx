// The mark is a lens reading the lines of a document; the terracotta line is
// the passage it found. The same drawing is in src/app/icon.svg.

export function LogoMark({ size = 32 }: { size?: number }) {
  return (
    <svg
      aria-hidden="true"
      width={size}
      height={size}
      viewBox="0 0 32 32"
      fill="none"
      strokeLinecap="round"
      className="shrink-0"
    >
      <circle cx="13.5" cy="13.5" r="11" strokeWidth="3" className="stroke-graphite" />
      <path d="M8.5 9.5h10M8.5 17.5h6" strokeWidth="2.5" className="stroke-graphite" />
      <path d="M8.5 13.5h10" strokeWidth="3" className="stroke-terracotta" />
      <path d="M22 22l7 7" strokeWidth="4.5" className="stroke-terracotta" />
    </svg>
  );
}

export function Logo() {
  return (
    <span className="inline-flex items-center gap-2 text-xl font-semibold tracking-tight">
      <LogoMark />
      Aktenlens
    </span>
  );
}
