import type { MetadataRoute } from "next";
import { SITE_URL } from "@/lib/site";

// Search engines get the public pages only. This is not protection: the API
// checks the session on every request.
export default function robots(): MetadataRoute.Robots {
  return {
    rules: { userAgent: "*", allow: "/", disallow: ["/api/", "/ask", "/documents", "/members"] },
    sitemap: `${SITE_URL}/sitemap.xml`,
  };
}
