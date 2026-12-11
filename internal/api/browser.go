package api

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"html"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"time"
)

const (
	browserProxyTimeout   = 60 * time.Second
	browserSniffBytes     = 64 * 1024
	browserProxyUserAgent = "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/131.0.0.0 Safari/537.36"
)

var (
	browserHeadTagRe = regexp.MustCompile(`(?i)<head(?:\s[^>]*)?>`)
	browserHTMLTagRe = regexp.MustCompile(`(?i)<html(?:\s[^>]*)?>`)
	browserDoctypeRe = regexp.MustCompile(`(?i)<!doctype[^>]*>`)
	browserMetaCSPRe = regexp.MustCompile(`(?is)<meta\b[^>]*http-equiv\s*=\s*["']?content-security-policy["']?[^>]*>`)
)

// browserProxyClient follows redirects server-side and honors the host proxy settings
// so intranet / corporate-gateway pages load the same way a normal browser would.
var browserProxyClient = &http.Client{
	Timeout: browserProxyTimeout,
	Transport: &http.Transport{
		Proxy:                 http.ProxyFromEnvironment,
		MaxIdleConnsPerHost:   8,
		IdleConnTimeout:       90 * time.Second,
		TLSHandshakeTimeout:   15 * time.Second,
		ResponseHeaderTimeout: 30 * time.Second,
		ForceAttemptHTTP2:     true,
	},
}

// browserRuntimeScript is injected into every proxied HTML document. It follows the
// document's <base> so relative resources still resolve against the real site, and
// turns link/form navigations into postMessage requests for the Cove panel so they
// can be re-routed through the proxy instead of escaping to an un-frameable URL.
const browserRuntimeScript = `<script data-cove-browser-runtime>
(function () {
  if (window.__coveBrowserRuntime) return;
  window.__coveBrowserRuntime = true;
  function post(payload) {
    payload.source = 'cove-browser';
    try { parent.postMessage(payload, '*'); } catch (e) {}
  }
  function absolute(href) {
    try { return new URL(href, document.baseURI).toString(); } catch (e) { return ''; }
  }
  function isWeb(url) {
    var lower = String(url || '').toLowerCase();
    return lower.indexOf('http://') === 0 || lower.indexOf('https://') === 0;
  }
  document.addEventListener('click', function (ev) {
    if (ev.defaultPrevented || ev.button !== 0 || ev.metaKey || ev.ctrlKey || ev.shiftKey || ev.altKey) return;
    var el = ev.target;
    while (el && el !== document && !(el.tagName === 'A' && el.getAttribute('href'))) el = el.parentElement;
    if (!el || el === document) return;
    var href = el.getAttribute('href');
    if (!href || href.charAt(0) === '#' || href.toLowerCase().indexOf('javascript:') === 0) return;
    var url = absolute(href);
    if (!url || !isWeb(url)) return;
    ev.preventDefault();
    ev.stopPropagation();
    post({ type: 'navigate', url: url });
  }, true);
  document.addEventListener('submit', function (ev) {
    var form = ev.target;
    if (!form || form.tagName !== 'FORM') return;
    var method = (form.getAttribute('method') || 'GET').toUpperCase();
    if (method !== 'GET') return;
    try {
      var target = new URL(form.getAttribute('action') || document.baseURI, document.baseURI);
      new FormData(form).forEach(function (value, key) {
        if (typeof value === 'string') target.searchParams.append(key, value);
      });
      ev.preventDefault();
      post({ type: 'navigate', url: target.toString() });
    } catch (e) {}
  }, true);
  try {
    var nativeOpen = window.open;
    window.open = function (target, name) {
      var url = absolute(target);
      if (url && isWeb(url)) {
        post({ type: 'navigate', url: url });
        return null;
      }
      return nativeOpen ? nativeOpen.call(window, target, name) : null;
    };
  } catch (e) {}
  function announceReady() {
    post({ type: 'ready', title: document.title || '' });
  }
  if (document.readyState === 'loading') {
    document.addEventListener('DOMContentLoaded', announceReady);
  } else {
    announceReady();
  }
})();
</script>`

// handleBrowserProxy serves third-party pages inside the in-app browser panel. It strips
// frame-blocking headers and injects a base tag + navigation bridge so sites that send
// X-Frame-Options / CSP frame-ancestors can still be rendered in the sandboxed iframe.
func (s *Server) handleBrowserProxy(w http.ResponseWriter, r *http.Request) {
	target, err := parseBrowserTarget(r.URL.Query().Get("url"))
	if err != nil {
		writeBrowserErrorPage(w, http.StatusBadRequest, err.Error())
		return
	}

	ctx, cancel := context.WithTimeout(r.Context(), browserProxyTimeout)
	defer cancel()

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, target.String(), nil)
	if err != nil {
		writeBrowserErrorPage(w, http.StatusBadRequest, "网址格式无效")
		return
	}
	req.Header.Set("User-Agent", browserProxyUserAgent)
	req.Header.Set("Accept", "text/html,application/xhtml+xml,application/xml;q=0.9,image/avif,image/webp,*/*;q=0.8")
	req.Header.Set("Accept-Language", "zh-CN,zh;q=0.9,en;q=0.8")
	// Let Go's transport negotiate compression and transparently decompress it.
	req.Header.Del("Accept-Encoding")

	resp, err := browserProxyClient.Do(req)
	if err != nil {
		if errors.Is(err, context.Canceled) {
			return
		}
		writeBrowserErrorPage(w, http.StatusBadGateway, "无法加载该网页："+err.Error())
		return
	}
	defer resp.Body.Close()

	copyBrowserHeaders(w.Header(), resp.Header)
	w.Header().Del("Content-Length")
	w.Header().Del("Set-Cookie")
	w.Header().Del("X-Frame-Options")
	w.Header().Del("Content-Security-Policy")
	w.Header().Del("Content-Security-Policy-Report-Only")

	contentType := strings.ToLower(resp.Header.Get("Content-Type"))
	contentEncoding := strings.ToLower(strings.TrimSpace(resp.Header.Get("Content-Encoding")))
	isHTML := strings.Contains(contentType, "text/html") || strings.Contains(contentType, "application/xhtml+xml")
	rewritableHTML := isHTML &&
		(contentEncoding == "" || contentEncoding == "identity") &&
		!strings.Contains(contentType, "utf-16")
	if rewritableHTML {
		// Defense in depth: even if the iframe sandbox attribute were ever dropped,
		// the document itself stays in an opaque origin with no same-origin access.
		w.Header().Set("Content-Security-Policy", "sandbox allow-scripts")
		w.WriteHeader(resp.StatusCode)
		_ = streamBrowserHTML(w, resp.Body, resp.Request.URL.String())
		return
	}

	w.WriteHeader(resp.StatusCode)
	_, _ = io.Copy(w, resp.Body)
}

