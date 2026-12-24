// Security headers of every page. HSTS is not here: Vercel adds it.

/**
 * securityHeaders builds the headers. isDev relaxes what "next dev" needs
 * (eval for error overlays, a websocket for hot reload).
 *
 * Scripts allow 'unsafe-inline' because Next.js writes small inline scripts
 * into static pages. The stricter option (a nonce per request) would make every
 * page dynamic. The pages never render HTML from users or documents.
 */
export function securityHeaders(isDev: boolean): { key: string; value: string }[] {
  const policy = [
    "default-src 'self'",
    `script-src 'self' 'unsafe-inline'${isDev ? " 'unsafe-eval'" : ""}`,
    "style-src 'self' 'unsafe-inline'",
    "img-src 'self' data: blob:",
    "font-src 'self'",
    `connect-src 'self'${isDev ? " ws:" : ""}`,
    "object-src 'none'",
    "base-uri 'self'",
    "form-action 'self'",
    "frame-ancestors 'none'",
  ].join("; ");

  return [
    { key: "Content-Security-Policy", value: policy },
    { key: "X-Content-Type-Options", value: "nosniff" },
    // For browsers that ignore frame-ancestors.
    { key: "X-Frame-Options", value: "DENY" },
    { key: "Referrer-Policy", value: "same-origin" },
    { key: "Permissions-Policy", value: "camera=(), microphone=(), geolocation=()" },
  ];
}
