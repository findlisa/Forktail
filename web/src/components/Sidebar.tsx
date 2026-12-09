import React, { useState } from 'react';
import {
  ChevronDown,
  ChevronRight,
  Crown,
  FolderGit2,
  GitBranch,
  Plus,
  Settings2,
  Trash2,
} from 'lucide-react';
import type { AdapterStatus, Repo, Session, Worktree } from '../types';

interface SidebarProps {
  repos: Repo[];
  worktrees: Worktree[];
  sessions: Session[];
  adapters: AdapterStatus[];
  activeWorktreeId: string | null;
  changeCounts: Record<string, number>;
  selectedRepoFilter: string | 'all';
  onSelectRepoFilter: (id: string | 'all') => void;
  onSelectWorktree: (wtId: string) => void;
  onSelectLead: (repo: Repo) => void;
  onConfigureLead: (repo: Repo, adapterId: string, model: string) => Promise<void> | void;
  onOpenAddRepo: () => void;
  onOpenNewWorktree: (repo: Repo) => void;
  onDeleteRepo: (repo: Repo) => void;
  onDeleteWorktree: (wt: Worktree) => void;
}

function worktreeStatus(wtSessions: Session[]): 'running' | 'waiting' | 'idle' {
  if (wtSessions.some((s) => s.status === 'waiting')) return 'waiting';
  if (wtSessions.some((s) => s.status === 'running' || s.status === 'starting')) return 'running';
  return 'idle';
}

function statusDotColor(status: 'running' | 'waiting' | 'idle'): string {
  switch (status) {
    case 'running':
      return '#10b981';
    case 'waiting':
      return '#f59e0b';
    default:
      return '#94a3b8';
  }
}

