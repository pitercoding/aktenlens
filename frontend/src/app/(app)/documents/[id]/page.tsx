import type { Metadata } from "next";
import { DocumentDetail } from "@/components/documents/document-detail";

export const metadata: Metadata = { title: "Document · Aktenlens" };

export default async function DocumentPage({ params }: PageProps<"/documents/[id]">) {
  const { id } = await params;

  return <DocumentDetail id={id} />;
}
