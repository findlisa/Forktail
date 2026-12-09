import React, { useEffect, useState } from 'react';
import { Check, Code2, Copy, Eye, FileText, Loader2, X } from 'lucide-react';
import { api } from '../api';
import type { WorkspaceFileContent } from '../types';
import { MarkdownView } from './MarkdownView';

interface FilePreviewDrawerProps {
  worktreeId: string | null;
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

export const FilePreviewDrawer: React.FC<FilePreviewDrawerProps> = ({
  worktreeId,
  repoId,
  isLead,
  filePath,
  onClose,
}) => {
  const [loading, setLoading] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const [file, setFile] = useState<WorkspaceFileContent | null>(null);
  const [showRaw, setShowRaw] = useState(false);
  const [copied, setCopied] = useState(false);

  useEffect(() => {
    if (!filePath) return;
    const onKeyDown = (e: KeyboardEvent) => {
      if (e.key === 'Escape') onClose();
    };
    window.addEventListener('keydown', onKeyDown);
    return () => window.removeEventListener('keydown', onKeyDown);
  }, [filePath, onClose]);

  useEffect(() => {
    if (!filePath) {
      setFile(null);
      setError(null);
      return;
    }
    let cancelled = false;
    setLoading(true);
    setError(null);
    setShowRaw(false);

    const loader =
      isLead && repoId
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
  }, [filePath, worktreeId, repoId, isLead]);

  if (!filePath) return null;

  const isMarkdown = file?.ext === '.md' || file?.ext === '.mdx' || filePath.toLowerCase().endsWith('.md');

  const handleCopy = async () => {
    if (!file?.content) return;
    try {
      await navigator.clipboard.writeText(file.content);
      setCopied(true);
      setTimeout(() => setCopied(false), 1600);
    } catch {
      // ignore
    }
  };

  return (
    <div
      className="fixed inset-0 z-50 flex justify-end"
      style={{ background: 'rgba(15, 23, 42, 0.28)' }}
      onMouseDown={onClose}
    >
      <div
        className="w-full max-w-[680px] h-full flex flex-col border-l"
        style={{
          background: 'var(--bg-elevated)',
          borderColor: 'var(--border-strong)',
          boxShadow: 'var(--shadow-modal)',
        }}
        onMouseDown={(e) => e.stopPropagation()}
      >
        {/* Header */}
        <div
          className="px-4 py-3 flex items-center justify-between gap-3 border-b shrink-0"
          style={{ borderColor: 'var(--border)' }}
        >
          <div className="flex items-center gap-2.5 min-w-0">
            <span
              className="w-7 h-7 rounded-lg flex items-center justify-center shrink-0"
              style={{ background: 'var(--accent-soft)', color: 'var(--accent)' }}
            >
              <FileText size={15} />
            </span>
            <div className="min-w-0">
              <div className="text-[13.5px] font-semibold truncate" style={{ color: 'var(--text-primary)' }}>
                {file?.name || filePath.split('/').pop()}
              </div>
              <div className="text-[11.5px] font-mono truncate flex items-center gap-2" style={{ color: 'var(--text-muted)' }}>
                <span>{file?.path || filePath}</span>
                {file && <span>· {formatSize(file.size)}</span>}
              </div>
            </div>
          </div>

          <div className="flex items-center gap-1.5 shrink-0">
            {isMarkdown && file && !file.binary && (
              <button
                type="button"
                onClick={() => setShowRaw((v) => !v)}
                className="inline-flex items-center gap-1 px-2.5 py-1 rounded-lg border text-[12px] font-medium cursor-pointer hover:bg-[var(--bg-hover)]"
                style={{ borderColor: 'var(--border)', color: 'var(--text-secondary)' }}
              >
                {showRaw ? <Eye size={13} /> : <Code2 size={13} />}
                <span>{showRaw ? '渲染预览' : '源码'}</span>
              </button>
            )}
            {file && !file.binary && (
              <button
                type="button"
                onClick={handleCopy}
                className="inline-flex items-center gap-1 px-2.5 py-1 rounded-lg border text-[12px] font-medium cursor-pointer hover:bg-[var(--bg-hover)]"
                style={{ borderColor: 'var(--border)', color: 'var(--text-secondary)' }}
              >
                {copied ? <Check size={13} /> : <Copy size={13} />}
                <span>{copied ? '已复制' : '复制'}</span>
              </button>
            )}
            <button
              type="button"
              onClick={onClose}
              className="p-1.5 rounded-lg hover:bg-[var(--bg-hover)] cursor-pointer"
              style={{ color: 'var(--text-secondary)' }}
              title="关闭 (Esc)"
            >
              <X size={16} />
            </button>
          </div>
        </div>

        {/* Body */}
        <div className="flex-1 min-h-0 overflow-y-auto px-6 py-5" style={{ background: 'var(--bg-canvas)' }}>
          {loading ? (
            <div className="h-full flex items-center justify-center gap-2 text-[13px]" style={{ color: 'var(--text-muted)' }}>
              <Loader2 size={16} className="animate-spin" />
              <span>正在读取文件...</span>
            </div>
          ) : error ? (
            <div
              className="rounded-xl border px-4 py-3 text-[13px]"
              style={{ borderColor: '#fca5a5', background: 'rgba(239, 68, 68, 0.06)', color: '#dc2626' }}
            >
              {error}
            </div>
          ) : !file ? null : file.binary ? (
            <div className="py-12 text-center text-[13px]" style={{ color: 'var(--text-muted)' }}>
              此文件为二进制文件 ({formatSize(file.size)})，暂不支持文本预览。
            </div>
          ) : (
            <>
              {file.truncated && (
                <div
                  className="mb-4 px-3 py-2 rounded-lg text-[12px] border"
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
                <MarkdownView content={file.content} />
              ) : (
                <pre
                  className="m-0 p-4 rounded-xl border overflow-x-auto text-[12.5px] leading-[1.6] font-mono"
                  style={{
                    background: 'var(--code-bg)',
                    borderColor: 'var(--border)',
                    color: 'var(--text-primary)',
                  }}
                >
                  <code>{file.content}</code>
                </pre>
              )}
            </>
          )}
        </div>
      </div>
    </div>
  );
};