// parseBrowserTarget validates and normalizes the URL the panel wants to load.
func parseBrowserTarget(raw string) (*url.URL, error) {
	value := strings.TrimSpace(raw)
	if value == "" {
		return nil, errors.New("缺少要访问的网址")
	}
	u, err := url.Parse(value)
	if err != nil {
		return nil, errors.New("网址格式无效")
	}
	if u.Scheme != "http" && u.Scheme != "https" {
		return nil, errors.New("内置浏览器仅支持 http / https 网址")
	}
	if u.Host == "" {
		return nil, errors.New("网址缺少域名")
	}
	return u, nil
}

// copyBrowserHeaders forwards end-to-end response headers, skipping hop-by-hop ones.
func copyBrowserHeaders(dst, src http.Header) {
	for key, values := range src {
		switch strings.ToLower(key) {
		case "connection", "proxy-connection", "keep-alive", "transfer-encoding", "upgrade", "trailer":
			continue
		}
		for _, v := range values {
			dst.Add(key, v)
		}
	}
}

// streamBrowserHTML injects the <base>/runtime preamble right after <head> while
// streaming the rest of the document so large pages never need a full buffer copy.
func streamBrowserHTML(w io.Writer, body io.Reader, baseURL string) error {
	injection := `<base href="` + html.EscapeString(baseURL) + `" target="_self"><meta name="referrer" content="no-referrer">` + browserRuntimeScript

	br := bufio.NewReaderSize(body, browserSniffBytes)
	raw, _ := br.Peek(browserSniffBytes)
	// Meta-tag CSP would block the injected runtime on static docs sites, so drop it
	// from the sniffed prefix (header CSP was already removed above).
	peeked := browserMetaCSPRe.ReplaceAll(raw, nil)
	offset := browserInjectionOffset(peeked)

	if _, err := w.Write(peeked[:offset]); err != nil {
		return err
	}
	if _, err := io.WriteString(w, injection); err != nil {
		return err
	}
	if _, err := w.Write(peeked[offset:]); err != nil {
		return err
	}
	if _, err := br.Discard(len(raw)); err != nil {
		return err
	}
	_, err := io.Copy(w, br)
	return err
}

// browserInjectionOffset picks the earliest safe spot to inject into the sniffed prefix.
func browserInjectionOffset(doc []byte) int {
	if m := browserHeadTagRe.FindIndex(doc); m != nil {
		return m[1]
	}
	if m := browserHTMLTagRe.FindIndex(doc); m != nil {
		return m[1]
	}
	if m := browserDoctypeRe.FindIndex(doc); m != nil {
		return m[1]
	}
	return 0
}

// writeBrowserErrorPage returns a self-contained page so proxy failures stay inside
// the sandboxed iframe instead of surfacing a raw Go HTTP error.
func writeBrowserErrorPage(w http.ResponseWriter, status int, message string) {
	quoted, _ := json.Marshal(message)
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_, _ = fmt.Fprintf(w, `<!doctype html><html lang="zh-CN"><head><meta charset="utf-8"><title>Cove 内置浏览器</title><style>
html,body{height:100%%;margin:0}body{display:flex;align-items:center;justify-content:center;background:#fff;color:#18181b;font-family:"Segoe UI","Microsoft YaHei UI",system-ui,sans-serif}
.card{max-width:440px;padding:28px 30px;border-radius:14px;box-shadow:0 1px 2px rgba(24,24,27,.05),0 18px 42px -12px rgba(24,24,27,.16),0 0 0 1px rgba(24,24,27,.08)}
h1{margin:0 0 10px;font-size:16px}p{margin:0;font-size:13px;line-height:1.7;color:#52525b;word-break:break-word}
.hint{margin-top:14px;font-size:12px;color:#8a8a93}
@media (prefers-color-scheme:dark){body{background:#16171a;color:#ececef}.card{box-shadow:0 0 0 1px rgba(255,255,255,.08),0 18px 42px -12px rgba(0,0,0,.6)}p{color:#a1a4ae}.hint{color:#6e727f}}
</style></head><body><div class="card"><h1>无法打开该网页</h1><p>%s</p><p class="hint">可尝试刷新，或使用面板右上角的「在系统浏览器打开」。</p></div><script>
try { parent.postMessage({ source: 'cove-browser', type: 'error', message: %s }, '*'); } catch (e) {}
</script></body></html>`, html.EscapeString(message), string(quoted))
}
