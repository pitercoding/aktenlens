import { ImageResponse } from "next/og";
import { MarkImage } from "@/lib/mark-image";
import { SITE_DESCRIPTION } from "@/lib/site";

// The picture shown when the address is shared. Drawn once, at build time.
export const alt = "Aktenlens";
export const size = { width: 1200, height: 630 };
export const contentType = "image/png";

export default function OpenGraphImage() {
  return new ImageResponse(
    (
      <div
        style={{
          width: "100%",
          height: "100%",
          display: "flex",
          flexDirection: "column",
          alignItems: "center",
          justifyContent: "center",
          gap: 40,
          padding: 100,
          background: "#F9F7F4",
          color: "#1E2022",
          textAlign: "center",
        }}
      >
        <div style={{ display: "flex", alignItems: "center", gap: 32 }}>
          <MarkImage size={140} />
          <div style={{ fontSize: 112 }}>Aktenlens</div>
        </div>
        <div style={{ fontSize: 40 }}>{SITE_DESCRIPTION}</div>
      </div>
    ),
    size,
  );
}
