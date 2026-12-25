/**
 * openDownload follows a signed link. The file comes as an attachment, so the
 * page stays where it is. Only https links are followed.
 */
export function openDownload(url: string): void {
  if (url.startsWith("https://")) window.location.assign(url);
}