export const Sidebar: React.FC<SidebarProps> = ({
  repos,
  worktrees,
  sessions,
  adapters,
  activeWorktreeId,
  changeCounts,
  selectedRepoFilter,
  onSelectRepoFilter,
  onSelectWorktree,
  onSelectLead,
  onConfigureLead,
  onOpenAddRepo,
  onOpenNewWorktree,
  onDeleteRepo,
  onDeleteWorktree,
}) => {
  const [collapsedRepos, setCollapsedRepos] = useState<Record<string, boolean>>({});
  const [editingLeadRepoId, setEditingLeadRepoId] = useState<string | null>(null);
  const adapterMap = new Map(adapters.map((a) => [a.id, a]));

  const toggleRepo = (id: string) => {
    setCollapsedRepos((prev) => ({ ...prev, [id]: !prev[id] }));
  };

  const visibleRepos = selectedRepoFilter === 'all' ? repos : repos.filter((r) => r.id === selectedRepoFilter);

  return (
    <aside
      className="w-[256px] shrink-0 h-full flex flex-col border-r select-none"
      style={{ background: 'var(--bg-sidebar)', borderColor: 'var(--border)' }}
    >
      {/* Project Filter Pills */}
      <div className="px-2.5 pt-2.5 pb-2 border-b" style={{ borderColor: 'var(--border)' }}>
        <div className="flex items-center gap-1.5 overflow-x-auto pb-0.5">
          <button
            type="button"
            onClick={() => onSelectRepoFilter('all')}
            className="px-2.5 py-1 rounded-full text-[11.5px] font-medium shrink-0 transition-colors cursor-pointer"
            style={{
              background: selectedRepoFilter === 'all' ? 'var(--accent)' : 'var(--bg-hover)',
              color: selectedRepoFilter === 'all' ? '#ffffff' : 'var(--text-secondary)',
            }}
          >
            全部 ({repos.length})
          </button>
          {repos.map((r) => {
            const active = selectedRepoFilter === r.id;
            return (
              <button
                key={r.id}
                type="button"
                onClick={() => onSelectRepoFilter(r.id)}
                className="inline-flex items-center gap-1.5 px-2.5 py-1 rounded-full text-[11.5px] font-medium shrink-0 transition-colors cursor-pointer max-w-[130px]"
                style={{
                  background: active ? 'var(--bg-active)' : 'var(--bg-hover)',
                  color: active ? 'var(--text-primary)' : 'var(--text-secondary)',
                  outline: active ? `1px solid ${r.color}` : 'none',
                }}
                title={r.rootPath}
              >
                <span className="w-2 h-2 rounded-full shrink-0" style={{ background: r.color }} />
                <span className="truncate">{r.name}</span>
              </button>
            );
          })}
        </div>
      </div>

      {/* Repo -> Lead + Worktree Tree */}
      <div className="flex-1 min-h-0 overflow-y-auto px-2 py-2 space-y-2.5">
        {visibleRepos.length === 0 ? (
          <div className="px-3 py-8 text-center">
            <FolderGit2 size={28} className="mx-auto mb-2 opacity-40" />
            <div className="text-[12.5px] font-medium mb-1">尚未添加 Git 项目</div>
            <div className="text-[11.5px]" style={{ color: 'var(--text-muted)' }}>
              点击下方「+ 添加项目」开始管理主控 Agent 与隔离 Worktree
            </div>
          </div>
        ) : (
          visibleRepos.map((repo) => {
            const collapsed = !!collapsedRepos[repo.id];
            const leadWt = worktrees.find((w) => w.repoId === repo.id && w.isLead);
            const regularWts = worktrees.filter((w) => w.repoId === repo.id && !w.isLead);
            const leadSessions = leadWt ? sessions.filter((s) => s.worktreeId === leadWt.id) : [];
            const leadStatus = worktreeStatus(leadSessions);
            const isLeadActive = !!leadWt && leadWt.id === activeWorktreeId;

            const leadAdapterId = repo.leadAdapterId || 'claude-deepseek';
            const leadAdapter = adapterMap.get(leadAdapterId);
            const leadModel = repo.leadModel || leadAdapter?.defaultModel || '';
            const isEditingLead = editingLeadRepoId === repo.id;

            return (
              <div key={repo.id} className="space-y-1">
                {/* Repo Header Row */}
                <div className="group flex items-center gap-1 px-1.5 py-1 rounded-md hover:bg-[var(--bg-hover)]">
                  <button
                    type="button"
                    onClick={() => toggleRepo(repo.id)}
                    className="flex items-center gap-1.5 flex-1 min-w-0 text-left cursor-pointer"
                  >
                    {collapsed ? (
                      <ChevronRight size={13} style={{ color: 'var(--text-muted)' }} />
                    ) : (
                      <ChevronDown size={13} style={{ color: 'var(--text-muted)' }} />
                    )}
                    <span className="w-2.5 h-2.5 rounded-sm shrink-0" style={{ background: repo.color }} />
                    <span className="text-[12.5px] font-semibold truncate">{repo.name}</span>
                  </button>

                  <button
                    type="button"
                    onClick={() => onOpenNewWorktree(repo)}
                    className="p-1 rounded hover:bg-[var(--bg-active)] cursor-pointer"
                    style={{ color: 'var(--text-secondary)' }}
                    title={`在 ${repo.name} 下新建 Worktree`}
                  >
                    <Plus size={13} />
                  </button>
                  <button
                    type="button"
                    onClick={() => onDeleteRepo(repo)}
                    className="p-1 rounded opacity-0 group-hover:opacity-100 hover:text-red-500 cursor-pointer transition-opacity"
                    style={{ color: 'var(--text-muted)' }}
                    title="从 Cove 移除此项目（不删除本地文件）"
                  >
                    <Trash2 size={12} />
                  </button>
                </div>

                {!collapsed && (
                  <div className="pl-2.5 space-y-1">
                    {/* Highlighted Project Lead Agent Row */}
                    <div
                      className="rounded-lg border transition-colors"
                      style={{
                        background: isLeadActive ? 'var(--bg-active)' : 'var(--bg-elevated)',
                        borderColor: isLeadActive ? 'var(--accent)' : 'var(--border)',
                      }}
                    >
                      <div
                        onClick={() => onSelectLead(repo)}
                        className="group px-2.5 py-2 flex items-center gap-1.5 cursor-pointer"
                      >
                        <span
                          className={`w-2 h-2 rounded-full shrink-0 ${leadStatus === 'running' ? 'animate-pulse-dot' : ''}`}
                          style={{ background: leadWt ? statusDotColor(leadStatus) : '#d97706' }}
                        />
                        <Crown size={13} className="shrink-0" style={{ color: '#d97706' }} />
                        <div className="flex-1 min-w-0">
                          <div className="text-[12.5px] font-semibold truncate" style={{ color: 'var(--text-primary)' }}>
                            主控 Agent
                          </div>
                          <div className="text-[10.5px] font-mono truncate" style={{ color: 'var(--text-muted)' }}>
                            {leadAdapter?.name || leadAdapterId}
                            {leadModel ? ` · ${leadModel}` : ''}
                          </div>
                        </div>
                        <button
                          type="button"
                          onClick={(e) => {
                            e.stopPropagation();
                            setEditingLeadRepoId(isEditingLead ? null : repo.id);
                          }}
                          className="p-1 rounded hover:bg-[var(--bg-hover)] cursor-pointer transition-colors"
                          style={{ color: isEditingLead ? 'var(--accent)' : 'var(--text-muted)' }}
                          title="配置此项目的主控 Agent CLI 与模型"
                        >
                          <Settings2 size={12.5} />
                        </button>
                      </div>

                      {/* Quick Lead CLI & Model Config Drawer */}
                      {isEditingLead && (
                        <div
                          className="px-2.5 pb-2.5 pt-2 border-t space-y-1.5"
                          style={{ borderColor: 'var(--border)' }}
                          onClick={(e) => e.stopPropagation()}
                        >
                          <div className="text-[10.5px] font-semibold uppercase tracking-wide" style={{ color: 'var(--text-muted)' }}>
                            主控 CLI &amp; 模型
                          </div>
                          <select
                            value={leadAdapterId}
                            onChange={(e) => {
                              const nextAdId = e.target.value;
                              const nextAd = adapterMap.get(nextAdId);
                              onConfigureLead(repo, nextAdId, nextAd?.defaultModel || '');
                            }}
                            className="w-full px-2 py-1 rounded-md border text-[11.5px] outline-none"
                            style={{
                              background: 'var(--bg-canvas)',
                              borderColor: 'var(--border-strong)',
                              color: 'var(--text-primary)',
                            }}
                          >
                            {adapters.map((ad) => (
                              <option key={ad.id} value={ad.id}>
                                {ad.name}
                              </option>
                            ))}
                          </select>

                          {leadAdapter && leadAdapter.models.length > 0 && (
                            <select
                              value={leadModel}
                              onChange={(e) => onConfigureLead(repo, leadAdapterId, e.target.value)}
                              className="w-full px-2 py-1 rounded-md border text-[11.5px] font-mono outline-none"
                              style={{
                                background: 'var(--bg-canvas)',
                                borderColor: 'var(--border-strong)',
                                color: 'var(--text-primary)',
                              }}
                            >
                              {leadAdapter.models.map((m) => (
                                <option key={m} value={m}>
                                  {m}
                                </option>
                              ))}
                            </select>
                          )}
                        </div>
                      )}
                    </div>

                    {/* Regular Worktrees */}
                    {regularWts.length === 0 ? (
                      <button
                        type="button"
                        onClick={() => onOpenNewWorktree(repo)}
                        className="w-full text-left px-2.5 py-1.5 rounded-md text-[11.5px] italic hover:bg-[var(--bg-hover)] cursor-pointer"
                        style={{ color: 'var(--text-muted)' }}
                      >
                        + 新建隔离 Worktree...
                      </button>
                    ) : (
                      regularWts.map((wt) => {
                        const isActive = wt.id === activeWorktreeId;
                        const wtSessions = sessions.filter((s) => s.worktreeId === wt.id);
                        const status = worktreeStatus(wtSessions);
                        const diffCount = changeCounts[wt.id] ?? 0;
                        const isLeadWorker = wtSessions.some((s) => !!s.parentSessionId);

                        return (
                          <div
                            key={wt.id}
                            onClick={() => onSelectWorktree(wt.id)}
                            className="group rounded-lg px-2.5 py-2 cursor-pointer transition-colors"
                            style={{
                              background: isActive ? 'var(--bg-active)' : 'transparent',
                            }}
                          >
                            <div className="flex items-center gap-1.5">
                              <span
                                className={`w-2 h-2 rounded-full shrink-0 ${status === 'running' ? 'animate-pulse-dot' : ''}`}
                                style={{ background: statusDotColor(status) }}
                                title={status}
                              />
                              <GitBranch size={12} className="shrink-0 opacity-65" />
                              <span className="text-[12.5px] font-medium truncate flex-1">{wt.name}</span>
                              {isLeadWorker && (
                                <span
                                  className="text-[9.5px] font-semibold uppercase tracking-wide px-1.5 py-0.2 rounded-full shrink-0"
                                  style={{
                                    background: 'rgba(217, 119, 6, 0.12)',
                                    color: '#b45309',
                                  }}
                                  title="由项目主控 Agent 派发的子 Worker"
                                >
                                  Worker
                                </span>
                              )}
                              {diffCount > 0 && (
                                <span
                                  className="text-[10.5px] font-mono px-1.5 py-0.2 rounded-full shrink-0"
                                  style={{ background: 'var(--accent-soft)', color: 'var(--accent)' }}
                                  title={`${diffCount} 个变更文件`}
                                >
                                  {diffCount}
                                </span>
                              )}
                              <button
                                type="button"
                                onClick={(e) => {
                                  e.stopPropagation();
                                  onDeleteWorktree(wt);
                                }}
                                className="p-0.5 rounded opacity-0 group-hover:opacity-100 hover:text-red-500 cursor-pointer transition-opacity shrink-0"
                                style={{ color: 'var(--text-muted)' }}
                                title="关闭会话并清理此 Worktree"
                              >
                                <Trash2 size={12} />
                              </button>
                            </div>

                            <div
                              className="mt-0.5 pl-3.5 text-[11px] font-mono truncate"
                              style={{ color: 'var(--text-muted)' }}
                              title={wt.branch}
                            >
                              {wt.branch}
                            </div>

                            {wtSessions.length > 0 && (
                              <div className="mt-1.5 pl-3.5 flex flex-wrap gap-1">
                                {wtSessions.slice(0, 3).map((s) => {
                                  const ad = adapterMap.get(s.adapterId);
                                  const label = ad?.name?.split(' ')[0] || s.adapterId;
                                  return (
                                    <span
                                      key={s.id}
                                      className="inline-flex items-center gap-1 px-1.5 py-0.2 rounded text-[10px] font-medium"
                                      style={{
                                        background: 'var(--bg-canvas)',
                                        border: '1px solid var(--border)',
                                        color: 'var(--text-secondary)',
                                      }}
                                    >
                                      <span
                                        className="w-1.5 h-1.5 rounded-full"
                                        style={{
                                          background:
                                            s.status === 'running'
                                              ? '#10b981'
                                              : s.status === 'waiting'
                                                ? '#f59e0b'
                                                : '#94a3b8',
                                        }}
                                      />
                                      <span>{label}</span>
                                    </span>
                                  );
                                })}
                              </div>
                            )}
                          </div>
                        );
                      })
                    )}
                  </div>
                )}
              </div>
            );
          })
        )}
      </div>

      {/* Bottom Add Project Button */}
      <div className="p-2.5 border-t" style={{ borderColor: 'var(--border)' }}>
        <button
          type="button"
          onClick={onOpenAddRepo}
          className="w-full flex items-center justify-center gap-1.5 py-1.5 px-3 rounded-lg border text-[12.5px] font-medium transition-colors cursor-pointer hover:opacity-90"
          style={{
            background: 'var(--bg-canvas)',
            borderColor: 'var(--border-strong)',
            color: 'var(--text-primary)',
          }}
        >
          <Plus size={14} />
          <span>添加项目</span>
        </button>
      </div>
    </aside>
  );
};
