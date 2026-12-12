import React, { useMemo, useState } from 'react';
import {
  ArrowUpRight,
  Bot,
  Crown,
  GitBranch,
  Loader2,
  Plus,
  RefreshCw,
  Send,
  X,
} from 'lucide-react';
import { getAdapterDisplayDefault, getAdapterModelInfos } from '../api';
import type { AdapterStatus, WorkerSummary } from '../types';

interface LeadWorkersStripProps {
  repoName: string;
  workers: WorkerSummary[];
  adapters: AdapterStatus[];
  loading: boolean;
  onRefresh: () => void;
  onJumpToWorker: (worker: WorkerSummary) => void;
  onDispatchWorker: (payload: {
    name: string;
    adapterId: string;
    model: string;
    prompt: string;
  }) => Promise<void>;
}

function workerStatusColor(status: string): string {
  switch (status) {
    case 'running':
    case 'starting':
      return '#10b981';
    case 'waiting':
      return '#f59e0b';
    default:
      return '#94a3b8';
  }
}

function workerStatusLabel(status: string): string {
  switch (status) {
    case 'running':
    case 'starting':
      return '运行中';
    case 'waiting':
      return '等待输入';
    case 'exited':
      return '已结束';
    default:
      return '空闲';
  }
}

export const LeadWorkersStrip: React.FC<LeadWorkersStripProps> = ({
  repoName,
  workers,
  adapters,
  loading,
  onRefresh,
  onJumpToWorker,
  onDispatchWorker,
}) => {
  const [dispatchOpen, setDispatchOpen] = useState(false);
  const [name, setName] = useState('');
  const activeAdapters = useMemo(() => {
    const avail = adapters.filter((a) => a.available && a.kind !== 'shell');
    return avail.length > 0 ? avail : adapters.filter((a) => a.kind !== 'shell');
  }, [adapters]);

  const [adapterId, setAdapterId] = useState(
    () =>
      adapters.find((a) => a.id === 'claude' && a.available)?.id ||
      adapters.find((a) => a.available && a.kind !== 'shell')?.id ||
      adapters[0]?.id ||
      'claude',
  );
  const [model, setModel] = useState('');
  const [prompt, setPrompt] = useState('');
  const [submitting, setSubmitting] = useState(false);

  const selectedAdapter = adapters.find((a) => a.id === adapterId);
  const selectedModelOptions = getAdapterModelInfos(selectedAdapter);
  const selectedDefaultModel = getAdapterDisplayDefault(selectedAdapter);

  const handleSubmit = async (e: React.FormEvent) => {
    e.preventDefault();
    if (!name.trim() || !prompt.trim() || submitting) return;
    setSubmitting(true);
    try {
      await onDispatchWorker({
        name: name.trim(),
        adapterId,
        model: model.trim() || selectedAdapter?.defaultModel || '',
        prompt: prompt.trim(),
      });
      setName('');
      setPrompt('');
      setDispatchOpen(false);
    } finally {
      setSubmitting(false);
    }
  };

  return (
    <div
      className="border-b px-4 py-2.5 shrink-0"
      style={{ background: 'var(--bg-surface)', borderColor: 'var(--border)' }}
    >
      <div className="max-w-[820px] mx-auto">
        <div className="flex items-center justify-between gap-2">
          <div className="flex items-center gap-2 min-w-0">
            <span
              className="inline-flex items-center gap-1 px-2 py-0.5 rounded-full text-[11.5px] font-semibold shrink-0"
              style={{ background: 'rgba(217, 119, 6, 0.12)', color: '#b45309' }}
            >
              <Crown size={12} />
              <span>主控编排</span>
            </span>
            <span className="text-[12.5px] truncate" style={{ color: 'var(--text-secondary)' }}>
              {repoName} · {workers.length > 0 ? `${workers.length} 个子 Worker` : '可通过对话或右侧按钮派发隔离 Worktree 子 Worker'}
            </span>
          </div>

          <div className="flex items-center gap-1.5 shrink-0">
            <button
              type="button"
              onClick={onRefresh}
              className="p-1.5 rounded-lg hover:bg-[var(--bg-hover)] cursor-pointer transition-colors"
              style={{ color: 'var(--text-muted)' }}
              title="刷新子 Worker 状态"
            >
              <RefreshCw size={13} className={loading ? 'animate-spin' : ''} />
            </button>
            <button
              type="button"
              onClick={() => setDispatchOpen((v) => !v)}
              className="inline-flex items-center gap-1 px-2.5 py-1 rounded-lg border text-[12px] font-medium cursor-pointer transition-colors hover:bg-[var(--bg-hover)]"
              style={{
                background: dispatchOpen ? 'var(--accent-soft)' : 'var(--bg-elevated)',
                borderColor: dispatchOpen ? 'var(--accent)' : 'var(--border-strong)',
                color: dispatchOpen ? 'var(--accent)' : 'var(--text-primary)',
              }}
            >
              {dispatchOpen ? <X size={12.5} /> : <Plus size={12.5} />}
              <span>{dispatchOpen ? '取消' : '派发 Worker'}</span>
            </button>
          </div>
        </div>

        {/* Inline Quick-Dispatch Form */}
        {dispatchOpen && (
          <form
            onSubmit={handleSubmit}
            className="mt-2.5 p-3 rounded-xl border space-y-2.5"
            style={{ background: 'var(--bg-elevated)', borderColor: 'var(--border-strong)' }}
          >
            <div className="grid grid-cols-1 sm:grid-cols-3 gap-2">
              <input
                type="text"
                value={name}
                onChange={(e) => setName(e.target.value)}
                placeholder="任务名 / 分支名 (如 fix-auth)"
                required
                className="px-2.5 py-1.5 rounded-lg border text-[12.5px] outline-none"
                style={{
                  background: 'var(--bg-canvas)',
                  borderColor: 'var(--border)',
                  color: 'var(--text-primary)',
                }}
              />
              <select
                value={adapterId}
                onChange={(e) => {
                  const next = e.target.value;
                  setAdapterId(next);
                  const ad = adapters.find((a) => a.id === next);
                  setModel(ad?.defaultModel || '');
                }}
                className="px-2.5 py-1.5 rounded-lg border text-[12.5px] outline-none"
                style={{
                  background: 'var(--bg-canvas)',
                  borderColor: 'var(--border)',
                  color: 'var(--text-primary)',
                }}
              >
                {activeAdapters.map((ad) => (
                  <option key={ad.id} value={ad.id}>
                    {ad.name}
                  </option>
                ))}
              </select>
              <select
                value={model}
                onChange={(e) => setModel(e.target.value)}
                className="px-2.5 py-1.5 rounded-lg border text-[12.5px] font-mono outline-none"
                style={{
                  background: 'var(--bg-canvas)',
                  borderColor: 'var(--border)',
                  color: 'var(--text-primary)',
                }}
              >
                <option value="">
                  {selectedDefaultModel ? `CLI 默认 (${selectedDefaultModel})` : '跟随 CLI 默认模型'}
                </option>
                {selectedModelOptions.map((m) => (
                  <option key={m.id} value={m.id}>
                    {m.id}
                  </option>
                ))}
              </select>
            </div>
            <div className="flex items-center gap-2">
              <input
                type="text"
                value={prompt}
                onChange={(e) => setPrompt(e.target.value)}
                placeholder="输入交给该隔离 Worktree Worker 的任务指令..."
                required
                className="flex-1 min-w-0 px-2.5 py-1.5 rounded-lg border text-[12.5px] outline-none"
                style={{
                  background: 'var(--bg-canvas)',
                  borderColor: 'var(--border)',
                  color: 'var(--text-primary)',
                }}
              />
              <button
                type="submit"
                disabled={submitting || !name.trim() || !prompt.trim()}
                className="inline-flex items-center gap-1.5 px-3 py-1.5 rounded-lg text-[12px] font-medium text-white cursor-pointer disabled:opacity-45 shrink-0"
                style={{ background: 'var(--accent)' }}
              >
                {submitting ? <Loader2 size={13} className="animate-spin" /> : <Send size={12.5} />}
                <span>启动</span>
              </button>
            </div>
          </form>
        )}

        {/* Sub-Worker Cards */}
        {workers.length > 0 && (
          <div className="mt-2.5 grid grid-cols-1 sm:grid-cols-2 gap-2">
            {workers.map((w) => {
              const running = w.status === 'running' || w.status === 'starting';
              return (
                <div
                  key={w.session.id}
                  className="rounded-xl border px-3 py-2.5 flex items-start justify-between gap-2.5 transition-colors"
                  style={{
                    background: 'var(--bg-elevated)',
                    borderColor: 'var(--border)',
                  }}
                >
                  <div className="min-w-0 flex-1 space-y-1">
                    <div className="flex items-center gap-1.5">
                      <span
                        className={`w-2 h-2 rounded-full shrink-0 ${running ? 'animate-pulse-dot' : ''}`}
                        style={{ background: workerStatusColor(w.status) }}
                      />
                      <span className="text-[13px] font-semibold truncate" style={{ color: 'var(--text-primary)' }}>
                        {w.session.title || w.worktree.name}
                      </span>
                      <span
                        className="text-[10.5px] px-1.5 py-0.2 rounded-full shrink-0"
                        style={{
                          background: running ? 'rgba(16, 185, 129, 0.12)' : 'var(--bg-surface)',
                          color: running ? '#059669' : 'var(--text-muted)',
                        }}
                      >
                        {workerStatusLabel(w.status)}
                      </span>
                    </div>

                    <div className="flex flex-wrap items-center gap-2 text-[11px] font-mono" style={{ color: 'var(--text-muted)' }}>
                      <span className="inline-flex items-center gap-1 truncate max-w-[160px]">
                        <GitBranch size={11} />
                        {w.branch}
                      </span>
                      <span className="inline-flex items-center gap-1 truncate max-w-[140px]">
                        <Bot size={11} />
                        {w.session.model || w.session.adapterId}
                      </span>
                      {w.changedFiles > 0 && (
                        <span className="inline-flex items-center gap-1">
                          <span>{w.changedFiles} 文件</span>
                          {w.additions > 0 && <span style={{ color: '#059669' }}>+{w.additions}</span>}
                          {w.deletions > 0 && <span style={{ color: '#dc2626' }}>-{w.deletions}</span>}
                        </span>
                      )}
                    </div>

                    {w.latestSummary && (
                      <div className="text-[11px] truncate" style={{ color: 'var(--text-muted)' }}>
                        Worker 自述：{w.latestSummary}
                      </div>
                    )}
                    {w.changedPaths?.length ? (
                      <div className="text-[11px] truncate" style={{ color: 'var(--text-secondary)' }} title={w.changedPaths.join('\n')}>
                        Git 确认未提交：{w.changedPaths.slice(0, 3).join('、')}{w.changedPaths.length > 3 ? ` 等 ${w.changedPaths.length} 个文件` : ''}
                      </div>
                    ) : !running ? (
                      <div className="text-[11px]" style={{ color: 'var(--text-muted)' }}>
                        {w.gitStatusAvailable ? 'Git 状态：没有未提交改动' : 'Git 状态：未取得，无法核实改动'}
                      </div>
                    ) : null}
                  </div>

                  <button
                    type="button"
                    onClick={() => onJumpToWorker(w)}
                    className="inline-flex items-center gap-1 px-2.5 py-1 rounded-lg border text-[12px] font-medium shrink-0 cursor-pointer hover:bg-[var(--bg-hover)] transition-colors"
                    style={{
                      borderColor: 'var(--border-strong)',
                      color: 'var(--text-primary)',
                      background: 'var(--bg-canvas)',
                    }}
                  >
                    <span>查看</span>
                    <ArrowUpRight size={12.5} />
                  </button>
                </div>
              );
            })}
          </div>
        )}
      </div>
    </div>
  );
};
