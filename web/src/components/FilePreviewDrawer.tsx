import React, { useEffect, useMemo, useRef, useState } from 'react';
import {
  Check,
  ChevronDown,
  ChevronUp,
  Code2,
  Copy,
  Eye,
  FileCode2,
  FileText,
  Loader2,
  Search,
  WrapText,
  X,
} from 'lucide-react';
import { api } from '../api';
import type { WorkspaceFileContent } from '../types';
import { MarkdownView } from './MarkdownView';

interface FilePreviewDrawerProps {
  worktreeId: string | null;
  preferWorktreeId?: string | null;
  repoId: string | null;
  isLead?: boolean;
  filePath: string | null;
  onClose: () => void;
}

function formatSize(bytes: number): string {
  if (bytes >= 1024 * 1024) return `${(bytes / (1024 * 1024)).toFixed(1)} MB`;
  if (bytes >= 1024) return `${(bytes / 1024).toFixed(1)} KB`;
  return `${bytes} B`;
}

function renderHighlightedLine(line: string, query: string): React.ReactNode {
  if (!query) return line || ' ';
  const lowerLine = line.toLowerCase();
  const lowerQ = query.toLowerCase();
  if (!lowerLine.includes(lowerQ)) return line || ' ';
  const parts: React.ReactNode[] = [];
  let pos = 0;
  let idx = lowerLine.indexOf(lowerQ, pos);
  let key = 0;
  while (idx >= 0) {
    if (idx > pos) parts.push(line.slice(pos, idx));
    parts.push(
      <mark
        key={key++}
        style={{
          background: 'rgba(245, 158, 11, 0.34)',
          color: 'inherit',
          borderRadius: '2px',
          padding: '0 1px',
        }}
      >
        {line.slice(idx, idx + query.length)}
      </mark>,
    );
    pos = idx + query.length;
    idx = lowerLine.indexOf(lowerQ, pos);
  }
  if (pos < line.length) parts.push(line.slice(pos));
  return parts;
}

