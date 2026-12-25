import { NextResponse, type NextRequest } from "next/server";

/**
 * Runs on the server before /api/v1/auth/* is forwarded to the backend. The
 * backend sees only the addresses of the hosting platform, so this tells it who
 * the visitor is, and proves with a shared secret that the message is ours.
 */
export function proxy(request: NextRequest) {
  const headers = new Headers(request.headers);

  // Whatever the visitor sent under these names is thrown away.
  headers.delete("x-client-ip");
  headers.delete("x-proxy-secret");

  const secret = process.env.PROXY_SECRET;
  // Vercel writes x-real-ip itself; the visitor cannot choose it there.
  const ip = request.headers.get("x-real-ip");
  if (secret && ip) {
    headers.set("x-client-ip", ip);
    headers.set("x-proxy-secret", secret);
  }

  return NextResponse.next({ request: { headers } });
}

// Only login and sign-up limit by address. Uploads stay outside: a proxy would
// have to buffer the whole file.
export const config = { matcher: "/api/v1/auth/:path*" };
