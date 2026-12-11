import React, { createContext, useCallback, useContext, useEffect, useMemo, useState } from 'react';
import { normalizeBrowserUrl, openInExternalBrowser } from '../browserUrl';

export interface AppBrowserApi {
  /** Opens the given URL in the docked in-app browser panel. */
  open: (url: string) => void;
  /** Toggles the panel (opening the start page when nothing is loaded yet). */
  toggle: () => void;
  close: () => void;
  navigate: (url: string) => void;
  back: () => void;
  forward: () => void;
  isOpen: boolean;
  currentUrl: string | null;
  canGoBack: boolean;
  canGoForward: boolean;
  width: number;
  setWidth: (width: number) => void;
}

const fallbackApi: AppBrowserApi = {
  open: (url) => {
    const normalized = normalizeBrowserUrl(url);
    if (normalized) openInExternalBrowser(normalized);
  },
  toggle: () => {},
  close: () => {},
  navigate: () => {},
  back: () => {},
  forward: () => {},
  isOpen: false,
  currentUrl: null,
  canGoBack: false,
  canGoForward: false,
  width: 520,
  setWidth: () => {},
};

const AppBrowserContext = createContext<AppBrowserApi>(fallbackApi);

/** Access the in-app browser from anywhere; falls back to the system browser outside App. */
export function useAppBrowser(): AppBrowserApi {
  return useContext(AppBrowserContext);
}

const DEFAULT_BROWSER_WIDTH = 520;
const MIN_BROWSER_WIDTH = 340;
const MAX_BROWSER_WIDTH = 920;
const CHAT_MIN_WIDTH = 380;
const SIDEBAR_RESERVE = 340;

function clampBrowserWidth(value: number): number {
  const viewportLimit =
    typeof window === 'undefined'
      ? MAX_BROWSER_WIDTH
      : window.innerWidth - CHAT_MIN_WIDTH - SIDEBAR_RESERVE;
  return Math.max(MIN_BROWSER_WIDTH, Math.min(MAX_BROWSER_WIDTH, viewportLimit, value));
}

function readStoredBrowserWidth(): number {
  try {
    const saved = Number.parseInt(window.localStorage.getItem('cove.browserWidth') || '', 10);
    if (Number.isFinite(saved) && saved >= MIN_BROWSER_WIDTH && saved <= MAX_BROWSER_WIDTH) {
      return clampBrowserWidth(saved);
    }
  } catch {
    // ignore storage restrictions
  }
  return clampBrowserWidth(DEFAULT_BROWSER_WIDTH);
}

interface BrowserNavState {
  entries: string[];
  index: number;
}

/**
 * Hosts the in-app browser state above the whole app. The panel itself is rendered by
 * App as a docked flex column so the conversation narrows instead of being covered.
 */
export const AppBrowserProvider: React.FC<{ children: React.ReactNode }> = ({ children }) => {
  const [isOpen, setIsOpen] = useState(false);
  const [nav, setNav] = useState<BrowserNavState>({ entries: [], index: -1 });
  const [width, setWidth] = useState<number>(readStoredBrowserWidth);

  const navigate = useCallback((raw: string) => {
    const url = normalizeBrowserUrl(raw);
    if (!url) return;
    setNav((prev) => {
      if (prev.entries[prev.index] === url) return prev;
      const entries = [...prev.entries.slice(0, prev.index + 1), url];
      return { entries, index: entries.length - 1 };
    });
  }, []);

  const open = useCallback(
    (raw: string) => {
      const url = normalizeBrowserUrl(raw);
      if (!url) return;
      navigate(url);
      setIsOpen(true);
    },
    [navigate],
  );

  const close = useCallback(() => setIsOpen(false), []);
  const toggle = useCallback(() => setIsOpen((prev) => !prev), []);

  const back = useCallback(() => {
    setNav((prev) => (prev.index > 0 ? { ...prev, index: prev.index - 1 } : prev));
  }, []);

  const forward = useCallback(() => {
    setNav((prev) =>
      prev.index >= 0 && prev.index < prev.entries.length - 1 ? { ...prev, index: prev.index + 1 } : prev,
    );
  }, []);

  const handleWidthChange = useCallback((next: number) => {
    setWidth(clampBrowserWidth(next));
  }, []);

  useEffect(() => {
    try {
      window.localStorage.setItem('cove.browserWidth', String(width));
    } catch {
      // ignore storage restrictions
    }
  }, [width]);

  useEffect(() => {
    const onResize = () => setWidth((prev) => clampBrowserWidth(prev));
    window.addEventListener('resize', onResize);
    return () => window.removeEventListener('resize', onResize);
  }, []);

  const currentUrl = nav.index >= 0 ? nav.entries[nav.index] : null;

  const api = useMemo<AppBrowserApi>(
    () => ({
      open,
      toggle,
      close,
      navigate,
      back,
      forward,
      isOpen,
      currentUrl,
      canGoBack: nav.index > 0,
      canGoForward: nav.index >= 0 && nav.index < nav.entries.length - 1,
      width,
      setWidth: handleWidthChange,
    }),
    [open, toggle, close, navigate, back, forward, isOpen, currentUrl, nav, width, handleWidthChange],
  );

  return <AppBrowserContext.Provider value={api}>{children}</AppBrowserContext.Provider>;
};