export const FilePreviewDrawer: React.FC<FilePreviewDrawerProps> = ({
  worktreeId,
  preferWorktreeId,
  repoId,
  isLead,
  filePath,
  onClose,
}) => {
  const [loading, setLoading] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const [file, setFile] = useState<WorkspaceFileContent | null>(null);
  const [showRaw, setShowRaw] = useState(false);
  const [wrapLines, setWrapLines] = useState(false);
  const [copiedContent, setCopiedContent] = useState(false);
  const [copiedPath, setCopiedPath] = useState(false);

  // In-file search
  const [searchOpen, setSearchOpen] = useState(false);
  const [searchQuery, setSearchQuery] = useState('');
  const [activeMatchIdx, setActiveMatchIdx] = useState(0);
  const searchInputRef = useRef<HTMLInputElement>(null);
  const lineRefs = useRef<Record<number, HTMLDivElement | null>>({});

  useEffect(() => {
    if (!filePath) return;
    const onKeyDown = (e: KeyboardEvent) => {
      if ((e.ctrlKey || e.metaKey) && e.key.toLowerCase() === 'f') {
        e.preventDefault();
        setSearchOpen(true);
        setShowRaw(true);
        setTimeout(() => searchInputRef.current?.focus(), 20);
        return;
      }
      if (e.key === 'Escape') {
        if (searchOpen) {
          setSearchOpen(false);
          setSearchQuery('');
        } else {
          onClose();
        }
      }
    };
    window.addEventListener('keydown', onKeyDown);
    return () => window.removeEventListener('keydown', onKeyDown);
  }, [filePath, onClose, searchOpen]);

  useEffect(() => {
    if (!filePath) {
      setFile(null);
      setError(null);
      setSearchOpen(false);
      setSearchQuery('');
      return;
    }
    let cancelled = false;
    setLoading(true);
    setError(null);
    setShowRaw(false);
    setSearchOpen(false);
    setSearchQuery('');

    const loader =
      preferWorktreeId
        ? api.readWorktreeFile(preferWorktreeId, filePath)
        : isLead && repoId
          ? api.readRepoFile(repoId, filePath)
          : worktreeId
            ? api.readWorktreeFile(worktreeId, filePath)
            : repoId
              ? api.readRepoFile(repoId, filePath)
              : Promise.reject(new Error('未选择工作区'));

    loader
      .then((res) => {
        if (!cancelled) setFile(res);
      })
      .catch((err) => {
        if (!cancelled) {
          setFile(null);
          setError(err.message || '无法加载文件内容');
        }
      })
      .finally(() => {
        if (!cancelled) setLoading(false);
      });

    return () => {
      cancelled = true;
    };
  }, [filePath, worktreeId, preferWorktreeId, repoId, isLead]);

  const lines = useMemo(() => {
    if (!file?.content) return [];
    return file.content.replace(/\r\n/g, '\n').split('\n');
  }, [file?.content]);

  const matchingLineIndices = useMemo(() => {
    const q = searchQuery.trim().toLowerCase();
    if (!q) return [];
    const out: number[] = [];
    lines.forEach((line, idx) => {
      if (line.toLowerCase().includes(q)) out.push(idx);
    });
    return out;
  }, [lines, searchQuery]);

  useEffect(() => {
    setActiveMatchIdx(0);
  }, [searchQuery]);

  useEffect(() => {
    if (matchingLineIndices.length === 0) return;
    const lineIdx = matchingLineIndices[activeMatchIdx % matchingLineIndices.length];
    const el = lineRefs.current[lineIdx];
    el?.scrollIntoView({ behavior: 'smooth', block: 'center' });
  }, [activeMatchIdx, matchingLineIndices]);

  if (!filePath) return null;

  const isMarkdown = file?.ext === '.md' || file?.ext === '.mdx' || filePath.toLowerCase().endsWith('.md');

  const handleCopyContent = async () => {
    if (!file?.content) return;
    try {
      await navigator.clipboard.writeText(file.content);
      setCopiedContent(true);
      setTimeout(() => setCopiedContent(false), 1600);
    } catch {
      // ignore
    }
  };

  const handleCopyPath = async () => {
    const target = file?.path || filePath;
    if (!target) return;
    try {
      await navigator.clipboard.writeText(target);
      setCopiedPath(true);
      setTimeout(() => setCopiedPath(false), 1600);
    } catch {
      // ignore
    }
  };

  const activeLineIndex =
    matchingLineIndices.length > 0 ? matchingLineIndices[activeMatchIdx % matchingLineIndices.length] : -1;

  return (
    <div
      className="fixed inset-0 z-50 flex items-center justify-center p-3 sm:p-6 backdrop-blur-[2px]"
      style={{ background: 'var(--backdrop)' }}
      onMouseDown={onClose}
    >
      <div
        className="cove-pop w-[94vw] max-w-[1140px] h-[86vh] rounded-2xl flex flex-col overflow-hidden"
        style={{
          background: 'var(--bg-canvas)',
          boxShadow: 'var(--shadow-modal)',
        }}
        onMouseDown={(e) => e.stopPropagation()}
      >
        {/* Spacious IDE-style Header */}
        <div
          className="px-5 py-3 flex items-center justify-between gap-3 border-b shrink-0"
          style={{ borderColor: 'var(--border)', background: 'var(--bg-surface)' }}
        >
          <div className="flex items-center gap-3 min-w-0">
            <span
              className="w-8 h-8 rounded-xl flex items-center justify-center shrink-0"
              style={{ background: 'var(--accent-soft)', color: 'var(--accent)' }}
            >
              {isMarkdown ? <FileText size={16} /> : <FileCode2 size={16} />}
            </span>
            <div className="min-w-0">
              <div className="flex items-center gap-2">
                <span className="text-[14px] font-semibold truncate" style={{ color: 'var(--text-primary)' }}>
                  {file?.name || filePath.split('/').pop()}
                </span>
                {file && !file.binary && (
                  <span
                    className="text-[11px] font-mono px-2 py-0.2 rounded-full shrink-0"
                    style={{ background: 'var(--bg-elevated)', color: 'var(--text-muted)', border: '1px solid var(--border)' }}
                  >
                    {lines.length} 行 · {formatSize(file.size)}
                  </span>
                )}
                {file?.sourceWorktree && (
                  <span
                    className="text-[11px] font-mono px-2 py-0.2 rounded-full shrink-0"
                    style={{ background: 'var(--accent-soft)', color: 'var(--accent)' }}
                    title={file.sourceBranch ? `分支 ${file.sourceBranch}` : undefined}
                  >
                    Worktree: {file.sourceWorktree}
                  </span>
                )}
              </div>
              <div className="text-[11.5px] font-mono truncate mt-0.5" style={{ color: 'var(--text-muted)' }}>
                {file?.path || filePath}
              </div>
            </div>
          </div>

          <div className="flex items-center gap-1.5 shrink-0 flex-wrap">
            {isMarkdown && file && !file.binary && (
              <button
                type="button"
                onClick={() => setShowRaw((v) => !v)}
                className="inline-flex items-center gap-1.5 px-2.5 py-1.5 rounded-lg border text-[12px] font-medium cursor-pointer hover:bg-[var(--bg-hover)] transition-colors"
                style={{
                  background: 'var(--bg-elevated)',
                  borderColor: 'var(--border)',
                  color: 'var(--text-secondary)',
                }}
              >
                {showRaw ? <Eye size={13} /> : <Code2 size={13} />}
                <span>{showRaw ? '渲染阅读' : '源码'}</span>
              </button>
            )}

            {file && !file.binary && (!isMarkdown || showRaw) && (
              <button
                type="button"
                onClick={() => setWrapLines((v) => !v)}
                className="inline-flex items-center gap-1 px-2.5 py-1.5 rounded-lg border text-[12px] font-medium cursor-pointer hover:bg-[var(--bg-hover)] transition-colors"
                style={{
                  background: wrapLines ? 'var(--accent-soft)' : 'var(--bg-elevated)',
                  borderColor: wrapLines ? 'var(--accent)' : 'var(--border)',
                  color: wrapLines ? 'var(--accent)' : 'var(--text-secondary)',
                }}
                title="切换自动换行"
              >
                <WrapText size={13} />
                <span className="hidden sm:inline">换行</span>
              </button>
            )}

            {file && !file.binary && (
              <button
                type="button"
                onClick={() => {
                  setSearchOpen((v) => {
                    const next = !v;
                    if (next) {
                      if (isMarkdown) setShowRaw(true);
                      setTimeout(() => searchInputRef.current?.focus(), 20);
                    } else {
                      setSearchQuery('');
                    }
                    return next;
                  });
                }}
                className="inline-flex items-center gap-1 px-2.5 py-1.5 rounded-lg border text-[12px] font-medium cursor-pointer hover:bg-[var(--bg-hover)] transition-colors"
                style={{
                  background: searchOpen ? 'var(--accent-soft)' : 'var(--bg-elevated)',
                  borderColor: searchOpen ? 'var(--accent)' : 'var(--border)',
                  color: searchOpen ? 'var(--accent)' : 'var(--text-secondary)',
                }}
                title="文件内搜索 (Ctrl+F)"
              >
                <Search size={13} />
                <span className="hidden sm:inline">搜索</span>
              </button>
            )}

            <button
              type="button"
              onClick={handleCopyPath}
              className="inline-flex items-center gap-1 px-2.5 py-1.5 rounded-lg border text-[12px] font-medium cursor-pointer hover:bg-[var(--bg-hover)] transition-colors"
              style={{
                background: 'var(--bg-elevated)',
                borderColor: 'var(--border)',
                color: copiedPath ? 'var(--status-ok)' : 'var(--text-secondary)',
              }}
              title="复制文件路径"
            >
              {copiedPath ? <Check size={13} /> : <Copy size={13} />}
              <span className="hidden md:inline">{copiedPath ? '已复制路径' : '路径'}</span>
            </button>

            {file && !file.binary && (
              <button
                type="button"
                onClick={handleCopyContent}
                className="inline-flex items-center gap-1 px-2.5 py-1.5 rounded-lg border text-[12px] font-medium cursor-pointer hover:bg-[var(--bg-hover)] transition-colors"
                style={{
                  background: 'var(--bg-elevated)',
                  borderColor: 'var(--border)',
                  color: copiedContent ? 'var(--status-ok)' : 'var(--text-secondary)',
                }}
                title="复制文件全文"
              >
                {copiedContent ? <Check size={13} /> : <Copy size={13} />}
                <span>{copiedContent ? '已复制' : '复制全文'}</span>
              </button>
            )}

            <button
              type="button"
              onClick={onClose}
              className="p-1.5 rounded-lg hover:bg-[var(--bg-hover)] cursor-pointer transition-colors"
              style={{ color: 'var(--text-secondary)' }}
              title="关闭 (Esc)"
            >
              <X size={16} />
            </button>
          </div>
        </div>

        {/* Optional In-File Search Bar */}
        {searchOpen && file && !file.binary && (
          <div
            className="px-5 py-2 border-b flex items-center gap-2 shrink-0"
            style={{ borderColor: 'var(--border)', background: 'var(--bg-elevated)' }}
          >
            <Search size={14} style={{ color: 'var(--text-muted)' }} />
            <input
              ref={searchInputRef}
              type="text"
              value={searchQuery}
              onChange={(e) => setSearchQuery(e.target.value)}
              onKeyDown={(e) => {
                if (e.key === 'Enter' && matchingLineIndices.length > 0) {
                  e.preventDefault();
                  setActiveMatchIdx((i) =>
                    e.shiftKey
                      ? (i - 1 + matchingLineIndices.length) % matchingLineIndices.length
                      : (i + 1) % matchingLineIndices.length,
                  );
                }
              }}
              placeholder="在文件中搜索关键词（Enter 下一个 / Shift+Enter 上一个）..."
              className="flex-1 bg-transparent outline-none text-[12.5px] font-mono"
              style={{ color: 'var(--text-primary)' }}
            />
            <span className="text-[11.5px] font-mono shrink-0" style={{ color: 'var(--text-muted)' }}>
              {searchQuery.trim()
                ? matchingLineIndices.length > 0
                  ? `${(activeMatchIdx % matchingLineIndices.length) + 1} / ${matchingLineIndices.length} 行`
                  : '无匹配'
                : ''}
            </span>
            <button
              type="button"
              disabled={matchingLineIndices.length === 0}
              onClick={() =>
                setActiveMatchIdx((i) => (i - 1 + matchingLineIndices.length) % matchingLineIndices.length)
              }
              className="p-1 rounded hover:bg-[var(--bg-hover)] disabled:opacity-40 cursor-pointer"
              style={{ color: 'var(--text-secondary)' }}
            >
              <ChevronUp size={14} />
            </button>
            <button
              type="button"
              disabled={matchingLineIndices.length === 0}
              onClick={() => setActiveMatchIdx((i) => (i + 1) % matchingLineIndices.length)}
              className="p-1 rounded hover:bg-[var(--bg-hover)] disabled:opacity-40 cursor-pointer"
              style={{ color: 'var(--text-secondary)' }}
            >
              <ChevronDown size={14} />
            </button>
            <button
              type="button"
              onClick={() => {
                setSearchOpen(false);
                setSearchQuery('');
              }}
              className="p-1 rounded hover:bg-[var(--bg-hover)] cursor-pointer"
              style={{ color: 'var(--text-muted)' }}
            >
              <X size={13} />
            </button>
          </div>
        )}

        {/* Body */}
        <div className="flex-1 min-h-0 overflow-auto" style={{ background: 'var(--bg-canvas)' }}>
          {loading ? (
            <div className="h-full flex items-center justify-center gap-2 text-[13px]" style={{ color: 'var(--text-muted)' }}>
              <Loader2 size={16} className="animate-spin" />
              <span>正在读取文件...</span>
            </div>
          ) : error ? (
            <div className="p-6">
              <div
                className="rounded-xl border px-4 py-3 text-[13px]"
                style={{ borderColor: '#fca5a5', background: 'rgba(239, 68, 68, 0.06)', color: '#dc2626' }}
              >
                {error}
              </div>
            </div>
          ) : !file ? null : file.binary ? (
            <div className="h-full flex items-center justify-center text-[13px]" style={{ color: 'var(--text-muted)' }}>
              此文件为二进制文件 ({formatSize(file.size)})，暂不支持文本预览。
            </div>
          ) : (
            <>
              {file.truncated && (
                <div
                  className="mx-6 mt-4 px-3.5 py-2 rounded-lg text-[12px] border"
                  style={{
                    background: 'var(--accent-soft)',
                    borderColor: 'var(--border)',
                    color: 'var(--accent)',
                  }}
                >
                  文件大于 256 KB，仅展示前 256 KB 内容。
                </div>
              )}

              {isMarkdown && !showRaw ? (
                <div
                  className="max-w-[840px] mx-auto px-8 py-6"
                  onClick={(e) => {
                    // External links open in the docked browser panel behind this modal,
                    // so close the preview to make the page visible.
                    if ((e.target as HTMLElement).closest('a[href^="http"]')) onClose();
                  }}
                >
                  <MarkdownView content={file.content} />
                </div>
              ) : (
                <div className="py-3 font-mono text-[12.5px] leading-[1.65] min-w-full">
                  {lines.map((line, idx) => {
                    const isFocusedMatch = idx === activeLineIndex;
                    return (
                      <div
                        key={idx}
                        ref={(el) => {
                          lineRefs.current[idx] = el;
                        }}
                        className="flex hover:bg-[var(--bg-hover)]"
                        style={{
                          background: isFocusedMatch ? 'var(--accent-soft)' : undefined,
                        }}
                      >
                        <span
                          className="w-14 shrink-0 pr-4 text-right select-none tabular-nums"
                          style={{ color: 'var(--text-muted)', opacity: 0.72 }}
                        >
                          {idx + 1}
                        </span>
                        <span
                          className={`flex-1 pr-6 ${wrapLines ? 'whitespace-pre-wrap break-all' : 'whitespace-pre'}`}
                          style={{ color: 'var(--text-primary)' }}
                        >
                          {renderHighlightedLine(line, searchQuery.trim())}
                        </span>
                      </div>
                    );
                  })}
                </div>
              )}
            </>
          )}
        </div>
      </div>
    </div>
  );
};
