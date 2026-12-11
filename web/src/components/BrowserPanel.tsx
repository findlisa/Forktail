import React, { useCallback, useEffect, useRef, useState } from 'react';
import {
  AlertCircle,
  ArrowLeft,
  ArrowRight,
  Check,
  Copy,
  ExternalLink,
  Globe,
  Info,
  Loader2,
  Lock,
  RefreshCw,
  X,
} from 'lucide-react';
import {
  browserProxySrc,
  isLoopbackBrowserUrl,
  isSameOriginAsApp,
  normalizeBrowserUrl,
  openInExternalBrowser,
} from '../browserUrl';

interface BrowserPanelProps {
  url: string | null;
  canGoBack: boolean;
  canGoForward: boolean;
  width: number;
  onWidthChange: (width: number) => void;
  onNavigate: (url: string) => void;
  onBack: () => void;
  onForward: () => void;
  onClose: () => void;
}

const MIN_PANEL_WIDTH = 340;
const MAX_PANEL_WIDTH = 920;
const LOAD_TIMEOUT_MS = 20000;

function hostOf(url: string): string {
  try {
    return new URL(url).host;
  } catch {
    return url;
  }
}

const ToolbarButton: React.FC<{
  title: string;
  disabled?: boolean;
  onClick: () => void;
  children: React.ReactNode;
}> = ({ title, disabled, onClick, children }) => (
  <button
    type="button"
    title={title}
    aria-label={title}
    disabled={disabled}
    onClick={onClick}
    className="w-7 h-7 rounded-md inline-flex items-center justify-center cursor-pointer transition-colors hover:bg-[var(--bg-hover)] disabled:opacity-30 disabled:cursor-default disabled:hover:bg-transparent shrink-0"
    style={{ color: 'var(--text-secondary)' }}
  >
    {children}
  </button>
);

/**
 * Right-side browser panel. Remote pages are served through the local proxy inside a
 * sandboxed iframe (no allow-same-origin), so third-party scripts can never touch the
 * Cove app. Loopback dev servers are framed directly with their own origin preserved.
 */
