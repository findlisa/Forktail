import React, { useEffect, useState } from 'react';
import { FileCode2, RefreshCw, X } from 'lucide-react';
import { api } from '../api';
import type { DiffResult, FileChange } from '../types';

interface DiffDrawerProps {
  worktreeId: string | null;
  files: FileChange[];
  loading: boolean;
  onRefresh: () => void;
  onClose: () => void;
}

export const DiffDrawer: React.FC<DiffDrawerProps> = ({
  worktreeId,
  files,
  loading,
  onRefresh,
  onClose,
}) => {
  const [selectedFile, setSelectedFile] = useState<string | null>(null);
  const [diff, setDiff] = useState<DiffResult | null>(null);
  const [diffLoading, setDiffLoading] = useState(false);

  useEffect(() => {
    setSelectedFile(null);
    setDiff(null);
  }, [worktreeId]);

  useEffect(() => {
    if (!worktreeId || !selectedFile) return;
    let cancelled = false;
    setDiffLoading(true);
    api
      .getFileDiff(worktreeId, selectedFile)
      .then((res) => {
        if (!cancelled) setDiff(res);
      })
      .catch(() => {
        if (!cancelled) setDiff(null);
      })
      .finally(() => {
        if (!cancelled) setDiffLoading(false);
      });
    return () => {
      cancelled = true;
    };
  }, [worktreeId, selectedFile]);

  const statusColor = (st: string) => {
    switch (st) {
      case 'A':
      case '?':
        return '#059669';
      case 'D':
        return '#dc2626';
      default:
        return '#d97706';
    }
  };

  return (
    <aside
      className="w-[340px] shrink-0 h-full flex flex-col border-l"
      style={{ background: 'var(--bg-surface)', borderColor: 'var(--border)' }}
    >
      <div
        className="h-10 px-3 flex items-center justify-between border-b shrink-0"
        style={{ borderColor: 'var(--border)' }}
      >
        <div className="flex items-center gap-1.5 text-[12.5px] font-semibold">
          <FileCode2 size={14} style={{ color: 'var(--accent)' }} />
          <span>Git 变更 ({files.length})</span>
        </div>
        <div className="flex items-center gap-1">
          <button
            type="button"
            onClick={onRefresh}
            className="p-1 rounded hover:bg-[var(--bg-hover)] cursor-pointer"
            style={{ color: 'var(--text-secondary)' }}
            title="刷新变更"
          >
            <RefreshCw size={13} className={loading ? 'animate-spin' : ''} />
          </button>
          <button
            type="button"
            onClick={onClose}
            className="p-1 rounded hover:bg-[var(--bg-hover)] cursor-pointer"
            style={{ color: 'var(--text-secondary)' }}
            title="收起 (Ctrl+D)"
          >
            <X size={14} />
          </button>
        </div>
      </div>

      {/* Changed files list */}
      <div className="max-h-[40%] overflow-y-auto border-b" style={{ borderColor: 'var(--border)' }}>
        {!worktreeId ? (
          <div className="p-4 text-[12px] text-center" style={{ color: 'var(--text-muted)' }}>
            请先选择一个 Worktree
          </div>
        ) : files.length === 0 ? (
          <div className="p-4 text-[12px] text-center" style={{ color: 'var(--text-muted)' }}>
            当前工作区干净，无未提交变更
          </div>
        ) : (
          <div className="py-1">
            {files.map((f) => {
              const active = selectedFile === f.path;
              return (
                <button
                  key={f.path}
                  type="button"
                  onClick={() => setSelectedFile(f.path)}
                  className="w-full px-3 py-1.5 flex items-center gap-2 text-left text-[12px] transition-colors cursor-pointer"
                  style={{
                    background: active ? 'var(--bg-active)' : 'transparent',
                  }}
                >
                  <span
                    className="font-mono text-[11px] font-bold w-3.5 text-center shrink-0"
                    style={{ color: statusColor(f.status) }}
                  >
                    {f.status}
                  </span>
                  <span className="font-mono truncate flex-1" title={f.path}>
                    {f.path}
                  </span>
                  <span className="font-mono text-[11px] shrink-0 flex items-center gap-1">
                    {f.additions > 0 && <span style={{ color: '#059669' }}>+{f.additions}</span>}
                    {f.deletions > 0 && <span style={{ color: '#dc2626' }}>-{f.deletions}</span>}
                  </span>
                </button>
              );
            })}
          </div>
        )}
      </div>

      {/* Unified Diff Preview */}
      <div className="flex-1 min-h-0 overflow-auto p-2 font-mono text-[11.5px]" style={{ background: 'var(--bg-canvas)' }}>
        {!selectedFile ? (
          <div className="h-full flex items-center justify-center text-[12px]" style={{ color: 'var(--text-muted)' }}>
            点击上方文件查看 Diff
          </div>
        ) : diffLoading ? (
          <div className="p-4 text-[12px]" style={{ color: 'var(--text-muted)' }}>
            加载 Diff 中...
          </div>
        ) : !diff || !diff.diff ? (
          <div className="p-4 text-[12px]" style={{ color: 'var(--text-muted)' }}>
            无可显示的文本差异
          </div>
        ) : (
          <div className="space-y-0">
            {diff.truncated && (
              <div
                className="mb-2 px-2 py-1 rounded text-[11px]"
                style={{ background: 'var(--accent-soft)', color: 'var(--accent)' }}
              >
                内容超过 256 KB，已截断显示
              </div>
            )}
            {diff.diff.split('\n').map((line, idx) => {
              let bg = 'transparent';
              let color = 'var(--text-primary)';
              if (line.startsWith('+') && !line.startsWith('+++')) {
                bg = 'var(--diff-add-bg)';
                color = 'var(--diff-add-text)';
              } else if (line.startsWith('-') && !line.startsWith('---')) {
                bg = 'var(--diff-del-bg)';
                color = 'var(--diff-del-text)';
              } else if (line.startsWith('@@')) {
                bg = 'var(--diff-hunk-bg)';
                color = 'var(--diff-hunk-text)';
              } else if (line.startsWith('diff --git') || line.startsWith('---') || line.startsWith('+++')) {
                color = 'var(--text-muted)';
              }
              return (
                <div
                  key={idx}
                  className="px-1.5 whitespace-pre leading-[1.45]"
                  style={{ background: bg, color }}
                >
                  {line || ' '}
                </div>
              );
            })}
          </div>
        )}
      </div>
    </aside>
  );
};
