/**
 * URL helpers shared by the in-app browser panel and any component that turns text
 * into links. Kept dependency-free so it can be unit tested in isolation.
 */

const SCHEME_RE = /^[a-zA-Z][a-zA-Z0-9+.-]*:/;
const LOOPBACK_RE = /^(localhost|127(?:\.\d{1,3}){3}|\[::1\])(?::\d+)?(?:[/?#]|$)/i;

/** Normalizes user/agent supplied text into an absolute http(s) URL, or null. */
export function normalizeBrowserUrl(raw: string): string | null {
  let input = (raw || '').trim();
  if (!input) return null;
  if (input.startsWith('<') && input.endsWith('>')) input = input.slice(1, -1).trim();
  input = input.replace(/^["'`]+|["'`]+$/g, '').trim();
  if (!input) return null;

  if (input.startsWith('//')) {
    input = `https:${input}`;
  } else if (!SCHEME_RE.test(input)) {
    input = LOOPBACK_RE.test(input) ? `http://${input}` : `https://${input}`;
  }

  let parsed: URL;
  try {
    parsed = new URL(input);
  } catch {
    return null;
  }
  if (parsed.protocol !== 'http:' && parsed.protocol !== 'https:') return null;
  if (!parsed.hostname) return null;
  return parsed.toString();
}

/** True for URLs the browser can reach on this machine without the proxy. */
export function isLoopbackBrowserUrl(url: string): boolean {
  try {
    const host = new URL(url).hostname.toLowerCase();
    return (
      host === 'localhost' ||
      host.endsWith('.localhost') ||
      host === '127.0.0.1' ||
      /^127\./.test(host) ||
      host === '[::1]' ||
      host === '::1'
    );
  } catch {
    return false;
  }
}

/** True when the URL belongs to the Cove app itself (must never get allow-same-origin). */
export function isSameOriginAsApp(url: string): boolean {
  try {
    return new URL(url).origin === window.location.origin;
  } catch {
    return false;
  }
}

export function browserProxySrc(url: string): string {
  return `/api/browser/proxy?url=${encodeURIComponent(url)}`;
}

export function openInExternalBrowser(url: string): void {
  try {
    const win = window.open(url, '_blank', 'noopener,noreferrer');
    if (win) win.opener = null;
  } catch {
    // popup blocked; nothing else we can do
  }
}
