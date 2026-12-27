import { ImageResponse } from "next/og";
import { MarkImage } from "@/lib/mark-image";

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
        <MarkImage size={128} />
      </div>
    ),
    size,
  );
}