export const BrowserPanel: React.FC<BrowserPanelProps> = ({
  url,
  canGoBack,
  canGoForward,
  width,
  onWidthChange,
  onNavigate,
  onBack,
  onForward,
  onClose,
}) => {
  const iframeRef = useRef<HTMLIFrameElement>(null);
  const [draft, setDraft] = useState(url || '');
  const [loading, setLoading] = useState(!!url);
  const [error, setError] = useState<string | null>(null);
  const [title, setTitle] = useState('');
  const [reloadNonce, setReloadNonce] = useState(0);
  const [resizing, setResizing] = useState(false);
  const [copied, setCopied] = useState(false);
  const [inputInvalid, setInputInvalid] = useState(false);
  const invalidTimerRef = useRef<number | null>(null);

  const directMode = !!url && isLoopbackBrowserUrl(url) && !isSameOriginAsApp(url);
  const iframeSrc = url ? (directMode ? url : browserProxySrc(url)) : 'about:blank';

  useEffect(() => {
    setDraft(url || '');
    setTitle('');
    setError(null);
    setLoading(!!url);
  }, [url]);

  useEffect(() => {
    if (!url || !loading) return;
    const timer = window.setTimeout(() => {
      setLoading(false);
      setError('加载超时。该站点可能限制了内置访问，可尝试刷新或改用系统浏览器。');
    }, LOAD_TIMEOUT_MS);
    return () => window.clearTimeout(timer);
  }, [url, loading, reloadNonce]);

  useEffect(() => {
    const onMessage = (event: MessageEvent) => {
      const frame = iframeRef.current;
      if (!frame || event.source !== frame.contentWindow) return;
      const data = event.data as
        | { source?: string; type?: string; url?: string; title?: string; message?: string }
        | null;
      if (!data || data.source !== 'cove-browser') return;

      if (data.type === 'navigate' && typeof data.url === 'string') {
        const next = normalizeBrowserUrl(data.url);
        if (next) onNavigate(next);
        return;
      }
      if (data.type === 'ready') {
        setLoading(false);
        setError(null);
        if (typeof data.title === 'string') setTitle(data.title.trim());
        return;
      }
      if (data.type === 'error') {
        setLoading(false);
        setError(typeof data.message === 'string' && data.message ? data.message : '网页加载失败');
      }
    };
    window.addEventListener('message', onMessage);
    return () => window.removeEventListener('message', onMessage);
  }, [onNavigate]);

  useEffect(() => {
    if (!resizing) return;
    const onMove = (event: MouseEvent) => {
      const next = Math.round(window.innerWidth - event.clientX);
      const viewportLimit = Math.max(MIN_PANEL_WIDTH, window.innerWidth - 720);
      onWidthChange(Math.min(MAX_PANEL_WIDTH, viewportLimit, Math.max(MIN_PANEL_WIDTH, next)));
    };
    const onUp = () => setResizing(false);
    document.body.style.cursor = 'col-resize';
    document.body.style.userSelect = 'none';
    window.addEventListener('mousemove', onMove);
    window.addEventListener('mouseup', onUp);
    return () => {
      window.removeEventListener('mousemove', onMove);
      window.removeEventListener('mouseup', onUp);
      document.body.style.cursor = '';
      document.body.style.userSelect = '';
    };
  }, [resizing, onWidthChange]);

  useEffect(() => {
    return () => {
      if (invalidTimerRef.current !== null) window.clearTimeout(invalidTimerRef.current);
    };
  }, []);

  const reload = useCallback(() => {
    if (!url) return;
    setError(null);
    setLoading(true);
    setReloadNonce((n) => n + 1);
  }, [url]);

  const handleSubmit = (event: React.FormEvent) => {
    event.preventDefault();
    const next = normalizeBrowserUrl(draft);
    if (!next) {
      setInputInvalid(true);
      if (invalidTimerRef.current !== null) window.clearTimeout(invalidTimerRef.current);
      invalidTimerRef.current = window.setTimeout(() => setInputInvalid(false), 1200);
      return;
    }
    setInputInvalid(false);
    if (next === url) {
      reload();
      return;
    }
    onNavigate(next);
  };

  const handleCopy = async () => {
    if (!url) return;
    try {
      await navigator.clipboard.writeText(url);
      setCopied(true);
      window.setTimeout(() => setCopied(false), 1400);
    } catch {
      // clipboard may be unavailable
    }
  };

  const secure = !!url && url.startsWith('https:');

  return (
    <div
      className="cove-browser-panel relative z-30 flex h-full shrink-0"
      style={{ width }}
      role="complementary"
      aria-label="内置浏览器"
    >
      <div
        onMouseDown={() => setResizing(true)}
        onDoubleClick={() => onWidthChange(520)}
        className={`cove-sidebar-resizer shrink-0 ${resizing ? 'is-dragging' : ''}`}
        title="拖拽调节内置浏览器宽度，双击恢复默认"
      />
      <div
        className="flex-1 min-w-0 h-full flex flex-col overflow-hidden border-l"
        style={{
          background: 'var(--bg-canvas)',
          borderColor: 'var(--border)',
          boxShadow: '-24px 0 60px -36px rgba(15, 23, 42, 0.45)',
        }}
      >
        {/* Navigation Toolbar */}
        <div
          className="h-11 px-2 flex items-center gap-1 shrink-0 border-b select-none"
          style={{ background: 'var(--bg-surface)', borderColor: 'var(--border)' }}
        >
          <ToolbarButton title="后退" disabled={!canGoBack} onClick={onBack}>
            <ArrowLeft size={15} />
          </ToolbarButton>
          <ToolbarButton title="前进" disabled={!canGoForward} onClick={onForward}>
            <ArrowRight size={15} />
          </ToolbarButton>
          <ToolbarButton title="刷新网页" disabled={!url} onClick={reload}>
            <RefreshCw size={13.5} />
          </ToolbarButton>

          <form
            onSubmit={handleSubmit}
            className="flex-1 min-w-0 flex items-center gap-1.5 h-[30px] px-2.5 rounded-lg transition-shadow"
            style={{
              background: 'var(--bg-canvas)',
              boxShadow: inputInvalid
                ? 'inset 0 0 0 1px var(--status-err)'
                : 'inset 0 0 0 1px var(--border-strong)',
            }}
            title={inputInvalid ? '仅支持有效的 http / https 网址' : undefined}
          >
            {secure ? (
              <Lock size={11.5} className="shrink-0" style={{ color: 'var(--status-ok)' }} />
            ) : (
              <Globe size={12} className="shrink-0" style={{ color: 'var(--text-muted)' }} />
            )}
            <input
              value={draft}
              onChange={(event) => {
                setDraft(event.target.value);
                setInputInvalid(false);
              }}
              onFocus={(event) => event.currentTarget.select()}
              placeholder="输入网址并回车，或点击对话中的链接..."
              spellCheck={false}
              className="flex-1 min-w-0 bg-transparent outline-none text-[12px] font-mono select-text"
              style={{ color: 'var(--text-primary)' }}
              aria-label="网址"
            />
            {url && (
              <button
                type="button"
                onClick={handleCopy}
                className="w-5 h-5 rounded inline-flex items-center justify-center cursor-pointer shrink-0 hover:bg-[var(--bg-hover)]"
                style={{ color: copied ? 'var(--status-ok)' : 'var(--text-muted)' }}
                title={copied ? '已复制链接' : '复制链接'}
              >
                {copied ? <Check size={11.5} /> : <Copy size={11.5} />}
              </button>
            )}
          </form>

          <ToolbarButton
            title="在系统浏览器打开"
            disabled={!url}
            onClick={() => url && openInExternalBrowser(url)}
          >
            <ExternalLink size={13.5} />
          </ToolbarButton>
          <ToolbarButton title="关闭内置浏览器" onClick={onClose}>
            <X size={15} />
          </ToolbarButton>
        </div>

        {/* Page Viewport */}
        <div className="relative flex-1 min-h-0" style={{ background: 'var(--bg-canvas)' }}>
          {url ? (
            <iframe
              key={`${iframeSrc}#${reloadNonce}`}
              ref={iframeRef}
              src={iframeSrc}
              title={title || hostOf(url)}
              className="w-full h-full block border-0"
              style={{ background: '#ffffff' }}
              sandbox={
                directMode
                  ? 'allow-scripts allow-same-origin allow-forms'
                  : 'allow-scripts'
              }
              referrerPolicy="no-referrer"
              onLoad={() => setLoading(false)}
            />
          ) : (
            <div className="h-full flex flex-col items-center justify-center px-8 text-center select-none">
              <div
                className="w-12 h-12 rounded-2xl flex items-center justify-center mb-3.5"
                style={{
                  background: 'var(--bg-surface)',
                  boxShadow: 'var(--shadow-card)',
                  color: 'var(--text-secondary)',
                }}
              >
                <Globe size={22} strokeWidth={1.7} />
              </div>
              <div className="text-[15px] font-semibold tracking-tight mb-1">内置浏览器</div>
              <div className="text-[12.5px] leading-relaxed max-w-[300px]" style={{ color: 'var(--text-muted)' }}>
                点击对话中的链接即可在这里直接打开，不会跳出 Cove 工作台。
              </div>
              <div
                className="mt-5 inline-flex items-center gap-1.5 px-2.5 py-1 rounded-full text-[10.5px] font-mono"
                style={{ background: 'var(--bg-surface)', color: 'var(--text-muted)' }}
              >
                <Globe size={10.5} />
                <span>支持 http / https</span>
              </div>
            </div>
          )}

          {loading && (
            <div className="absolute top-0 left-0 right-0 h-[2px] overflow-hidden pointer-events-none">
              <div
                className="h-full w-1/3"
                style={{
                  background: 'var(--accent)',
                  animation: 'cove-browser-progress 1.1s ease-in-out infinite',
                }}
              />
            </div>
          )}

          {error && (
            <div
              className="absolute inset-0 z-10 flex items-center justify-center p-6"
              style={{ background: 'var(--bg-canvas)' }}
            >
              <div
                className="w-full max-w-[360px] rounded-xl px-4 py-3.5"
                style={{ background: 'var(--bg-surface)', boxShadow: 'var(--shadow-card)' }}
              >
                <div className="flex items-center gap-2 mb-1.5" style={{ color: 'var(--status-err)' }}>
                  <AlertCircle size={14} />
                  <span className="text-[13px] font-semibold">网页加载失败</span>
                </div>
                <div className="text-[12px] leading-relaxed break-words" style={{ color: 'var(--text-secondary)' }}>
                  {error}
                </div>
                <div className="flex items-center gap-2 mt-3.5">
                  <button
                    type="button"
                    onClick={reload}
                    className="inline-flex items-center gap-1.5 h-7 px-2.5 rounded-lg text-[12px] font-medium cursor-pointer hover:opacity-90"
                    style={{ background: 'var(--ink-bg)', color: 'var(--ink-fg)' }}
                  >
                    <RefreshCw size={11.5} />
                    <span>重新加载</span>
                  </button>
                  <button
                    type="button"
                    onClick={() => url && openInExternalBrowser(url)}
                    className="inline-flex items-center gap-1.5 h-7 px-2.5 rounded-lg border text-[12px] cursor-pointer hover:bg-[var(--bg-hover)]"
                    style={{ borderColor: 'var(--border-strong)', color: 'var(--text-secondary)' }}
                  >
                    <ExternalLink size={11.5} />
                    <span>系统浏览器打开</span>
                  </button>
                </div>
              </div>
            </div>
          )}

          {loading && !error && (
            <div
              className="absolute bottom-3 left-1/2 -translate-x-1/2 inline-flex items-center gap-1.5 px-2.5 py-1 rounded-full text-[11px] pointer-events-none"
              style={{
                background: 'var(--bg-elevated)',
                color: 'var(--text-muted)',
                boxShadow: 'var(--shadow-card)',
              }}
            >
              <Loader2 size={11.5} className="animate-spin" />
              <span className="max-w-[240px] truncate">正在加载 {hostOf(url || '')}</span>
            </div>
          )}
        </div>

        {/* Status Footer */}
        <div
          className="h-7 px-3 flex items-center justify-between gap-2 border-t shrink-0 select-none"
          style={{
            background: 'var(--bg-surface)',
            borderColor: 'var(--border-subtle)',
            color: 'var(--text-muted)',
          }}
        >
          <span className="text-[10.5px] font-mono truncate min-w-0">
            {title || (url ? hostOf(url) : '尚未打开网页')}
          </span>
          <span
            className="text-[10.5px] inline-flex items-center gap-1 shrink-0"
            title={
              directMode
                ? '本地开发服务直连，保留 Cookie、脚本与热更新能力'
                : '内置浏览器不会携带系统浏览器登录态'
            }
          >
            <Info size={10.5} />
            <span>
              {directMode ? '本地直连 · 登录态可用' : '受站点安全策略限制，登录态可能不可用'}
            </span>
          </span>
        </div>
      </div>
    </div>
  );
};
