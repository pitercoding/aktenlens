import { ImageResponse } from "next/og";

// The icon of a phone's home screen. It has to be a PNG, so Next.js draws it
// once, when the site is built.
export const size = { width: 180, height: 180 };
export const contentType = "image/png";

export default function AppleIcon() {
  return new ImageResponse(
    (
      <div
        style={{
          width: "100%",
          height: "100%",
          display: "flex",
          alignItems: "center",
          justifyContent: "center",
          background: "#F9F7F4",
        }}
      >
        <svg width="128" height="128" viewBox="0 0 32 32" fill="none" strokeLinecap="round">
          <circle cx="13.5" cy="13.5" r="11" stroke="#1E2022" strokeWidth="3" />
          <path d="M8.5 9.5h10M8.5 17.5h6" stroke="#1E2022" strokeWidth="2.5" />
          <path d="M8.5 13.5h10" stroke="#C87A53" strokeWidth="3" />
          <path d="M22 22l7 7" stroke="#C87A53" strokeWidth="4.5" />
        </svg>
      </div>
    ),
    size,
  );
}
