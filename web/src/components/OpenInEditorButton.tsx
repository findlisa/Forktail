import React, { useEffect, useRef, useState } from 'react';
import { Check, ChevronDown, Code2, Copy, Folder, Settings2 } from 'lucide-react';
import type { EditorId, ExternalEditor } from '../types';

export function editorActionLabel(id: EditorId): string {
  switch (id) {
    case 'vscode':
      return '在 VS Code 中打开';
    case 'explorer':
      return '在资源管理器中打开';
    default:
      return '在 IDEA 中打开';
  }
}

export function editorShortName(id: EditorId): string {
  switch (id) {
    case 'vscode':
      return 'VS Code';
    case 'explorer':
      return '资源管理器';
    default:
      return 'IDEA';
  }
}

/** Compact brand marks for IntelliJ IDEA / VS Code / Explorer. */
export const EditorLogo: React.FC<{ id: EditorId; size?: number; className?: string }> = ({
  id,
  size = 16,
  className = '',
}) => {
  if (id === 'vscode') {
    return (
      <svg
        width={size}
        height={size}
        viewBox="0 0 24 24"
        className={`shrink-0 block ${className}`}
        aria-hidden="true"
      >
        <rect width="24" height="24" rx="5" fill="#007ACC" />
        <path
          d="m9 7-4 5 4 5M15 7l4 5-4 5"
          fill="none"
          stroke="#fff"
          strokeWidth="2"
          strokeLinecap="round"
          strokeLinejoin="round"
        />
      </svg>
    );
  }
  if (id === 'explorer') {
    return (
      <span
        className={`shrink-0 inline-flex items-center justify-center ${className}`}
        style={{ width: size, height: size, color: '#D9A21B' }}
        aria-hidden="true"
      >
        <Folder size={Math.max(10, size - 2)} strokeWidth={1.9} />
      </span>
    );
  }
  return (
    <span
      className={`shrink-0 inline-flex items-center justify-center font-extrabold leading-none text-white ${className}`}
      style={{
        width: size,
        height: size,
        borderRadius: Math.max(3, Math.round(size * 0.24)),
        fontSize: Math.max(6, size * 0.4),
        letterSpacing: '-0.4px',
        background: 'linear-gradient(135deg,#0B7CFA 0%,#7A5AF8 46%,#FE2857 100%)',
        boxShadow: 'inset 0 0 0 1px rgba(255,255,255,.18)',
      }}
      aria-hidden="true"
    >
      IJ
    </span>
  );
};

interface OpenInEditorButtonProps {
  editors?: ExternalEditor[];
  /** Effective editor used by the primary action. */
  defaultEditorId: EditorId;
  targetPath?: string;
  onOpen: (id: EditorId) => void;
  onManage?: () => void;
  /** Sidebar variant: one hover icon, no dropdown. */
  compact?: boolean;
  compactTitle?: string;
  compactClassName?: string;
}

