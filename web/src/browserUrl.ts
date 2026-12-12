/** Opens a valid web URL in the user's system browser. */
export function openInExternalBrowser(raw: string): void {
  let parsed: URL;
  try {
    parsed = new URL(raw);
  } catch {
    return;
  }
  if (parsed.protocol !== 'http:' && parsed.protocol !== 'https:') return;

  try {
    const win = window.open(parsed.toString(), '_blank', 'noopener,noreferrer');
    if (win) win.opener = null;
  } catch {
    // Ignore browser popup restrictions.
  }
}
