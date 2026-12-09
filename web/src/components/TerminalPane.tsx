import React, { useEffect, useRef, useState } from 'react';
import { Terminal } from '@xterm/xterm';
import { FitAddon } from '@xterm/addon-fit';
import { WebLinksAddon } from '@xterm/addon-web-links';
import type { Session, ThemeMode } from '../types';
import { wsURL } from '../api';

const LIGHT_XTERM_THEME = {
  background: '#ffffff',
  foreground: '#171c28',
  cursor: '#2563eb',
  cursorAccent: '#ffffff',
  selectionBackground: '#cfe0ff',
  black: '#1f2937',
  red: '#c81e1e',
  green: '#047857',
  yellow: '#b45309',
  blue: '#1d4ed8',
  magenta: '#7e22ce',
  cyan: '#0e7490',
  white: '#4b5563',
  brightBlack: '#6b7280',
  brightRed: '#dc2626',
  brightGreen: '#059669',
  brightYellow: '#d97706',
  brightBlue: '#2563eb',
  brightMagenta: '#9333ea',
  brightCyan: '#0891b2',
  brightWhite: '#111827',
};

const DARK_XTERM_THEME = {
  background: '#0e1118',
  foreground: '#e6edf7',
  cursor: '#60a5fa',
  cursorAccent: '#0e1118',
  selectionBackground: '#264270',
  black: '#1e2430',
  red: '#f87171',
  green: '#34d399',
  yellow: '#fbbf24',
  blue: '#60a5fa',
  magenta: '#c084fc',
  cyan: '#22d3ee',
  white: '#d1d5db',
  brightBlack: '#64748b',
  brightRed: '#fca5a5',
  brightGreen: '#6ee7b7',
  brightYellow: '#fcd34d',
  brightBlue: '#93c5fd',
  brightMagenta: '#d8b4fe',
  brightCyan: '#67e8f9',
  brightWhite: '#f8fafc',
};

interface TerminalPaneProps {
  session: Session;
  theme: ThemeMode;
}

export const TerminalPane: React.FC<TerminalPaneProps> = ({ session, theme }) => {
  const containerRef = useRef<HTMLDivElement>(null);
  const termRef = useRef<Terminal | null>(null);
  const wsRef = useRef<WebSocket | null>(null);
  const [connState, setConnState] = useState<'connecting' | 'connected' | 'exited' | 'closed'>('connecting');
  const [exitCode, setExitCode] = useState<number | null>(null);

  useEffect(() => {
    const el = containerRef.current;
    if (!el) return;

    const term = new Terminal({
      cursorBlink: true,
      fontSize: 13,
      lineHeight: 1.32,
      fontFamily: '"Cascadia Mono", "Cascadia Code", "Consolas", monospace',
      theme: theme === 'dark' ? DARK_XTERM_THEME : LIGHT_XTERM_THEME,
      scrollback: 5000,
      convertEol: false,
    });
    const fitAddon = new FitAddon();
    const linksAddon = new WebLinksAddon();
    term.loadAddon(fitAddon);
    term.loadAddon(linksAddon);
    term.open(el);
    termRef.current = term;

    const sendResize = (ws: WebSocket | null) => {
      try {
        fitAddon.fit();
        if (ws && ws.readyState === WebSocket.OPEN && term.cols > 0 && term.rows > 0) {
          ws.send(JSON.stringify({ type: 'resize', cols: term.cols, rows: term.rows }));
        }
      } catch {
        // ignore layout race
      }
    };

    setConnState('connecting');
    setExitCode(null);

    const ws = new WebSocket(wsURL(`/ws/sessions/${encodeURIComponent(session.id)}?autostart=1`));
    wsRef.current = ws;

    ws.onopen = () => {
      setConnState('connected');
      setTimeout(() => sendResize(ws), 40);
      term.focus();
    };

    ws.onmessage = (ev) => {
      try {
        const frame = JSON.parse(ev.data);
        if (frame.type === 'replay' && typeof frame.data === 'string') {
          term.write(frame.data);
        } else if (frame.type === 'output' && typeof frame.data === 'string') {
          term.write(frame.data);
        } else if (frame.type === 'exit') {
          const code = typeof frame.code === 'number' ? frame.code : 0;
          setExitCode(code);
          setConnState('exited');
          term.writeln(`\r\n\x1b[90m[Process exited with code ${code}]\x1b[0m`);
        }
      } catch {
        // ignore malformed frames
      }
    };

    ws.onclose = () => {
      setConnState((prev) => (prev === 'exited' ? 'exited' : 'closed'));
    };

    const dataDisp = term.onData((data) => {
      if (ws.readyState === WebSocket.OPEN) {
        ws.send(JSON.stringify({ type: 'input', data }));
      }
    });

    const ro = new ResizeObserver(() => {
      sendResize(ws);
    });
    ro.observe(el);

    return () => {
      ro.disconnect();
      dataDisp.dispose();
      try {
        ws.close();
      } catch {
        // ignore
      }
      wsRef.current = null;
      term.dispose();
      termRef.current = null;
    };
  }, [session.id]);

  // Dynamically update theme without tearing down the WebSocket or terminal buffer.
  useEffect(() => {
    if (termRef.current) {
      termRef.current.options.theme = theme === 'dark' ? DARK_XTERM_THEME : LIGHT_XTERM_THEME;
    }
  }, [theme]);

  return (
    <div className="relative flex-1 min-h-0 flex flex-col" style={{ background: 'var(--bg-canvas)' }}>
      <div ref={containerRef} className="flex-1 min-h-0 w-full overflow-hidden" />
      {connState !== 'connected' && (
        <div
          className="px-3 py-1 text-[11.5px] flex items-center justify-between border-t"
          style={{
            background: 'var(--bg-surface)',
            borderColor: 'var(--border)',
            color: 'var(--text-muted)',
          }}
        >
          <span>
            {connState === 'connecting'
              ? '正在连接 ConPTY 终端...'
              : connState === 'exited'
                ? `终端进程已退出 (exit ${exitCode ?? 0})`
                : '终端连接已断开'}
          </span>
          <span className="font-mono">PID {session.pid ?? '-'}</span>
        </div>
      )}
    </div>
  );
};
