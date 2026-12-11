import React, { useEffect, useRef, useState } from 'react';
import {
  ChevronDown,
  ChevronRight,
  Folder,
  FolderGit2,
  FolderPlus,
  GitBranch,
  MessageSquare,
  MoreHorizontal,
  PanelLeftClose,
  Plus,
  Settings,
  Sparkles,
  Trash2,
} from 'lucide-react';
import { getAdapterDisplayDefault } from '../api';
import type { AdapterStatus, EditorId, NotificationItem, Repo, Session, Worktree } from '../types';
import { ModelIcon } from './ModelIcon';
import { EditorLogo, OpenInEditorButton } from './OpenInEditorButton';

interface SidebarProps {
  width: number;
  repos: Repo[];
  worktrees: Worktree[];
  sessions: Session[];
  adapters: AdapterStatus[];
  notifications: NotificationItem[];
  activeWorktreeId: string | null;
  activeSessionId: string | null;
  isNewTaskActive: boolean;
  changeCounts: Record<string, number>;
  leadDisplayName: string;
  onCollapseSidebar: () => void;
  onOpenNewTask: (repoId?: string) => void;
  onSelectWorktree: (wtId: string) => void;
  onSelectSession: (wtId: string, sessionId: string) => void;
  onSelectLead: (repo: Repo) => void;
  onOpenAddRepo: () => void;
  onOpenCleanupRepo: (repo: Repo) => void;
  onOpenSettings: () => void;
  defaultEditorId: EditorId;
  editorActionText: string;
  onOpenRepoInEditor: (repo: Repo, editorId?: EditorId) => void;
  onOpenWorktreeInEditor: (wt: Worktree) => void;
  onDeleteRepo: (repo: Repo) => void;
  onDeleteWorktree: (wt: Worktree) => void;
  onDeleteSession: (sessionId: string) => void;
}

function sessionsStatus(list: Session[]): 'running' | 'waiting' | 'idle' {
  if (list.some((s) => s.status === 'waiting')) return 'waiting';
  if (list.some((s) => s.status === 'running' || s.status === 'starting')) return 'running';
  return 'idle';
}

function statusDotColor(status: 'running' | 'waiting' | 'idle'): string {
  switch (status) {
    case 'running':
      return 'var(--status-ok-dot)';
    case 'waiting':
      return 'var(--status-warn-dot)';
    default:
      return 'var(--text-faint)';
  }
}

