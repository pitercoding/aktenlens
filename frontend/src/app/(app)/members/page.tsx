import type { Metadata } from "next";

export const metadata: Metadata = { title: "Members · Aktenlens" };

export default function MembersPage() {
  return (
    <>
      <h1 className="text-2xl font-semibold">Members</h1>
      <p className="mt-4">The people of your company will be listed here soon.</p>
    </>
  );
}
