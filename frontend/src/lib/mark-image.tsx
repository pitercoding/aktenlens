// The logo mark for the images Next.js draws at build time, where Tailwind
// classes do not work. The same drawing is in components/logo.tsx and app/icon.svg.
export function MarkImage({ size }: { size: number }) {
  return (
    <svg width={size} height={size} viewBox="0 0 32 32" fill="none" strokeLinecap="round">
      <circle cx="13.5" cy="13.5" r="11" stroke="#1E2022" strokeWidth="3" />
      <path d="M8.5 9.5h10M8.5 17.5h6" stroke="#1E2022" strokeWidth="2.5" />
      <path d="M8.5 13.5h10" stroke="#C87A53" strokeWidth="3" />
      <path d="M22 22l7 7" stroke="#C87A53" strokeWidth="4.5" />
    </svg>
  );
}