export const Sidebar: React.FC<SidebarProps> = ({
  width,
  repos,
  worktrees,
  sessions,
  adapters,
  notifications,
  activeWorktreeId,
  activeSessionId,
  isNewTaskActive,
  changeCounts,
  leadDisplayName,
  onCollapseSidebar,
  onOpenNewTask,
  onSelectWorktree,
  onSelectSession,
  onSelectLead,
  onOpenAddRepo,
  onOpenCleanupRepo,
  onOpenSettings,
  defaultEditorId,
  editorActionText,
  onOpenRepoInEditor,
  onOpenWorktreeInEditor,
  onDeleteRepo,
  onDeleteWorktree,
  onDeleteSession,
}) => {
  const [collapsedRepos, setCollapsedRepos] = useState<Record<string, boolean>>({});
  const [collapsedLeads, setCollapsedLeads] = useState<Record<string, boolean>>(() => {
    try {
      const raw = window.localStorage.getItem('cove.collapsedLeads');
      if (raw) return JSON.parse(raw);
    } catch {
      // ignore
    }
    return {};
  });
  const [menuRepoId, setMenuRepoId] = useState<string | null>(null);
  const menuRef = useRef<HTMLDivElement>(null);
  const adapterMap = new Map(adapters.map((a) => [a.id, a]));

  const attentionBySession = new Map<string, string>();
  const attentionByWorktree = new Map<string, string>();
  for (const n of notifications) {
    if (n.read) continue;
    if (n.kind !== 'permission' && n.kind !== 'question' && n.kind !== 'error') continue;
    if (n.sessionId) {
      const prevS = attentionBySession.get(n.sessionId);
      if (!prevS || n.kind === 'permission') attentionBySession.set(n.sessionId, n.kind);
    }
    if (n.worktreeId) {
      const prevW = attentionByWorktree.get(n.worktreeId);
      if (!prevW || n.kind === 'permission') attentionByWorktree.set(n.worktreeId, n.kind);
    }
  }

  useEffect(() => {
    if (!menuRepoId) return;
    const onDown = (e: MouseEvent) => {
      if (menuRef.current && !menuRef.current.contains(e.target as Node)) {
        setMenuRepoId(null);
      }
    };
    window.addEventListener('mousedown', onDown);
    return () => window.removeEventListener('mousedown', onDown);
  }, [menuRepoId]);

  const toggleRepo = (id: string) => {
    setCollapsedRepos((prev) => ({ ...prev, [id]: !prev[id] }));
  };

  const toggleLeadWorkers = (repoId: string) => {
    setCollapsedLeads((prev) => {
      const next = { ...prev, [repoId]: !prev[repoId] };
      try {
        window.localStorage.setItem('cove.collapsedLeads', JSON.stringify(next));
      } catch {
        // ignore
      }
      return next;
    });
  };

  const resolveSessionModel = (sess?: Session): string => {
    if (!sess) return '';
    if (sess.model && sess.model.trim()) return sess.model.trim();
    const ad = adapterMap.get(sess.adapterId);
    return getAdapterDisplayDefault(ad) || '';
  };

  const renderAttentionPill = (kind?: string, hideOnHover = false) => {
    if (!kind) return null;
    const isErr = kind === 'error';
    const label = kind === 'permission' ? '审批' : isErr ? '出错' : '待确认';
    return (
      <span
        className={`text-[10px] font-medium px-1.5 py-[1.5px] rounded-full shrink-0 leading-tight ${
          hideOnHover ? 'group-hover:hidden' : ''
        }`}
        style={{
          background: isErr ? 'var(--status-err-bg)' : 'var(--status-warn-bg)',
          color: isErr ? 'var(--status-err)' : 'var(--status-warn)',
        }}
      >
        {label}
      </span>
    );
  };

  return (
    <aside
      style={{
        width: `${width}px`,
        background: 'var(--bg-sidebar)',
      }}
      className="shrink-0 h-full flex flex-col select-none"
    >
      {/* Full-Height Workspace Header (Clean typographic header — avoids duplicating native titlebar app icon) */}
      <div className="h-12 px-3.5 flex items-center justify-between gap-2 shrink-0">
        <div className="flex items-center gap-2 min-w-0">
          <span
            className="font-semibold text-[13.5px] tracking-[-0.015em] truncate"
            style={{ color: 'var(--text-primary)' }}
          >
            工作台
          </span>
          <span
            className="text-[10.5px] font-medium px-1.5 py-[1px] rounded-md font-mono shrink-0"
            style={{ background: 'var(--bg-hover)', color: 'var(--text-muted)' }}
          >
            0.5
          </span>
        </div>

        <button
          type="button"
          onClick={onCollapseSidebar}
          className="cove-btn-ghost w-7 h-7 rounded-md inline-flex items-center justify-center cursor-pointer shrink-0"
          style={{ color: 'var(--text-muted)' }}
          title="折叠侧边栏 (Ctrl+B)"
        >
          <PanelLeftClose size={15} strokeWidth={1.8} />
        </button>
      </div>

      {/* Primary Action: Tactile Elevated New Task Card */}
      <div className="px-2.5 pb-2.5 shrink-0">
        <button
          type="button"
          onClick={() => onOpenNewTask()}
          className="w-full h-9 px-2.5 rounded-[9px] flex items-center justify-between gap-2 text-[13px] font-medium cursor-pointer transition-all"
          style={{
            background: 'var(--bg-elevated)',
            color: 'var(--text-primary)',
            boxShadow: isNewTaskActive
              ? '0 0 0 1.5px var(--accent), var(--shadow-row)'
              : 'var(--shadow-card)',
          }}
          title="打开新建任务首屏 (Ctrl+N)"
        >
          <span className="inline-flex items-center gap-2 min-w-0">
            <Plus size={14.5} strokeWidth={2} style={{ color: 'var(--accent)' }} />
            <span className="truncate">新建任务</span>
          </span>
          <span className="cove-kbd shrink-0">Ctrl N</span>
        </button>
      </div>

      {/* Scrollable Multi-Repo Tree */}
      <div className="flex-1 min-h-0 overflow-y-auto px-2 pb-3 space-y-4">
        {repos.length === 0 ? (
          <div className="px-3 py-10 text-center">
            <div
              className="w-10 h-10 rounded-xl mx-auto mb-2.5 flex items-center justify-center"
              style={{ background: 'var(--bg-hover)', color: 'var(--text-muted)' }}
            >
              <Folder size={19} strokeWidth={1.7} />
            </div>
            <div className="text-[12.5px] font-semibold mb-1" style={{ color: 'var(--text-primary)' }}>
              尚未添加本地项目
            </div>
            <div className="text-[11.5px] leading-relaxed" style={{ color: 'var(--text-muted)' }}>
              点击底部「添加项目」选择 Git 仓库或任意工程目录
            </div>
          </div>
        ) : (
          repos.map((repo) => {
            const collapsed = !!collapsedRepos[repo.id];
            const leadWorkersCollapsed = !!collapsedLeads[repo.id];
            const leadWt = worktrees.find((w) => w.repoId === repo.id && w.isLead);
            const regularWts = worktrees.filter((w) => w.repoId === repo.id && !w.isLead);
            const workerWts = regularWts.filter((wt) =>
              sessions.some((s) => s.worktreeId === wt.id && s.role === 'worker' && !!s.parentSessionId),
            );
            const manualWts = regularWts.filter(
              (wt) => !sessions.some((s) => s.worktreeId === wt.id && s.role === 'worker' && !!s.parentSessionId),
            );

            const leadRootSessions = leadWt ? sessions.filter((s) => s.worktreeId === leadWt.id) : [];
            const leadOnlySessions = leadRootSessions.filter((s) => s.role === 'lead');
            const directRootSessions = leadRootSessions.filter((s) => s.role !== 'lead');

            const leadStatus = sessionsStatus(leadOnlySessions);
            const activeLeadSess = leadOnlySessions[0];
            const leadAttention =
              (activeLeadSess ? attentionBySession.get(activeLeadSess.id) : undefined) ||
              (leadStatus === 'waiting' ? 'question' : undefined);
            const isLeadActive =
              !isNewTaskActive &&
              !!leadWt &&
              leadWt.id === activeWorktreeId &&
              (!activeLeadSess || activeSessionId === activeLeadSess.id);

            const leadAdapterId = activeLeadSess?.adapterId || repo.leadAdapterId || 'claude';
            const leadAdapter = adapterMap.get(leadAdapterId);
            const leadDisplayModel =
              activeLeadSess?.model || repo.leadModel || getAdapterDisplayDefault(leadAdapter);

            const childWorkerSessions = workerWts.flatMap((wt) => sessions.filter((s) => s.worktreeId === wt.id));
            const childWorkersStatus = sessionsStatus(childWorkerSessions);
            const hasWaitingChildWorker =
              childWorkersStatus === 'waiting' || workerWts.some((wt) => attentionByWorktree.has(wt.id));

            const menuOpen = menuRepoId === repo.id;
            const totalChildren = regularWts.length + directRootSessions.length;
            const repoIsGit = repo.isGit ?? !!repo.defaultBranch;

            return (
              <div key={repo.id} className="space-y-0.5">
                {/* Repo Anchor Header */}
                <div className="group relative flex items-center justify-between gap-1 px-2 py-1 rounded-md hover:bg-[var(--bg-hover)] transition-colors">
                  <button
                    type="button"
                    onClick={() => toggleRepo(repo.id)}
                    className="flex items-center gap-2 flex-1 min-w-0 text-left cursor-pointer"
                  >
                    <span
                      className="w-4 h-4 inline-flex items-center justify-center shrink-0"
                      style={{ color: 'var(--text-muted)' }}
                    >
                      {repoIsGit ? (
                        <FolderGit2 size={14.5} strokeWidth={1.85} />
                      ) : (
                        <Folder size={14.5} strokeWidth={1.85} />
                      )}
                    </span>
                    <span
                      className="text-[12.5px] font-semibold tracking-[-0.01em] truncate"
                      style={{ color: 'var(--text-primary)' }}
                    >
                      {repo.name}
                    </span>
                    {collapsed && totalChildren > 0 && (
                      <span
                        className="text-[10.5px] font-mono px-1 rounded shrink-0"
                        style={{ color: 'var(--text-muted)' }}
                      >
                        {totalChildren}
                      </span>
                    )}
                  </button>

                  <div
                    className={`flex items-center gap-0.5 transition-opacity ${
                      menuOpen ? 'opacity-100' : 'opacity-0 group-hover:opacity-100'
                    }`}
                  >
                    <button
                      type="button"
                      onClick={() => onOpenNewTask(repo.id)}
                      className="w-5 h-5 rounded flex items-center justify-center hover:bg-[var(--bg-hover)] cursor-pointer"
                      style={{ color: 'var(--text-muted)' }}
                      title={`在 ${repo.name} 下新建任务`}
                    >
                      <Plus size={12.5} strokeWidth={2} />
                    </button>

                    <button
                      type="button"
                      onClick={(e) => {
                        e.stopPropagation();
                        setMenuRepoId(menuOpen ? null : repo.id);
                      }}
                      className="w-5 h-5 rounded flex items-center justify-center hover:bg-[var(--bg-hover)] cursor-pointer"
                      style={{ color: 'var(--text-muted)' }}
                      title="项目操作"
                    >
                      <MoreHorizontal size={12.5} strokeWidth={2} />
                    </button>
                  </div>

                  {menuOpen && (
                    <div
                      ref={menuRef}
                      className="cove-pop absolute right-1 top-full mt-1 w-[216px] rounded-xl p-1 z-30"
                      style={{
                        background: 'var(--bg-elevated)',
                        boxShadow: 'var(--shadow-popover)',
                      }}
                    >
                      <button
                        type="button"
                        onClick={() => {
                          setMenuRepoId(null);
                          onOpenRepoInEditor(repo);
                        }}
                        className="w-full px-2.5 py-1.5 rounded-lg text-left text-[12px] flex items-center gap-2 hover:bg-[var(--bg-hover)] cursor-pointer"
                        style={{ color: 'var(--text-primary)' }}
                        title={`${editorActionText}项目目录`}
                      >
                        <EditorLogo id={defaultEditorId} size={13} />
                        <span className="truncate">{editorActionText}项目目录</span>
                      </button>
                      {defaultEditorId !== 'explorer' && (
                        <button
                          type="button"
                          onClick={() => {
                            setMenuRepoId(null);
                            onOpenRepoInEditor(repo, 'explorer');
                          }}
                          className="w-full px-2.5 py-1.5 rounded-lg text-left text-[12px] flex items-center gap-2 hover:bg-[var(--bg-hover)] cursor-pointer"
                          style={{ color: 'var(--text-primary)' }}
                        >
                          <EditorLogo id="explorer" size={13} />
                          <span>在资源管理器中显示</span>
                        </button>
                      )}
                      <div className="my-1 border-t" style={{ borderColor: 'var(--border)' }} />
                      {repoIsGit && (
                        <>
                          <button
                            type="button"
                            onClick={() => {
                              setMenuRepoId(null);
                              onOpenCleanupRepo(repo);
                            }}
                            className="w-full px-2.5 py-1.5 rounded-lg text-left text-[12px] flex items-center gap-2 hover:bg-[var(--bg-hover)] cursor-pointer"
                            style={{ color: 'var(--text-primary)' }}
                          >
                            <Sparkles size={12.5} style={{ color: 'var(--accent)' }} />
                            <span>清理工作区</span>
                          </button>
                          <div className="my-1 border-t" style={{ borderColor: 'var(--border)' }} />
                        </>
                      )}
                      <button
                        type="button"
                        onClick={() => {
                          setMenuRepoId(null);
                          onDeleteRepo(repo);
                        }}
                        className="w-full px-2.5 py-1.5 rounded-lg text-left text-[12px] flex items-center gap-2 hover:bg-[var(--bg-hover)] cursor-pointer"
                        style={{ color: 'var(--status-err)' }}
                      >
                        <Trash2 size={12.5} />
                        <span>从 Cove 移除</span>
                      </button>
                    </div>
                  )}
                </div>

                {!collapsed && (
                  <div className="space-y-0.5 pl-1">
                    {/* Lead Coordinator Row */}
                    <div
                      onClick={() => onSelectLead(repo)}
                      className={`cove-row group relative flex items-center gap-2 px-2 py-[7px] rounded-[8px] cursor-pointer ${
                        isLeadActive ? 'is-active' : ''
                      }`}
                      title={`${repo.name} · ${leadDisplayName}${leadDisplayModel ? ` (${leadDisplayModel})` : ''}`}
                    >
                      <span
                        className="w-4 h-4 rounded-[5px] flex items-center justify-center shrink-0"
                        style={{
                          background:
                            leadStatus === 'running'
                              ? 'var(--status-ok-bg)'
                              : leadStatus === 'waiting'
                                ? 'var(--status-warn-bg)'
                                : isLeadActive
                                  ? 'var(--accent-soft)'
                                  : 'var(--bg-hover)',
                          color:
                            leadStatus === 'running'
                              ? 'var(--status-ok)'
                              : leadStatus === 'waiting'
                                ? 'var(--status-warn)'
                                : isLeadActive
                                  ? 'var(--accent)'
                                  : 'var(--text-muted)',
                        }}
                      >
                        <svg
                          width="10.5"
                          height="10.5"
                          viewBox="0 0 24 24"
                          fill="currentColor"
                          className={leadStatus === 'running' || leadStatus === 'waiting' ? 'animate-pulse-dot' : ''}
                        >
                          <path d="M12 2L14.8 9.2L22 12L14.8 14.8L12 22L9.2 14.8L2 12L9.2 9.2L12 2Z" />
                        </svg>
                      </span>
                      <span
                        className="text-[13px] font-medium truncate flex-1"
                        style={{ color: isLeadActive ? 'var(--text-primary)' : 'var(--text-secondary)' }}
                      >
                        {leadDisplayName}
                      </span>
                      {renderAttentionPill(leadAttention)}

                      {workerWts.length > 0 && (
                        <button
                          type="button"
                          onClick={(e) => {
                            e.stopPropagation();
                            toggleLeadWorkers(repo.id);
                          }}
                          className="inline-flex items-center gap-0.5 px-1.5 py-[2px] rounded-md hover:bg-[var(--bg-hover)] cursor-pointer transition-colors shrink-0"
                          style={{
                            color:
                              leadWorkersCollapsed && hasWaitingChildWorker
                                ? 'var(--status-warn)'
                                : leadWorkersCollapsed && childWorkersStatus === 'running'
                                  ? 'var(--status-ok)'
                                  : 'var(--text-muted)',
                            background:
                              leadWorkersCollapsed && hasWaitingChildWorker
                                ? 'var(--status-warn-bg)'
                                : undefined,
                          }}
                          title={
                            leadWorkersCollapsed
                              ? `展开 ${workerWts.length} 个子 Worker`
                              : `折叠 ${workerWts.length} 个子 Worker`
                          }
                        >
                          <span className="text-[10.5px] font-mono">{workerWts.length}</span>
                          {leadWorkersCollapsed ? <ChevronRight size={11} /> : <ChevronDown size={11} />}
                        </button>
                      )}

                      <ModelIcon
                        modelId={leadDisplayModel}
                        size={13}
                        variant="hover-color"
                        className="w-4 h-4"
                      />
                    </div>

                    {/* Collapsible Nested Sub-Workers under Lead */}
                    {workerWts.length > 0 && !leadWorkersCollapsed && (
                      <div
                        className="ml-[15px] pl-2.5 border-l space-y-0.5 py-0.5"
                        style={{ borderColor: 'var(--border-strong)' }}
                      >
                        {workerWts.map((wt) => {
                          const isActive = !isNewTaskActive && wt.id === activeWorktreeId;
                          const wtSessions = sessions.filter((s) => s.worktreeId === wt.id);
                          const primarySess =
                            wtSessions.find((s) => s.id === activeSessionId) || wtSessions[0];
                          const wtModel = resolveSessionModel(primarySess);
                          const status = sessionsStatus(wtSessions);
                          const attention =
                            attentionByWorktree.get(wt.id) || (status === 'waiting' ? 'question' : undefined);
                          const diffCount = changeCounts[wt.id] ?? 0;

                          return (
                            <div
                              key={wt.id}
                              onClick={() => onSelectWorktree(wt.id)}
                              className={`cove-row group relative flex items-center gap-2 px-2 py-[6px] rounded-[7px] cursor-pointer ${
                                isActive ? 'is-active' : ''
                              }`}
                              title={`${wt.name} · ${wt.branch}${wtModel ? ` · ${wtModel}` : ''}`}
                            >
                              <span
                                className={`w-[7px] h-[7px] rounded-full shrink-0 ${
                                  status === 'running' ? 'cove-pulse-ring' : ''
                                }`}
                                style={{
                                  background: statusDotColor(status),
                                  color: statusDotColor(status),
                                }}
                              />
                              <span
                                className={`text-[12.5px] truncate flex-1 ${isActive ? 'font-medium' : 'font-normal'}`}
                                style={{
                                  color: isActive ? 'var(--text-primary)' : 'var(--text-secondary)',
                                }}
                              >
                                {wt.name}
                              </span>
                              {attention ? (
                                renderAttentionPill(attention, true)
                              ) : diffCount > 0 ? (
                                <span
                                  className="group-hover:hidden text-[10.5px] font-mono px-1.5 py-[1px] rounded-md shrink-0"
                                  style={{
                                    background: 'var(--bg-hover)',
                                    color: 'var(--text-muted)',
                                  }}
                                  title={`${diffCount} 个变更文件`}
                                >
                                  {diffCount}
                                </span>
                              ) : null}
                              <span className="hidden group-hover:inline-flex shrink-0">
                                <OpenInEditorButton
                                  compact
                                  defaultEditorId={defaultEditorId}
                                  onOpen={() => onOpenWorktreeInEditor(wt)}
                                  compactTitle={`${editorActionText}此 Worktree`}
                                />
                              </span>
                              <button
                                type="button"
                                onClick={(e) => {
                                  e.stopPropagation();
                                  onDeleteWorktree(wt);
                                }}
                                className="hidden group-hover:inline-flex w-4 h-4 items-center justify-center rounded hover:bg-[var(--bg-hover)] cursor-pointer shrink-0"
                                style={{ color: 'var(--text-muted)' }}
                                title="关闭会话并清理此 Worktree"
                              >
                                <Trash2 size={11.5} />
                              </button>
                              <ModelIcon
                                modelId={wtModel}
                                size={12.5}
                                variant="hover-color"
                                className="w-4 h-4"
                              />
                            </div>
                          );
                        })}
                      </div>
                    )}

                    {/* Direct Current-Branch Sessions */}
                    {leadWt &&
                      directRootSessions.map((sess) => {
                        const isActive =
                          !isNewTaskActive && leadWt.id === activeWorktreeId && activeSessionId === sess.id;
                        const status = sessionsStatus([sess]);
                        const sessModel = resolveSessionModel(sess);
                        const attention =
                          attentionBySession.get(sess.id) || (status === 'waiting' ? 'question' : undefined);

                        return (
                          <div
                            key={sess.id}
                            onClick={() => onSelectSession(leadWt.id, sess.id)}
                            className={`cove-row group relative flex items-center gap-2 px-2 py-[6px] rounded-[7px] cursor-pointer ${
                              isActive ? 'is-active' : ''
                            }`}
                            title={`${sess.title} · 当前分支${sessModel ? ` · ${sessModel}` : ''}`}
                          >
                            <span
                              className="w-4 h-4 inline-flex items-center justify-center shrink-0"
                              style={{ color: 'var(--text-muted)' }}
                            >
                              {status === 'running' || status === 'waiting' ? (
                                <span
                                  className={`w-[7px] h-[7px] rounded-full ${status === 'running' ? 'cove-pulse-ring' : ''}`}
                                  style={{
                                    background: statusDotColor(status),
                                    color: statusDotColor(status),
                                  }}
                                />
                              ) : (
                                <MessageSquare size={12.5} strokeWidth={1.85} />
                              )}
                            </span>
                            <span
                              className={`text-[12.5px] truncate flex-1 ${isActive ? 'font-medium' : 'font-normal'}`}
                              style={{ color: isActive ? 'var(--text-primary)' : 'var(--text-secondary)' }}
                            >
                              {sess.title}
                            </span>
                            {renderAttentionPill(attention, true)}
                            <button
                              type="button"
                              onClick={(e) => {
                                e.stopPropagation();
                                onDeleteSession(sess.id);
                              }}
                              className="hidden group-hover:inline-flex w-4 h-4 items-center justify-center rounded hover:bg-[var(--bg-hover)] cursor-pointer shrink-0"
                              style={{ color: 'var(--text-muted)' }}
                              title="删除此对话任务"
                            >
                              <Trash2 size={11.5} />
                            </button>
                            <ModelIcon
                              modelId={sessModel}
                              size={12.5}
                              variant="hover-color"
                              className="w-4 h-4"
                            />
                          </div>
                        );
                      })}

                    {/* Standalone Isolated Worktrees */}
                    {manualWts.map((wt) => {
                      const isActive = !isNewTaskActive && wt.id === activeWorktreeId;
                      const wtSessions = sessions.filter((s) => s.worktreeId === wt.id);
                      const primarySess =
                        wtSessions.find((s) => s.id === activeSessionId) || wtSessions[0];
                      const wtModel = resolveSessionModel(primarySess);
                      const status = sessionsStatus(wtSessions);
                      const attention =
                        attentionByWorktree.get(wt.id) || (status === 'waiting' ? 'question' : undefined);
                      const diffCount = changeCounts[wt.id] ?? 0;

                      return (
                        <div
                          key={wt.id}
                          onClick={() => onSelectWorktree(wt.id)}
                          className={`cove-row group relative flex items-center gap-2 px-2 py-[6px] rounded-[7px] cursor-pointer ${
                            isActive ? 'is-active' : ''
                          }`}
                          title={`${wt.name} · Worktree (${wt.branch})${wtModel ? ` · ${wtModel}` : ''}`}
                        >
                          <span
                            className="w-4 h-4 inline-flex items-center justify-center shrink-0"
                            style={{ color: 'var(--text-muted)' }}
                          >
                            {status === 'running' || status === 'waiting' ? (
                              <span
                                className={`w-[7px] h-[7px] rounded-full ${status === 'running' ? 'cove-pulse-ring' : ''}`}
                                style={{
                                  background: statusDotColor(status),
                                  color: statusDotColor(status),
                                }}
                              />
                            ) : (
                              <GitBranch size={12.5} strokeWidth={1.85} />
                            )}
                          </span>
                          <span
                            className={`text-[12.5px] truncate flex-1 ${isActive ? 'font-medium' : 'font-normal'}`}
                            style={{ color: isActive ? 'var(--text-primary)' : 'var(--text-secondary)' }}
                          >
                            {wt.name}
                          </span>
                          {attention ? (
                            renderAttentionPill(attention, true)
                          ) : diffCount > 0 ? (
                            <span
                              className="group-hover:hidden text-[10.5px] font-mono px-1.5 py-[1px] rounded-md shrink-0"
                              style={{
                                background: 'var(--bg-hover)',
                                color: 'var(--text-muted)',
                              }}
                              title={`${diffCount} 个变更文件`}
                            >
                              {diffCount}
                            </span>
                          ) : null}
                          <span className="hidden group-hover:inline-flex shrink-0">
                            <OpenInEditorButton
                              compact
                              defaultEditorId={defaultEditorId}
                              onOpen={() => onOpenWorktreeInEditor(wt)}
                              compactTitle={`${editorActionText}此 Worktree`}
                            />
                          </span>
                          <button
                            type="button"
                            onClick={(e) => {
                              e.stopPropagation();
                              onDeleteWorktree(wt);
                            }}
                            className="hidden group-hover:inline-flex w-4 h-4 items-center justify-center rounded hover:bg-[var(--bg-hover)] cursor-pointer shrink-0"
                            style={{ color: 'var(--text-muted)' }}
                            title="关闭会话并清理此 Worktree"
                          >
                            <Trash2 size={11.5} />
                          </button>
                          <ModelIcon
                            modelId={wtModel}
                            size={12.5}
                            variant="hover-color"
                            className="w-4 h-4"
                          />
                        </div>
                      );
                    })}
                  </div>
                )}
              </div>
            );
          })
        )}
      </div>

      {/* Clean Single Sidebar Footer */}
      <div
        className="h-11 px-2.5 border-t flex items-center justify-between gap-1.5 shrink-0"
        style={{ borderColor: 'var(--border)' }}
      >
        <button
          type="button"
          onClick={onOpenAddRepo}
          className="cove-btn-ghost flex-1 h-7 px-2 rounded-md inline-flex items-center gap-1.5 text-[12px] font-medium cursor-pointer"
          style={{ color: 'var(--text-secondary)' }}
          title="选择本地 Git 项目目录"
        >
          <FolderPlus size={13.5} strokeWidth={1.85} />
          <span>添加项目</span>
        </button>

        <button
          type="button"
          onClick={onOpenSettings}
          className="cove-btn-ghost h-7 px-2 rounded-md inline-flex items-center gap-1.5 text-[12px] font-medium cursor-pointer shrink-0"
          style={{ color: 'var(--text-secondary)' }}
          title="打开设置（外观 / 字体 / CLI / 编排）"
        >
          <Settings size={13.5} strokeWidth={1.85} />
          <span>设置</span>
        </button>
      </div>
    </aside>
  );
};