export const OpenInEditorButton: React.FC<OpenInEditorButtonProps> = ({
  editors = [],
  defaultEditorId,
  targetPath,
  onOpen,
  onManage = () => {},
  compact = false,
  compactTitle,
  compactClassName = '',
}) => {
  const [open, setOpen] = useState(false);
  const wrapRef = useRef<HTMLDivElement>(null);

  const current = editors.find((ed) => ed.id === defaultEditorId) || editors[0];

  useEffect(() => {
    if (!open) return;
    const onDown = (e: MouseEvent) => {
      if (wrapRef.current && !wrapRef.current.contains(e.target as Node)) {
        setOpen(false);
      }
    };
    const onKey = (e: KeyboardEvent) => {
      if (e.key === 'Escape') setOpen(false);
    };
    document.addEventListener('mousedown', onDown);
    document.addEventListener('keydown', onKey);
    return () => {
      document.removeEventListener('mousedown', onDown);
      document.removeEventListener('keydown', onKey);
    };
  }, [open]);

  if (compact) {
    return (
      <button
        type="button"
        onClick={(e) => {
          e.stopPropagation();
          onOpen(defaultEditorId);
        }}
        className={`w-5 h-5 rounded inline-flex items-center justify-center cursor-pointer hover:bg-[var(--bg-hover)] transition-colors ${compactClassName}`}
        style={{ color: 'var(--text-muted)' }}
        title={compactTitle || editorActionLabel(defaultEditorId)}
        aria-label={compactTitle || editorActionLabel(defaultEditorId)}
      >
        <Code2 size={14} strokeWidth={1.8} />
      </button>
    );
  }

  const handlePrimary = () => {
    if (current?.available) {
      onOpen(current.id);
      return;
    }
    setOpen((v) => !v);
  };

  return (
    <div ref={wrapRef} className="relative shrink-0">
      <div
        className="flex items-stretch h-7 rounded-[8px] overflow-hidden"
        style={{ background: 'var(--bg-elevated)', boxShadow: 'var(--shadow-card)' }}
      >
        <button
          type="button"
          onClick={handlePrimary}
          className="flex items-center gap-1.5 pl-[7px] pr-2.5 text-[12px] font-medium cursor-pointer transition-colors hover:bg-[var(--bg-hover)] whitespace-nowrap"
          style={{ color: 'var(--text-primary)' }}
          title={current ? `${editorActionLabel(current.id)}当前目录` : '在编辑器中打开'}
        >
          {current && <EditorLogo id={current.id} size={16} />}
          <span>{current ? editorActionLabel(current.id) : '在编辑器中打开'}</span>
        </button>
        <button
          type="button"
          onClick={() => setOpen((v) => !v)}
          className="w-[23px] grid place-items-center border-l cursor-pointer transition-colors hover:bg-[var(--bg-hover)]"
          style={{ borderColor: 'var(--border)', color: 'var(--text-muted)' }}
          title="选择其他编辑器"
          aria-label="选择其他编辑器"
          aria-haspopup="menu"
          aria-expanded={open}
        >
          <ChevronDown size={11} strokeWidth={2} />
        </button>
      </div>

      {open && (
        <div
          role="menu"
          className="cove-pop absolute top-[34px] right-0 z-50 w-[296px] p-[5px] rounded-[12px]"
          style={{ background: 'var(--bg-elevated)', boxShadow: 'var(--shadow-popover)' }}
        >
          <div
            className="px-2 pt-1.5 pb-1 text-[10px] font-semibold uppercase tracking-[0.05em]"
            style={{ color: 'var(--text-muted)' }}
          >
            在编辑器中打开
          </div>

          {editors.map((ed, idx) => (
            <React.Fragment key={ed.id}>
              {ed.id === 'explorer' && idx > 0 && (
                <div className="my-1 mx-1.5 h-px" style={{ background: 'var(--border)' }} />
              )}
              <button
                type="button"
                role="menuitem"
                disabled={!ed.available}
                title={ed.available ? ed.path || ed.name : '未检测到启动器，可在设置中检查安装'}
                onClick={() => {
                  setOpen(false);
                  onOpen(ed.id);
                }}
                className="w-full h-[31px] flex items-center gap-2 px-2 rounded-[7px] text-[12px] cursor-pointer hover:bg-[var(--bg-hover)] disabled:cursor-not-allowed whitespace-nowrap"
                style={{
                  color: 'var(--text-primary)',
                  opacity: ed.available ? 1 : 0.48,
                  background: ed.id === current?.id ? 'var(--bg-hover)' : 'transparent',
                }}
              >
                <EditorLogo id={ed.id} size={15} />
                <span className="flex-1 min-w-0 truncate text-left">{ed.name}</span>
                {ed.id === current?.id ? (
                  <Check size={13} strokeWidth={2.2} style={{ color: 'var(--accent)' }} />
                ) : !ed.available ? (
                  <span className="text-[10.5px] shrink-0" style={{ color: 'var(--text-muted)' }}>
                    未检测
                  </span>
                ) : ed.id === 'explorer' ? (
                  <span className="text-[10.5px] shrink-0" style={{ color: 'var(--text-muted)' }}>
                    系统内置
                  </span>
                ) : (
                  <span className="text-[10.5px] shrink-0" style={{ color: 'var(--text-muted)' }}>
                    已检测
                  </span>
                )}
              </button>
            </React.Fragment>
          ))}

          <div className="my-1 mx-1.5 h-px" style={{ background: 'var(--border)' }} />
          <button
            type="button"
            role="menuitem"
            onClick={() => {
              setOpen(false);
              onManage();
            }}
            className="w-full h-[31px] flex items-center gap-2 px-2 rounded-[7px] text-[12px] cursor-pointer hover:bg-[var(--bg-hover)] whitespace-nowrap"
            style={{ color: 'var(--text-primary)' }}
          >
            <Settings2 size={14} style={{ color: 'var(--text-muted)' }} />
            <span className="flex-1 text-left">管理外部编辑器…</span>
          </button>

          {targetPath && (
            <div
              className="mt-1 mb-0.5 mx-0.5 px-2 pt-1.5 pb-2 rounded-[8px]"
              style={{ background: 'var(--bg-surface)' }}
            >
              <div className="text-[9.5px] font-semibold uppercase tracking-[0.04em]" style={{ color: 'var(--text-muted)' }}>
                将要打开
              </div>
              <div className="mt-1 flex items-center gap-1.5 min-w-0">
                <Folder size={11.5} className="shrink-0" style={{ color: 'var(--text-muted)' }} />
                <span
                  className="flex-1 min-w-0 truncate font-mono text-[10px]"
                  style={{ color: 'var(--text-secondary)' }}
                  title={targetPath}
                >
                  {targetPath}
                </span>
                <button
                  type="button"
                  onClick={() => {
                    navigator.clipboard?.writeText(targetPath).catch(() => {});
                  }}
                  className="w-[18px] h-[18px] shrink-0 grid place-items-center rounded cursor-pointer hover:bg-[var(--bg-hover)]"
                  style={{ color: 'var(--text-muted)' }}
                  title="复制路径"
                  aria-label="复制路径"
                >
                  <Copy size={10.5} />
                </button>
              </div>
            </div>
          )}
        </div>
      )}
    </div>
  );
};
