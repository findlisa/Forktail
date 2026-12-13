import React, { useCallback, useEffect, useMemo, useRef, useState } from 'react';
import {
  ArrowDown,
  ArrowLeft,
  ArrowUpRight,
  Bot,
  FileDiff,
  Folder,
  FolderGit2,
  GitBranch,
  Minus,
  PanelLeftClose,
  PanelLeftOpen,
  Search,
  Settings,
  Square,
  X,
} from 'lucide-react';
import { api, bootstrapAuth, wsURL } from './api';
import type {
  AccentPreset,
  AdapterConfig,
  AdapterStatus,
  AttachmentItem,
  ChatMessage,
  ConfigResponse,
  CoveConfig,
  EditorId,
  EffortLevel,
  ExternalEditor,
  FileChange,
  FontPreset,
  LiveProgress,
  MessageAction,
  NotificationItem,
  PermissionMode,
  Repo,
  ServerEvent,
  Session,
  ThemeMode,
  TodoItem,
  WorkerSummary,
  WorkspaceFileEntry,
  Worktree,
} from './types';
import { Sidebar } from './components/Sidebar';
import { ChatPane } from './components/ChatPane';
import { ChatComposer } from './components/ChatComposer';
import { TaskChecklist } from './components/TaskChecklist';
import { FilePreviewDrawer } from './components/FilePreviewDrawer';
import { DiffModal, type DiffScope } from './components/DiffModal';
import { NewTaskHome, type LaunchTaskPayload } from './components/NewTaskHome';
import { MAX_CONTEXT_WINDOW } from './components/ModelPickerPopover';
import { ConfirmModal, type ConfirmDialogState } from './components/ConfirmModal';
import { NotificationBell } from './components/NotificationBell';
import { SettingsModal, type SettingsSection } from './components/SettingsModal';
import { OpenInEditorButton } from './components/OpenInEditorButton';
import { FirstRunModal } from './components/FirstRunModal';
import { LeadMemoryModal } from './components/LeadMemoryModal';
import { CommandPalette } from './components/CommandPalette';
import { AddRepoModal, WorkspaceCleanupModal } from './components/RepoModals';

interface OpenInEditorTarget {
  repoId?: string;
  worktreeId?: string;
  label?: string;
  remember?: boolean;
}

export const App: React.FC = () => {
  const desktopParams = new URLSearchParams(window.location.search);
  const isDesktopApp = desktopParams.get('forktailDesktop') === '1';
  const [booting, setBooting] = useState(true);
  const [authError, setAuthError] = useState<string | null>(null);
  const [tokenInput, setTokenInput] = useState('');

  const [configRes, setConfigRes] = useState<ConfigResponse | null>(null);
  const [adapters, setAdapters] = useState<AdapterStatus[]>([]);
  const [repos, setRepos] = useState<Repo[]>([]);
  const [worktrees, setWorktrees] = useState<Worktree[]>([]);
  const [sessions, setSessions] = useState<Session[]>([]);
  const [messagesBySession, setMessagesBySession] = useState<Record<string, ChatMessage[]>>({});
  const [streamingMsgBySession, setStreamingMsgBySession] = useState<Record<string, string>>({});
  const [liveProgressBySession, setLiveProgressBySession] = useState<Record<string, LiveProgress>>({});

  // UI state
  const [sidebarOpen, setSidebarOpen] = useState(true);
  const [sidebarWidth, setSidebarWidth] = useState<number>(() => {
    try {
      const saved = Number.parseInt(window.localStorage.getItem('cove.sidebarWidth') || '', 10);
      if (saved >= 200 && saved <= 420) return saved === 244 ? 272 : saved;
    } catch {
      // ignore
    }
    return 272;
  });
  const [resizingSidebar, setResizingSidebar] = useState(false);
  const [newTaskOpen, setNewTaskOpen] = useState(false);
  const [newTaskRepoId, setNewTaskRepoId] = useState<string | null>(null);
  const [diffOpen, setDiffOpen] = useState(false);
  const [diffInitialFile, setDiffInitialFile] = useState<string | null>(null);
  const [diffInitialScope, setDiffInitialScope] = useState<DiffScope>();
  const [chatScrolledUp, setChatScrolledUp] = useState(false);
  const [scrollToBottomSignal, setScrollToBottomSignal] = useState(0);
  const [previewFilePath, setPreviewFilePath] = useState<string | null>(null);
  const [previewFileRepoId, setPreviewFileRepoId] = useState<string | null>(null);
  const [previewFileWorktreeId, setPreviewFileWorktreeId] = useState<string | null>(null);
  const [compactingSessionId, setCompactingSessionId] = useState<string | null>(null);
  const [recallingMsgId, setRecallingMsgId] = useState<string | null>(null);
  const [leadMemoryRepoId, setLeadMemoryRepoId] = useState<string | null>(null);
  const [activeWorktreeId, setActiveWorktreeId] = useState<string | null>(null);
  const [activeSessionId, setActiveSessionId] = useState<string | null>(null);

  // Diff & Lead sub-workers state
  const [worktreeDiff, setWorktreeDiff] = useState<{ worktreeId: string; files: FileChange[] } | null>(null);
  const [branchDiff, setBranchDiff] = useState<{ worktreeId: string; files: FileChange[] } | null>(null);
  const branchDiffFiles = useMemo(() => branchDiff?.worktreeId === activeWorktreeId ? branchDiff.files : [], [branchDiff, activeWorktreeId]);
  const diffFiles = useMemo(() => worktreeDiff?.worktreeId === activeWorktreeId ? worktreeDiff.files : [], [worktreeDiff, activeWorktreeId]);
  const [diffLoading, setDiffLoading] = useState(false);
  const [changeCounts, setChangeCounts] = useState<Record<string, number>>({});
  const [leadWorkers, setLeadWorkers] = useState<WorkerSummary[]>([]);
  const [leadWorkersRepoId, setLeadWorkersRepoId] = useState<string | null>(null);
  const [notifications, setNotifications] = useState<NotificationItem[]>([]);
  const [editors, setEditors] = useState<ExternalEditor[]>([]);

  // Modals
  const [showSettings, setShowSettings] = useState(false);
  const [settingsInitialSection, setSettingsInitialSection] = useState<SettingsSection>('general');
  const [showPalette, setShowPalette] = useState(false);
  const [showAddRepo, setShowAddRepo] = useState(false);
  const [cleanupRepo, setCleanupRepo] = useState<Repo | null>(null);
  const [confirmDialog, setConfirmDialog] = useState<ConfirmDialogState | null>(null);

  // Composer
  const [prompt, setPrompt] = useState('');
  const [sending, setSending] = useState(false);
  const [uploading, setUploading] = useState(false);
  const [attachmentsBySession, setAttachmentsBySession] = useState<Record<string, AttachmentItem[]>>({});
  const [toast, setToast] = useState<{ message: string; actionLabel?: string; onAction?: () => void } | null>(null);

  const textareaRef = useRef<HTMLDivElement>(null);
  const activeRepoIdRef = useRef<string | null>(null);
  const activeWorktreeIdRef = useRef<string | null>(null);
  const diffRequestRef = useRef(0);
  const activeSessionIdRef = useRef<string | null>(null);
  const activeSessionRoleRef = useRef<string | undefined>(undefined);
  const navigationIntentRef = useRef(0);
  const leadWorkersRequestRef = useRef(0);
  const configRef = useRef<CoveConfig | null>(null);
  const leadDisplayNameRef = useRef<string>('Lead');
  const refreshLeadWorkersRef = useRef<(repoId?: string | null) => Promise<void>>(async () => {});
  const showToastRef = useRef<(msg: string, action?: { label: string; onClick: () => void }) => void>(() => {});
  const jumpToNotificationRef = useRef<(item: NotificationItem) => void>(() => {});
  const toastTimerRef = useRef<number | null>(null);

  const theme: ThemeMode = configRes?.config.theme ?? 'light';
  const fontPreset: FontPreset = configRes?.config.fontPreset ?? 'modern';
  const accentPreset: AccentPreset = configRes?.config.accentPreset ?? 'indigo';
  const leadDisplayName: string = (configRes?.config.leadDisplayName || 'Lead').trim() || 'Lead';
  const leadAvatar = configRes?.config.leadAvatar;
  const userAvatar = configRes?.config.userAvatar;
  const workerAvatar = configRes?.config.workerAvatar;
  const notifyWorkerDone = configRes?.config.notifyWorkerDone ?? false;

  configRef.current = configRes?.config ?? null;
  leadDisplayNameRef.current = leadDisplayName;
  activeSessionIdRef.current = activeSessionId;
  activeWorktreeIdRef.current = activeWorktreeId;

  const openDiffModal = useCallback((initialFile?: string, initialScope?: DiffScope) => {
    setDiffInitialFile(initialFile || null);
    setDiffInitialScope(initialScope);
    setDiffOpen(true);
  }, []);
  const toggleDiffModal = useCallback(() => {
    setDiffInitialFile(null);
    setDiffInitialScope(undefined);
    setDiffOpen((open) => !open);
  }, []);

  const showToast = useCallback((msg: string, action?: { label: string; onClick: () => void }) => {
    setToast({ message: msg, actionLabel: action?.label, onAction: action?.onClick });
    if (toastTimerRef.current) window.clearTimeout(toastTimerRef.current);
    toastTimerRef.current = window.setTimeout(() => {
      setToast((cur) => (cur?.message === msg ? null : cur));
    }, action ? 6500 : 3400);
  }, []);
  showToastRef.current = showToast;

  const openSettings = useCallback((section: SettingsSection = 'general') => {
    setSettingsInitialSection(section);
    setShowSettings(true);
  }, []);

  // Apply light/dark class, font preset, and accent preset on <html>
  useEffect(() => {
    const root = document.documentElement;
    root.style.colorScheme = theme;
    document
      .querySelector('meta[name="theme-color"]')
      ?.setAttribute('content', theme === 'dark' ? '#212121' : '#F7F7F8');
    if (theme === 'dark') {
      root.classList.add('dark');
    } else {
      root.classList.remove('dark');
    }
    root.dataset.font = fontPreset;
    root.dataset.accent = accentPreset;
  }, [theme, fontPreset, accentPreset]);

  // Browser tab title unread badge
  const unreadAttentionCount = useMemo(
    () =>
      notifications.filter(
        (n) =>
          !n.read &&
          (n.kind === 'permission' ||
            n.kind === 'question' ||
            n.kind === 'error' ||
            (notifyWorkerDone && n.kind === 'worker_done')),
      ).length,
    [notifications, notifyWorkerDone],
  );

  useEffect(() => {
    if (isDesktopApp) {
      document.title = 'Forktail';
      return;
    }
    document.title = unreadAttentionCount > 0 ? `● (${unreadAttentionCount}) Forktail` : 'Forktail';
  }, [isDesktopApp, unreadAttentionCount]);

  useEffect(() => {
    if (!isDesktopApp) return;
    const nativeWindow = window.mullion;
    if (!nativeWindow) return;
    nativeWindow.shellReady();
    const frame = window.requestAnimationFrame(() => nativeWindow.ready());
    return () => window.cancelAnimationFrame(frame);
  }, [isDesktopApp]);

  const loadAll = useCallback(async () => {
    const [cfg, adList, repoList, wtList, sessList, notifList, editorList] = await Promise.all([
      api.getConfig(),
      api.listAdapters(),
      api.listRepos(),
      api.listWorktrees(),
      api.listSessions(),
      api.listNotifications().catch(() => [] as NotificationItem[]),
      api.listEditors().catch(() => [] as ExternalEditor[]),
    ]);
    const safeAdapters = Array.isArray(adList) ? adList : [];
    const safeRepos = Array.isArray(repoList) ? repoList : [];
    const safeWts = Array.isArray(wtList) ? wtList : [];
    const safeSessions = Array.isArray(sessList) ? sessList : [];
    const safeNotifs = Array.isArray(notifList) ? notifList : [];
    const safeEditors = Array.isArray(editorList) ? editorList : [];
    setConfigRes(cfg);
    setAdapters(safeAdapters);
    setRepos(safeRepos);
    setWorktrees(safeWts);
    setSessions(safeSessions);
    setNotifications(safeNotifs);
    setEditors(safeEditors);
    setActiveWorktreeId((prev) => {
      if (prev && safeWts.some((w) => w.id === prev)) return prev;
      return safeWts[0]?.id ?? null;
    });
  }, []);

  // Initial auth bootstrap
  useEffect(() => {
    let cancelled = false;
    bootstrapAuth()
      .then(async (health) => {
        if (cancelled) return;
        if (!health.authenticated) {
          setAuthError('需要本地会话令牌以访问 Forktail（请通过 Forktail 桌面程序打开）');
          setBooting(false);
          return;
        }
        await loadAll();
        if (!cancelled) {
          setAuthError(null);
          setBooting(false);
        }
      })
      .catch((err) => {
        if (!cancelled) {
          setAuthError(err.message || '无法连接 Forktail 本地服务');
          setBooting(false);
        }
      });
    return () => {
      cancelled = true;
    };
  }, [loadAll]);

  const handleManualTokenLogin = async (e: React.FormEvent) => {
    e.preventDefault();
    try {
      const res = await fetch('/api/auth/session', {
        method: 'POST',
        credentials: 'same-origin',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify({ token: tokenInput.trim() }),
      });
      if (!res.ok) throw new Error('无效的令牌');
      setAuthError(null);
      setBooting(true);
      await loadAll();
      setBooting(false);
    } catch (err: any) {
      setAuthError(err.message || '验证失败');
    }
  };

  const activeWorktree = useMemo(
    () => worktrees.find((w) => w.id === activeWorktreeId) ?? null,
    [worktrees, activeWorktreeId],
  );
  const activeRepo = useMemo(
    () => (activeWorktree ? repos.find((r) => r.id === activeWorktree.repoId) ?? null : null),
    [repos, activeWorktree],
  );
  const leadPermissions = useMemo(() => {
    const repoByLeadWorktree = new Map(worktrees.filter((wt) => wt.isLead).map((wt) => [wt.id, wt.repoId]));
    const permissions: Record<string, PermissionMode> = {};
    for (const session of sessions) {
      const repoId = repoByLeadWorktree.get(session.worktreeId);
      if (repoId && session.role === 'lead' && session.permissionMode) {
        permissions[repoId] = session.permissionMode;
      }
    }
    return permissions;
  }, [sessions, worktrees]);

  // External editor options. The API reports IDEA/VS Code/Explorer; missing
  // entries render as "未检测" and Explorer stays available as the fallback.
  const editorOptions = useMemo<ExternalEditor[]>(() => {
    const byId = new Map(editors.map((ed) => [ed.id, ed]));
    return [
      byId.get('idea') ?? { id: 'idea', name: 'IntelliJ IDEA', available: false },
      byId.get('vscode') ?? { id: 'vscode', name: 'Visual Studio Code', available: false },
      byId.get('explorer') ?? { id: 'explorer', name: '文件资源管理器', available: true },
    ];
  }, [editors]);

  const configuredEditorId: EditorId = (configRes?.config.defaultEditor as EditorId) || 'idea';
  const effectiveEditorId = useMemo<EditorId>(() => {
    const available = new Set(editorOptions.filter((ed) => ed.available).map((ed) => ed.id));
    if (available.has(configuredEditorId)) return configuredEditorId;
    for (const id of ['idea', 'vscode', 'explorer'] as EditorId[]) {
      if (available.has(id)) return id;
    }
    return 'explorer';
  }, [editorOptions, configuredEditorId]);

  const refreshEditors = useCallback(async () => {
    const list = await api.listEditors();
    setEditors(Array.isArray(list) ? list : []);
    return list;
  }, []);

  const worktreeSessions = useMemo(
    () => (activeWorktreeId ? sessions.filter((s) => s.worktreeId === activeWorktreeId) : []),
    [sessions, activeWorktreeId],
  );

  useEffect(() => {
    if (worktreeSessions.length === 0) {
      setActiveSessionId(null);
      return;
    }
    setActiveSessionId((prev) => {
      if (prev && worktreeSessions.some((s) => s.id === prev)) return prev;
      return worktreeSessions[0].id;
    });
  }, [worktreeSessions]);

  const activeSession = useMemo(
    () => worktreeSessions.find((s) => s.id === activeSessionId) ?? null,
    [worktreeSessions, activeSessionId],
  );
  const adapterMap = useMemo(() => new Map(adapters.map((a) => [a.id, a])), [adapters]);

  const activeTodos = useMemo<TodoItem[]>(() => {
    if (!activeSession?.todosJson || activeSession.todosJson === '[]') return [];
    try {
      const parsed = JSON.parse(activeSession.todosJson);
      return Array.isArray(parsed) ? parsed : [];
    } catch {
      return [];
    }
  }, [activeSession?.todosJson]);

  const refreshLeadWorkers = useCallback(async (repoId?: string | null) => {
    const requestId = ++leadWorkersRequestRef.current;
    if (!repoId) {
      setLeadWorkers([]);
      setLeadWorkersRepoId(null);
      return;
    }
    try {
      const list = await api.listWorkers({ repoId });
      if (requestId !== leadWorkersRequestRef.current || activeRepoIdRef.current !== repoId) return;
      setLeadWorkers(list);
      setLeadWorkersRepoId(repoId);
    } catch {
      // ignore transient errors
    }
  }, []);

  activeRepoIdRef.current = activeRepo?.id ?? null;
  activeSessionRoleRef.current = activeSession?.role;
  refreshLeadWorkersRef.current = refreshLeadWorkers;

  // Load sub-workers when viewing a Lead Agent session
  useEffect(() => {
    if (activeRepo?.id) {
      refreshLeadWorkers(activeRepo.id);
    } else {
      setLeadWorkers([]);
      setLeadWorkersRepoId(null);
    }
  }, [activeRepo?.id, refreshLeadWorkers]);

  // Global /ws/events subscription
  useEffect(() => {
    if (booting || authError) return;
    let closed = false;
    let ws: WebSocket | null = null;
    let retryMs = 800;
    let timer: number | undefined;

    const connect = () => {
      if (closed) return;
      ws = new WebSocket(wsURL('/ws/events'));
      ws.onopen = () => {
        retryMs = 800;
      };
      ws.onmessage = (ev) => {
        try {
          const msg: ServerEvent = JSON.parse(ev.data);
          handleServerEvent(msg);
        } catch {
          // ignore
        }
      };
      ws.onclose = () => {
        if (closed) return;
        timer = window.setTimeout(() => {
          retryMs = Math.min(retryMs * 1.6, 8000);
          connect();
        }, retryMs);
      };
    };

    const handleServerEvent = (ev: ServerEvent) => {
      const p = ev.payload;
      switch (ev.type) {
        case 'session.created':
          setSessions((prev) => (prev.some((s) => s.id === p.id) ? prev : [...prev, p]));
          if (p.role === 'worker' && activeRepoIdRef.current) {
            refreshLeadWorkersRef.current(activeRepoIdRef.current);
          }
          break;
        case 'session.updated':
          setSessions((prev) => prev.map((s) => (s.id === p.id ? p : s)));
          break;
        case 'session.deleted':
          setSessions((prev) => prev.filter((s) => s.id !== p.id));
          break;
        case 'session.status':
          setSessions((prev) =>
            prev.map((s) =>
              s.id === p.sessionId
                ? {
                    ...s,
                    status: p.status,
                    pid: p.pid ?? s.pid,
                    exitCode: p.exitCode ?? s.exitCode,
                  }
                : s,
            ),
          );
          if (p.status === 'running' || p.status === 'starting') {
            setLiveProgressBySession((prev) => {
              if (prev[p.sessionId]) return prev;
              const now = Date.now();
              return { ...prev, [p.sessionId]: { startedAt: now, updatedAt: now } };
            });
          } else {
            setStreamingMsgBySession((prev) => {
              if (!prev[p.sessionId]) return prev;
              const next = { ...prev };
              delete next[p.sessionId];
              return next;
            });
            setLiveProgressBySession((prev) => {
              if (!prev[p.sessionId]) return prev;
              const next = { ...prev };
              delete next[p.sessionId];
              return next;
            });
          }
          break;
        case 'session.todos':
          setSessions((prev) =>
            prev.map((s) =>
              s.id === p.sessionId
                ? {
                    ...s,
                    todosJson: p.todosJson ?? JSON.stringify(p.todos || []),
                  }
                : s,
            ),
          );
          break;
        case 'session.usage':
          setSessions((prev) =>
            prev.map((s) =>
              s.id === p.sessionId
                ? {
                    ...s,
                    contextTokens:
                      typeof p.contextTokens === 'number' && p.contextTokens > 0
                        ? p.contextTokens
                        : s.contextTokens,
                  }
                : s,
            ),
          );
          break;
        case 'chat.message':
          if (p.role === 'assistant' && p.model !== 'worker-report' && !p.content) {
            setStreamingMsgBySession((prev) => ({ ...prev, [p.sessionId]: p.id }));
            const started = typeof p.createdAt === 'number' && p.createdAt > 0 ? p.createdAt : Date.now();
            setLiveProgressBySession((prev) => ({
              ...prev,
              [p.sessionId]: { messageId: p.id, startedAt: started, updatedAt: Date.now() },
            }));
          }
          setMessagesBySession((prev) => {
            const list = prev[p.sessionId] || [];
            if (list.some((m) => m.id === p.id)) return prev;
            return { ...prev, [p.sessionId]: [...list, p] };
          });
          break;
        case 'chat.progress':
          if (p.sessionId) {
            setLiveProgressBySession((prev) => {
              const cur = prev[p.sessionId];
              const now = Date.now();
              return {
                ...prev,
                [p.sessionId]: {
                  messageId: p.messageId || cur?.messageId,
                  toolUseId: p.toolUseId || cur?.toolUseId,
                  parentToolUseId: p.parentToolUseId || cur?.parentToolUseId,
                  toolName: p.toolName || cur?.toolName,
                  elapsedSeconds: typeof p.elapsedSeconds === 'number' ? p.elapsedSeconds : cur?.elapsedSeconds,
                  heartbeat: typeof p.heartbeat === 'boolean' ? p.heartbeat : cur?.heartbeat,
                  startedAt: cur?.startedAt || now,
                  updatedAt: now,
                },
              };
            });
          }
          break;
        case 'chat.delta':
          if (p.messageId) {
            setStreamingMsgBySession((prev) =>
              prev[p.sessionId] === p.messageId ? prev : { ...prev, [p.sessionId]: p.messageId },
            );
          }
          setMessagesBySession((prev) => {
            const list = prev[p.sessionId] || [];
            const exists = list.some((m) => m.id === p.messageId);
            if (!exists) {
              return {
                ...prev,
                [p.sessionId]: [
                  ...list,
                  {
                    id: p.messageId,
                    sessionId: p.sessionId,
                    role: 'assistant',
                    content: p.delta || '',
                    stepsJson: '[]',
                    model: '',
                    createdAt: Date.now(),
                  },
                ],
              };
            }
            return {
              ...prev,
              [p.sessionId]: list.map((m) =>
                m.id === p.messageId ? { ...m, content: m.content + (p.delta || '') } : m,
              ),
            };
          });
          break;
        case 'chat.step':
          if (p.messageId) {
            setStreamingMsgBySession((prev) =>
              prev[p.sessionId] === p.messageId ? prev : { ...prev, [p.sessionId]: p.messageId },
            );
          }
          setMessagesBySession((prev) => {
            const list = prev[p.sessionId] || [];
            const stepsJson = JSON.stringify(p.steps || []);
            const exists = list.some((m) => m.id === p.messageId);
            if (!exists) {
              return {
                ...prev,
                [p.sessionId]: [
                  ...list,
                  {
                    id: p.messageId,
                    sessionId: p.sessionId,
                    role: 'assistant',
                    content: '',
                    stepsJson,
                    model: '',
                    createdAt: Date.now(),
                  },
                ],
              };
            }
            return {
              ...prev,
              [p.sessionId]: list.map((m) => (m.id === p.messageId ? { ...m, stepsJson } : m)),
            };
          });
          break;
        case 'chat.done':
        case 'chat.error':
          setStreamingMsgBySession((prev) => {
            if (!prev[p.sessionId]) return prev;
            const next = { ...prev };
            delete next[p.sessionId];
            return next;
          });
          setLiveProgressBySession((prev) => {
            if (!prev[p.sessionId]) return prev;
            const next = { ...prev };
            delete next[p.sessionId];
            return next;
          });
          if (p.message) {
            const finalMsg: ChatMessage = p.message;
            setMessagesBySession((prev) => {
              const list = prev[finalMsg.sessionId] || [];
              const exists = list.some((m) => m.id === finalMsg.id);
              return {
                ...prev,
                [finalMsg.sessionId]: exists
                  ? list.map((m) => (m.id === finalMsg.id ? finalMsg : m))
                  : [...list, finalMsg],
              };
            });
          }
          break;
        case 'chat.recalled':
          if (p?.sessionId) {
            setStreamingMsgBySession((prev) => {
              if (!prev[p.sessionId]) return prev;
              const next = { ...prev };
              delete next[p.sessionId];
              return next;
            });
            setLiveProgressBySession((prev) => {
              if (!prev[p.sessionId]) return prev;
              const next = { ...prev };
              delete next[p.sessionId];
              return next;
            });
            if (Array.isArray(p.messages)) {
              setMessagesBySession((prev) => ({ ...prev, [p.sessionId]: p.messages }));
            }
            setNotifications((prev) =>
              prev.map((n) => (n.sessionId === p.sessionId && !n.read ? { ...n, read: true } : n)),
            );
          }
          break;
        case 'worker.completed': {
          const targetRepoId = p.repoId || activeRepoIdRef.current;
          if (targetRepoId && targetRepoId === activeRepoIdRef.current) {
            refreshLeadWorkersRef.current(targetRepoId);
          }
          if (p.sessionId) {
            const wdItem: NotificationItem = {
              id: `notif_wd_${p.sessionId}_${Date.now()}`,
              kind: p.outcome === 'failed' ? 'error' : 'worker_done',
              sessionId: p.sessionId,
              worktreeId: p.worktreeId || '',
              repoId: p.repoId,
              branch: p.branch,
              sessionTitle: p.title,
              sessionRole: 'worker',
              summary: p.latestSummary || (p.outcome === 'failed' ? '执行失败' : '子 Worker 已完成'),
              changedPaths: Array.isArray(p.changedPaths) ? p.changedPaths : [],
              changedFiles: Number(p.changedFiles) || 0,
              gitStatusAvailable: p.gitStatusAvailable === true,
              read: false,
              createdAt: Date.now(),
            };
            setNotifications((prev) => [wdItem, ...prev.filter((n) => !(n.sessionId === wdItem.sessionId && !n.read && n.kind === wdItem.kind))].slice(0, 60));
          }
          if (p.title) {
            const statusText = p.outcome === 'failed' ? '执行失败' : p.outcome === 'stopped' ? '已停止' : '已完成';
            showToastRef.current(`子 Worker「${p.title}」${statusText}`);
          }
          break;
        }
        case 'notification.created': {
          const item = p as NotificationItem;
          if (!item?.id) break;
          setNotifications((prev) => [
            item,
            ...prev.filter((n) => n.id !== item.id && !(n.sessionId === item.sessionId && !n.read && n.kind === item.kind)),
          ].slice(0, 60));

          const isAttention = item.kind === 'permission' || item.kind === 'question' || item.kind === 'error';
          const isBackground = document.hidden || item.sessionId !== activeSessionIdRef.current;
          if (isAttention && isBackground) {
            const cfg = configRef.current;
            const kindLabel = item.kind === 'permission' ? '需要权限审批' : item.kind === 'error' ? '执行出错' : '等你确认';
            const who = item.sessionRole === 'lead' ? leadDisplayNameRef.current : item.sessionTitle || item.branch || '子 Worker';
            const titleText = `${item.repoName ? `${item.repoName} · ` : ''}${who} ${kindLabel}`;

            if (cfg?.notifyDesktop && typeof Notification !== 'undefined' && Notification.permission === 'granted') {
              try {
                const dn = new Notification(titleText, {
                  body: item.summary || '请点击查看并确认',
                  tag: `cove-${item.sessionId}`,
                });
                dn.onclick = () => {
                  window.focus();
                  jumpToNotificationRef.current(item);
                  dn.close();
                };
              } catch {
                // ignore browser notification failures
              }
            }
            showToastRef.current(titleText, {
              label: '去确认 →',
              onClick: () => jumpToNotificationRef.current(item),
            });
          }
          break;
        }
        case 'notification.resolved':
          if (p?.sessionId) {
            setNotifications((prev) =>
              prev.map((n) => (n.sessionId === p.sessionId && !n.read ? { ...n, read: true } : n)),
            );
          }
          break;
        case 'notification.read':
          if (p?.id) {
            setNotifications((prev) => prev.map((n) => (n.id === p.id ? { ...n, read: true } : n)));
          }
          break;
        case 'notification.read_all':
          setNotifications((prev) => prev.map((n) => ({ ...n, read: true })));
          break;
        case 'adapters.updated':
          if (Array.isArray(p)) setAdapters(p);
          break;
        case 'config.updated':
          if (p) setConfigRes((prev) => (prev ? { ...prev, config: p } : prev));
          break;
        case 'repo.created':
          setRepos((prev) => (prev.some((r) => r.id === p.id) ? prev : [...prev, p]));
          break;
        case 'repo.updated':
          setRepos((prev) => prev.map((r) => (r.id === p.id ? p : r)));
          break;
        case 'repo.deleted':
          setRepos((prev) => prev.filter((r) => r.id !== p.id));
          setWorktrees((prev) => prev.filter((w) => w.repoId !== p.id));
          break;
        case 'worktree.created':
          setWorktrees((prev) => (prev.some((w) => w.id === p.id) ? prev : [...prev, p]));
          break;
        case 'worktree.updated':
          setWorktrees((prev) => prev.map((w) => (w.id === p.id ? p : w)));
          break;
        case 'worktree.deleted':
          setWorktrees((prev) => prev.filter((w) => w.id !== p.id));
          setSessions((prev) => prev.filter((s) => s.worktreeId !== p.id));
          break;
      }
    };

    connect();
    return () => {
      closed = true;
      if (timer) window.clearTimeout(timer);
      ws?.close();
    };
  }, [booting, authError]);

  // Live running sub-workers for the active repo (shown as compact quick-jump pills above composer)
  const runningWorkers = useMemo(
    () =>
      (leadWorkersRepoId === activeRepo?.id ? leadWorkers : []).filter(
        (w) =>
          (w.status === 'running' || w.status === 'starting' || w.status === 'waiting') &&
          w.session.id !== activeSessionId,
      ),
    [activeRepo?.id, leadWorkers, leadWorkersRepoId, activeSessionId],
  );

  // Periodically refresh workers for active repo while any worker is running or viewing Lead
  const hasRunningWorker = runningWorkers.length > 0;
  useEffect(() => {
    if (!activeRepo?.id) return;
    if (!hasRunningWorker && activeSession?.role !== 'lead') return;
    const t = window.setInterval(() => refreshLeadWorkers(activeRepo.id), 4500);
    return () => window.clearInterval(t);
  }, [activeRepo?.id, hasRunningWorker, activeSession?.role, refreshLeadWorkers]);

  // Load persisted messages + live activeTurn snapshot when switching to a session,
  // carefully merging any newer in-flight WebSocket deltas/steps instead of overwriting them.
  const ensureMessagesLoaded = useCallback(async (sessionId: string) => {
    try {
      const { messages: fetched, activeTurn } = await api.listMessagesWithState(sessionId);
      setMessagesBySession((prev) => {
        const existing = prev[sessionId] || [];
        if (existing.length === 0) {
          return { ...prev, [sessionId]: fetched };
        }
        const existingById = new Map(existing.map((m) => [m.id, m]));
        const merged = fetched.map((fm) => {
          const em = existingById.get(fm.id);
          if (!em) return fm;
          // If the turn is still streaming (no durationMs yet), never let a stale DB fetch erase newer WS deltas/steps.
          if (fm.role === 'assistant' && fm.durationMs === undefined) {
            const content = em.content.length > fm.content.length ? em.content : fm.content;
            const stepsJson =
              (em.stepsJson || '[]').length > (fm.stepsJson || '[]').length ? em.stepsJson : fm.stepsJson;
            return { ...fm, content, stepsJson };
          }
          return fm;
        });
        // Preserve any brand-new WS messages created while HTTP fetch was in flight.
        const fetchedIds = new Set(fetched.map((m) => m.id));
        for (const em of existing) {
          if (!fetchedIds.has(em.id)) {
            merged.push(em);
          }
        }
        return { ...prev, [sessionId]: merged };
      });
      if (activeTurn && activeTurn.messageId) {
        setStreamingMsgBySession((prev) => ({ ...prev, [sessionId]: activeTurn.messageId }));
        setLiveProgressBySession((prev) => {
          const cur = prev[sessionId];
          return {
            ...prev,
            [sessionId]: {
              messageId: activeTurn.messageId,
              toolUseId: activeTurn.progress?.toolUseId || cur?.toolUseId,
              parentToolUseId: activeTurn.progress?.parentToolUseId || cur?.parentToolUseId,
              toolName: activeTurn.progress?.toolName || cur?.toolName,
              elapsedSeconds: activeTurn.progress?.elapsedSeconds ?? cur?.elapsedSeconds,
              heartbeat: activeTurn.progress?.heartbeat ?? cur?.heartbeat,
              startedAt: activeTurn.startedAt || cur?.startedAt || Date.now(),
              updatedAt: activeTurn.updatedAt || Date.now(),
            },
          };
        });
      }
    } catch {
      // ignore
    }
  }, []);

  useEffect(() => {
    if (activeSessionId) {
      ensureMessagesLoaded(activeSessionId);
    }
  }, [activeSessionId, ensureMessagesLoaded]);

  // Refresh git diff for active worktree
  const refreshDiff = useCallback(
    async (wtId?: string | null) => {
      const id = wtId ?? activeWorktreeIdRef.current;
      if (!id) {
        setWorktreeDiff(null);
        return;
      }
      if (id !== activeWorktreeIdRef.current) return;
      const requestId = ++diffRequestRef.current;
      const isCurrent = () => id === activeWorktreeIdRef.current && requestId === diffRequestRef.current;
      setDiffLoading(true);
      try {
        const files = await api.listChanges(id);
        if (!isCurrent()) return;
        setWorktreeDiff({ worktreeId: id, files });
        setChangeCounts((prev) => ({ ...prev, [id]: files.length }));
      } catch {
        if (isCurrent()) setWorktreeDiff(null);
      } finally {
        if (isCurrent()) setDiffLoading(false);
      }
    },
    [],
  );

  const activeSessionBusy = activeSession?.status === 'running' || activeSession?.status === 'starting';
  const isWorkerWorktree = Boolean(activeWorktree && !activeWorktree.isLead);
  useEffect(() => {
    if (activeWorktreeId) {
      refreshDiff(activeWorktreeId);
    } else {
      setWorktreeDiff(null);
      setDiffLoading(false);
    }
  }, [activeWorktreeId, activeSessionBusy, refreshDiff]);

  useEffect(() => {
    if (!activeWorktreeId || !isWorkerWorktree) {
      setBranchDiff(null);
      return;
    }
    let cancelled = false;
    const id = activeWorktreeId;
    api.listChanges(id, 'branch').then(
      (files) => { if (!cancelled) setBranchDiff({ worktreeId: id, files }); },
      () => { if (!cancelled) setBranchDiff(null); },
    );
    return () => { cancelled = true; };
  }, [activeWorktreeId, activeSessionBusy, isWorkerWorktree]);

  // Drag-resize sidebar width
  useEffect(() => {
    if (!resizingSidebar) return;
    const onMove = (e: MouseEvent) => {
      const next = Math.max(200, Math.min(420, Math.round(e.clientX)));
      setSidebarWidth(next);
    };
    const onUp = () => {
      setResizingSidebar(false);
      document.body.style.cursor = '';
      document.body.style.userSelect = '';
    };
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
  }, [resizingSidebar]);

  useEffect(() => {
    try {
      window.localStorage.setItem('cove.sidebarWidth', String(sidebarWidth));
    } catch {
      // ignore
    }
  }, [sidebarWidth]);

  // Config & Theme helpers
  const saveConfig = useCallback(async (next: CoveConfig) => {
    const res = await api.updateConfig(next);
    setConfigRes(res);
  }, []);

  const toggleTheme = useCallback(() => {
    if (!configRes) return;
    const nextTheme: ThemeMode = theme === 'light' ? 'dark' : 'light';
    saveConfig({ ...configRes.config, theme: nextTheme }).catch((err) => showToast(err.message));
  }, [configRes, saveConfig, showToast, theme]);

  const openInEditor = useCallback(
    async (editorId: EditorId, target: OpenInEditorTarget) => {
      const ed = editorOptions.find((e) => e.id === editorId);
      if (!ed) return;
      if (!ed.available) {
        showToast(`未检测到 ${ed.name} 启动器`, {
          label: '打开设置',
          onClick: () => openSettings('editors'),
        });
        return;
      }
      try {
        const res = await api.openInEditor({
          editorId,
          repoId: target.repoId,
          worktreeId: target.worktreeId,
        });
        const targetName = target.label || res.target;
        showToast(`已在 ${ed.name} 中打开${targetName ? ` · ${targetName}` : ''}`);
        if (target.remember !== false && configRes && configRes.config.defaultEditor !== editorId) {
          saveConfig({ ...configRes.config, defaultEditor: editorId }).catch(() => {});
        }
      } catch (err: any) {
        showToast(err?.message || `打开 ${ed.name} 失败`);
      }
    },
    [configRes, editorOptions, openSettings, saveConfig, showToast],
  );

  const pickDefaultAdapter = useCallback((): AdapterStatus | undefined => {
    const preferred = ['claude', 'codebuddy', 'opencode', 'trae', 'codex', 'gemini', 'shell'];
    for (const id of preferred) {
      const found = adapters.find((a) => a.id === id && a.available);
      if (found) return found;
    }
    return adapters.find((a) => a.id === 'claude') || adapters[0];
  }, [adapters]);

  const handleRelocateDataDir = useCallback(
    async (nextDir: string) => {
      const res = await api.setDataDir(nextDir, true);
      setConfigRes(res);
      setMessagesBySession({});
      await loadAll();
      showToast(`Forktail 数据目录已切换至 ${res.dataDir}`);
    },
    [loadAll, showToast],
  );

  // Actions
  const handleAddRepo = async (rootPath: string, name?: string) => {
    const repo = await api.addRepo(rootPath, name);
    setRepos((prev) => (prev.some((r) => r.id === repo.id) ? prev : [...prev, repo]));
    setNewTaskRepoId(repo.id);
    showToast(`已添加项目 ${repo.name}`);
  };

  const handleDeleteRepo = (repo: Repo) => {
    setConfirmDialog({
      title: `移除项目「${repo.name}」`,
      description: '将从 Forktail 工作台移除该项目记录并停止关联会话，不会删除本地 Git 仓库文件。',
      confirmLabel: '确认移除',
      tone: 'danger',
      onConfirm: async () => {
        navigationIntentRef.current += 1;
        try {
          await api.deleteRepo(repo.id);
          setRepos((prev) => prev.filter((r) => r.id !== repo.id));
          setWorktrees((prev) => prev.filter((w) => w.repoId !== repo.id));
          setConfirmDialog(null);
          showToast(`已移除项目 ${repo.name}`);
        } catch (err: any) {
          setConfirmDialog(null);
          showToast(`移除失败: ${err.message}`);
        }
      },
    });
  };

  const handleSelectLead = useCallback(
    async (repo: Repo) => {
      const navigationIntent = ++navigationIntentRef.current;
      try {
        const res = await api.ensureRepoLead(repo.id);
        if (navigationIntent !== navigationIntentRef.current) return;
        setRepos((prev) => prev.map((r) => (r.id === res.repo.id ? res.repo : r)));
        setWorktrees((prev) => (prev.some((w) => w.id === res.worktree.id) ? prev : [...prev, res.worktree]));
        setSessions((prev) =>
          prev.some((s) => s.id === res.session.id)
            ? prev.map((s) => (s.id === res.session.id ? res.session : s))
            : [...prev, res.session],
        );
        setActiveWorktreeId(res.worktree.id);
        setActiveSessionId(res.session.id);
        setNewTaskOpen(false);
        refreshLeadWorkers(repo.id);
      } catch (err: any) {
        if (navigationIntent !== navigationIntentRef.current) return;
        showToast(`打开 ${leadDisplayName} 失败: ${err.message}`);
      }
    },
    [leadDisplayName, refreshLeadWorkers, showToast],
  );

  const handleJumpToWorker = (worker: WorkerSummary) => {
    navigationIntentRef.current += 1;
    setWorktrees((prev) => (prev.some((w) => w.id === worker.worktree.id) ? prev : [...prev, worker.worktree]));
    setSessions((prev) => (prev.some((s) => s.id === worker.session.id) ? prev : [...prev, worker.session]));
    setActiveWorktreeId(worker.worktree.id);
    setActiveSessionId(worker.session.id);
    setNewTaskOpen(false);
  };

  const handleMarkNotificationRead = useCallback(async (id: string) => {
    setNotifications((prev) => prev.map((n) => (n.id === id ? { ...n, read: true } : n)));
    try {
      await api.readNotification(id);
    } catch {
      // ignore transient errors
    }
  }, []);

  const handleMarkAllNotificationsRead = useCallback(async () => {
    setNotifications((prev) => prev.map((n) => ({ ...n, read: true })));
    try {
      await api.readAllNotifications();
    } catch {
      // ignore transient errors
    }
  }, []);

  const handleJumpToNotification = useCallback(
    async (item: NotificationItem) => {
      const navigationIntent = ++navigationIntentRef.current;
      if (item.worktreeId && item.sessionId) {
        if (!worktrees.some((w) => w.id === item.worktreeId) || !sessions.some((s) => s.id === item.sessionId)) {
          try {
            const [wtList, sessList] = await Promise.all([api.listWorktrees(), api.listSessions()]);
            setWorktrees(wtList);
            setSessions(sessList);
          } catch {
            // ignore
          }
        }
        if (navigationIntent === navigationIntentRef.current) {
          setActiveWorktreeId(item.worktreeId);
          setActiveSessionId(item.sessionId);
          setNewTaskOpen(false);
        }
      }
      // Pending confirmations (permission / question / error) are todos:
      // NEVER dismiss them just from viewing; only auto-read informational worker_done notices.
      const isPendingTodo =
        item.kind === 'permission' || item.kind === 'question' || item.kind === 'error';
      if (!item.read && !isPendingTodo) {
        handleMarkNotificationRead(item.id);
      }
    },
    [worktrees, sessions, handleMarkNotificationRead],
  );
  jumpToNotificationRef.current = handleJumpToNotification;

  const openNewTaskHome = useCallback((repoId?: string) => {
    navigationIntentRef.current += 1;
    setNewTaskRepoId(repoId || activeRepoIdRef.current || null);
    setNewTaskOpen(true);
  }, []);

  const handleLaunchNewTask = async (payload: LaunchTaskPayload) => {
    const navigationIntent = ++navigationIntentRef.current;
    const repo = repos.find((r) => r.id === payload.repoId);
    if (!repo) {
      showToast('未找到选定项目');
      return;
    }

    const cleanPrompt = payload.prompt.trim();
    const rawHeadline = (payload.customName || cleanPrompt.split(/\r?\n/)[0] || '新任务').trim();
    const taskTitle = rawHeadline.length > 26 ? rawHeadline.slice(0, 26) : rawHeadline;

    let targetWorktree: Worktree;
    let targetSession: Session;

    if (payload.mode === 'managed') {
      // 托管给总管 (Lead)
      const res = await api.ensureRepoLead(repo.id, {
        adapterId: payload.adapterId,
        model: payload.model,
        permissionMode: payload.permissionMode,
      });
      targetWorktree = res.worktree;
      targetSession = res.session;
      // Sync user-selected adapter/model/permission/effort/contextWindow onto Lead if changed
      const needsPatch =
        targetSession.adapterId !== payload.adapterId ||
        targetSession.model !== payload.model ||
        targetSession.permissionMode !== payload.permissionMode ||
        targetSession.effort !== payload.effort ||
        (targetSession.contextWindow ?? 0) !== payload.contextWindow;
      if (needsPatch) {
        try {
          targetSession = await api.patchSession(targetSession.id, {
            adapterId: payload.adapterId,
            model: payload.model,
            permissionMode: payload.permissionMode,
            effort: payload.effort,
            contextWindow: payload.contextWindow,
          });
        } catch {
          // keep existing session settings
        }
      }
      setRepos((prev) => prev.map((r) => (r.id === res.repo.id ? res.repo : r)));
      setWorktrees((prev) => (prev.some((w) => w.id === targetWorktree.id) ? prev : [...prev, targetWorktree]));
      setSessions((prev) =>
        prev.some((s) => s.id === targetSession.id)
          ? prev.map((s) => (s.id === targetSession.id ? targetSession : s))
          : [...prev, targetSession],
      );
    } else if (payload.mode === 'worktree') {
      // 独立 Worktree
      const wt = await api.createWorktree({
        repoId: repo.id,
        name: payload.customName || taskTitle,
        baseBranch: payload.baseBranch,
      });
      targetWorktree = wt;
      setWorktrees((prev) => (prev.some((w) => w.id === wt.id) ? prev : [...prev, wt]));
      const sess = await api.createSession({
        worktreeId: wt.id,
        adapterId: payload.adapterId,
        title: payload.customName || taskTitle,
        mode: 'chat',
        model: payload.model,
        permissionMode: payload.inheritPermission ? undefined : payload.permissionMode,
        effort: payload.effort,
        contextWindow: payload.contextWindow,
      });
      targetSession = sess;
      setSessions((prev) => (prev.some((s) => s.id === sess.id) ? prev : [...prev, sess]));
    } else {
      // 主目录直连 (standalone non-lead session on repo root worktree)
      const res = await api.ensureRepoLead(repo.id);
      targetWorktree = res.worktree;
      setWorktrees((prev) => (prev.some((w) => w.id === targetWorktree.id) ? prev : [...prev, targetWorktree]));
      setSessions((prev) => (prev.some((s) => s.id === res.session.id) ? prev : [...prev, res.session]));
      const sess = await api.createSession({
        worktreeId: targetWorktree.id,
        adapterId: payload.adapterId,
        title: taskTitle,
        mode: 'chat',
        model: payload.model,
        permissionMode: payload.permissionMode,
        effort: payload.effort,
        contextWindow: payload.contextWindow,
      });
      targetSession = sess;
      setSessions((prev) => (prev.some((s) => s.id === sess.id) ? prev : [...prev, sess]));
    }

    // Build attachments (file_refs + upload any staged images/files)
    const attachments: AttachmentItem[] = payload.fileRefs.map((entry) => ({
      id: `ref_${entry.path}`,
      type: 'file_ref',
      sessionId: targetSession.id,
      name: entry.name,
      path: entry.path,
      size: entry.size,
    }));
    for (const f of payload.stagedFiles) {
      try {
        const uploaded = await api.uploadAttachment(targetSession.id, f);
        attachments.push(uploaded);
      } catch (err: any) {
        showToast(`上传附件 ${f.name} 失败: ${err.message}`);
      }
    }

    if (navigationIntent === navigationIntentRef.current) {
      setActiveWorktreeId(targetWorktree.id);
      setActiveSessionId(targetSession.id);
      setNewTaskOpen(false);
    }

    try {
      await api.sendMessage(targetSession.id, cleanPrompt, {
        model: targetSession.model,
        permissionMode: targetSession.permissionMode,
        effort: targetSession.effort,
        attachments: attachments.length > 0 ? attachments : undefined,
      });
      // For manually created tasks without an explicit custom name, ask AI to summarize a crisp title in the background.
      if (payload.mode !== 'managed' && !payload.customName && cleanPrompt.length > 0) {
        api.summarizeSessionTitle(targetSession.id, cleanPrompt, payload.mode === 'worktree').catch(() => {});
      }
      setTimeout(() => {
        refreshDiff(targetWorktree.id);
        refreshLeadWorkers(repo.id);
      }, 1400);
    } catch (err: any) {
      showToast(`发送首条消息失败: ${err.message}`);
    }
  };

  const handleDeleteWorktree = (wt: Worktree) => {
    navigationIntentRef.current += 1;
    setConfirmDialog({
      title: `清理 Worktree「${wt.name}」`,
      description: `将终止该工作区下全部运行中的会话并移除隔离目录（分支 ${wt.branch}）。`,
      confirmLabel: '确认清理',
      tone: 'danger',
      onConfirm: async () => {
        try {
          await api.deleteWorktree(wt.id, false);
          setWorktrees((prev) => prev.filter((w) => w.id !== wt.id));
          setSessions((prev) => prev.filter((s) => s.worktreeId !== wt.id));
          if (activeWorktreeId === wt.id) {
            const rest = worktrees.filter((w) => w.id !== wt.id);
            setActiveWorktreeId(rest[0]?.id ?? null);
          }
          setConfirmDialog(null);
          showToast(`已清理 Worktree: ${wt.name}`);
        } catch (err: any) {
          // Smoothly switch to force-delete confirmation inside the same custom modal
          setConfirmDialog({
            title: `强制清理 Worktree「${wt.name}」？`,
            description: '检测到工作区存在未提交改动，常规清理已被安全拦截。是否使用 --force 强制删除目录？',
            detail: err.message,
            confirmLabel: '强制删除 (--force)',
            tone: 'warning',
            onConfirm: async () => {
              try {
                await api.deleteWorktree(wt.id, true);
                setWorktrees((prev) => prev.filter((w) => w.id !== wt.id));
                setSessions((prev) => prev.filter((s) => s.worktreeId !== wt.id));
                if (activeWorktreeId === wt.id) {
                  const rest = worktrees.filter((w) => w.id !== wt.id);
                  setActiveWorktreeId(rest[0]?.id ?? null);
                }
                setConfirmDialog(null);
                showToast(`已强制清理 Worktree: ${wt.name}`);
              } catch (err2: any) {
                setConfirmDialog(null);
                showToast(`强制清理失败: ${err2.message}`);
              }
            },
          });
        }
      },
    });
  };

  const handleStartDefaultSession = async () => {
    if (!activeWorktreeId) return;
    const ad = pickDefaultAdapter();
    if (!ad) {
      showToast('未配置任何 CLI 预设');
      return;
    }
    try {
      const sess = await api.createSession({
        worktreeId: activeWorktreeId,
        adapterId: ad.id,
        mode: 'chat',
        model: ad.defaultModel || '',
        effort: 'high',
        contextWindow: MAX_CONTEXT_WINDOW,
      });
      setSessions((prev) => (prev.some((s) => s.id === sess.id) ? prev : [...prev, sess]));
      setActiveSessionId(sess.id);
    } catch (err: any) {
      showToast(`启动会话失败: ${err.message}`);
    }
  };

  const handleDeleteSession = async (sessionId: string) => {
    try {
      await api.deleteSession(sessionId);
      setSessions((prev) => prev.filter((s) => s.id !== sessionId));
    } catch (err: any) {
      showToast(`关闭会话失败: ${err.message}`);
    }
  };

  const handleRefreshAdapterModels = useCallback(
    async (adapterId: string) => {
      const res = await api.refreshAdapterModels(adapterId);
      setAdapters(res.adapters);
      return res;
    },
    [],
  );

  const handleModelChange = async (sessionId: string, model: string) => {
    try {
      const updated = await api.patchSession(sessionId, { model });
      setSessions((prev) => prev.map((s) => (s.id === sessionId ? updated : s)));
    } catch (err: any) {
      showToast(`切换模型失败: ${err.message}`);
    }
  };

  const handlePermissionChange = async (sessionId: string, permissionMode: PermissionMode) => {
    try {
      const updated = await api.patchSession(sessionId, { permissionMode });
      setSessions((prev) => prev.map((s) => (s.id === sessionId ? updated : s)));
    } catch (err: any) {
      showToast(`切换权限模式失败: ${err.message}`);
    }
  };

  const confirmRestoreWorktreeFiles = (worktreeId: string, paths: string[]) => {
    const files = [...new Set(paths)];
    if (files.length === 0) return;
    const bulk = files.length > 1;
    const hasUntracked = diffFiles.some((change) => files.includes(change.path) && change.untracked);
    setConfirmDialog({
      title: bulk ? '还原 ' + files.length + ' 个文件' : '还原文件',
      description: '会丢弃下列文件已暂存和未暂存的改动，并恢复到当前分支的 HEAD。' +
        (hasUntracked ? '其中未跟踪的文件会被删除。' : ''),
      detail: files.join('\n'),
      confirmLabel: bulk ? '还原全部所列文件' : (hasUntracked ? '删除未跟踪文件' : '还原文件'),
      tone: 'danger',
      onConfirm: async () => {
        const failed: { path: string; reason: string }[] = [];
        for (const path of files) {
          try {
            await api.restoreWorktreeFile(worktreeId, path);
          } catch (error) {
            failed.push({ path, reason: error instanceof Error ? error.message : String(error) });
          }
        }
        await refreshDiff(worktreeId);
        if (failed.length === 0) {
          setConfirmDialog(null);
          showToast(bulk ? '已还原 ' + files.length + ' 个文件' : '已还原 ' + files[0]);
          return;
        }
        setConfirmDialog({
          title: '还原结果',
          description: '已还原 ' + (files.length - failed.length) + ' 个文件，' + failed.length + ' 个失败。',
          detail: failed.map(({ path, reason }) => path + ' · ' + reason).join('\n'),
          tone: 'warning',
          confirmLabel: '知道了',
          onConfirm: () => setConfirmDialog(null),
        });
      },
    });
  };

  const confirmRestoreWorktreeFile = (worktreeId: string, file: string) =>
    confirmRestoreWorktreeFiles(worktreeId, [file]);

  const confirmMergeWorktree = (worktreeId: string, targetBranch: string, sourceBranch: string) => {
    const worktreeName = worktrees.find((wt) => wt.id === worktreeId)?.name || sourceBranch;
    const repoName = worktrees.find((wt) => wt.id === worktreeId)
      ? repos.find((repo) => repo.id === worktrees.find((wt) => wt.id === worktreeId)?.repoId)?.name
      : undefined;
    setConfirmDialog({
      title: `合并「${worktreeName}」`,
      description: `确认将分支 ${sourceBranch} 快进合并到 ${repoName ? `项目 ${repoName} 的` : ''}当前分支 ${targetBranch}？`,
      detail: '只合并已提交改动；此操作保留源 Worktree 和分支。根目录与 Worktree 都必须保持干净，且 Agent 不能仍在运行。',
      confirmLabel: '确认合并',
      tone: 'warning',
      onConfirm: async () => {
        try {
          await api.mergeWorktree(worktreeId);
          await refreshDiff(worktreeId);
          setConfirmDialog(null);
          setDiffOpen(false);
          showToast(`已将 ${sourceBranch} 快进合并到 ${targetBranch}`);
        } catch (err: any) {
          setConfirmDialog(null);
          showToast(`合并失败：${err?.message || '请检查 Git 状态'}`);
        }
      },
    });
  };

  const runChecksForActiveWorktree = async () => {
    if (!activeSession || activeSession.worktreeId !== activeWorktreeId) {
      showToast('请先在此工作区选择一个会话');
      return;
    }
    if (['starting', 'running', 'waiting'].includes(activeSession.status)) {
      showToast('当前会话仍在运行或等待确认，请完成后再运行检查');
      return;
    }
    const session = activeSession;
    const promptText =
      '请在当前工作区中依据项目现有配置执行最合适的自动化检查（先查看 package.json、go.mod、Makefile、pyproject.toml 等项目配置）。不要修改文件。完成后只汇报实际执行的命令、进程退出码和简短结果；如果没有合适的检查命令，明确说明。';
    setDiffOpen(false);
    try {
      await api.sendMessage(session.id, promptText, {
        model: session.model,
        permissionMode: session.permissionMode,
        effort: session.effort,
      });
    } catch (err: any) {
      showToast(`启动检查失败：${err?.message || '未知错误'}`);
    }
  };

  const handleEffortChange = async (sessionId: string, effort: EffortLevel) => {
    try {
      const updated = await api.patchSession(sessionId, { effort });
      setSessions((prev) => prev.map((s) => (s.id === sessionId ? updated : s)));
    } catch (err: any) {
      showToast(`切换推理强度失败: ${err.message}`);
    }
  };

  const handleAdapterChange = async (sessionId: string, adapterId: string) => {
    try {
      const updated = await api.patchSession(sessionId, { adapterId });
      setSessions((prev) => prev.map((s) => (s.id === sessionId ? updated : s)));
      showToast(`已切换为 ${updated.title}`);
    } catch (err: any) {
      showToast(`切换 CLI 预设失败: ${err.message}`);
    }
  };

  const handleContextWindowChange = async (sessionId: string, contextWindow: number) => {
    try {
      const updated = await api.patchSession(sessionId, { contextWindow });
      setSessions((prev) => prev.map((s) => (s.id === sessionId ? updated : s)));
      showToast(contextWindow === 0 ? '已恢复自动上下文窗口' : `已设置上下文窗口为 ${contextWindow >= 1_000_000 ? '1M' : `${contextWindow / 1000}K`}`);
    } catch (err: any) {
      showToast(`设置上下文窗口失败: ${err.message}`);
    }
  };

  const handleCompactSession = async (sessionId: string) => {
    if (compactingSessionId) return;
    setCompactingSessionId(sessionId);
    try {
      const res = await api.compactSession(sessionId);
      setSessions((prev) => prev.map((s) => (s.id === sessionId ? res.session : s)));
      if (res.message) {
        setMessagesBySession((prev) => {
          const list = prev[sessionId] || [];
          if (list.some((m) => m.id === res.message.id)) return prev;
          return { ...prev, [sessionId]: [...list, res.message] };
        });
      }
      showToast('上下文已压缩，底层会话已重置并保留交接记忆');
    } catch (err: any) {
      showToast(`压缩上下文失败: ${err.message}`);
    } finally {
      setCompactingSessionId(null);
    }
  };

  const handleUploadFiles = async (files: File[]) => {
    if (!activeSession || files.length === 0) return;
    setUploading(true);
    try {
      const uploaded: AttachmentItem[] = [];
      for (const f of files) {
        if (f.size > 10 * 1024 * 1024) {
          showToast(`文件 ${f.name} 超过 10MB 限制`);
          continue;
        }
        const att = await api.uploadAttachment(activeSession.id, f);
        uploaded.push(att);
      }
      if (uploaded.length > 0) {
        setAttachmentsBySession((prev) => ({
          ...prev,
          [activeSession.id]: [...(prev[activeSession.id] || []), ...uploaded],
        }));
      }
    } catch (err: any) {
      showToast(`上传附件失败: ${err.message}`);
    } finally {
      setUploading(false);
    }
  };

  const handleAddFileRef = (entry: WorkspaceFileEntry) => {
    if (!activeSession) return;
    setAttachmentsBySession((prev) => {
      const cur = prev[activeSession.id] || [];
      if (cur.some((a) => a.type === 'file_ref' && a.path === entry.path)) {
        return prev;
      }
      const nextItem: AttachmentItem = {
        id: `ref_${entry.path}`,
        type: 'file_ref',
        sessionId: activeSession.id,
        name: entry.name,
        path: entry.path,
        size: entry.size,
      };
      return { ...prev, [activeSession.id]: [...cur, nextItem] };
    });
  };

  const handleRemoveAttachment = (sessionId: string, attId: string) => {
    setAttachmentsBySession((prev) => ({
      ...prev,
      [sessionId]: (prev[sessionId] || []).filter((a) => a.id !== attId),
    }));
  };

  const handleActionClick = async (sess: Session, _msg: ChatMessage, action: MessageAction) => {
    if (action.kind === 'open_worker') {
      const navigationIntent = ++navigationIntentRef.current;
      const targetWtId = action.worktreeId;
      const targetSessId = action.workerSessionId;
      if (targetWtId && targetSessId) {
        if (!worktrees.some((w) => w.id === targetWtId) || !sessions.some((s) => s.id === targetSessId)) {
          try {
            const [wtList, sessList] = await Promise.all([api.listWorktrees(), api.listSessions()]);
            setWorktrees(wtList);
            setSessions(sessList);
          } catch {
            // ignore
          }
        }
        if (navigationIntent !== navigationIntentRef.current) return;
        setActiveWorktreeId(targetWtId);
        setActiveSessionId(targetSessId);
      }
      return;
    }

    if (action.kind === 'set_permission_and_reply') {
      const targetPerm: PermissionMode = action.permissionMode || 'bypassPermissions';
      const updated = await api.patchSession(sess.id, { permissionMode: targetPerm });
      setSessions((prev) => prev.map((s) => (s.id === sess.id ? updated : s)));
      const replyText = action.replyText || '请继续执行刚才的操作。';
      setNotifications((prev) =>
        prev.map((n) => (n.sessionId === sess.id && !n.read ? { ...n, read: true } : n)),
      );
      await api.sendMessage(sess.id, replyText, {
        model: updated.model,
        permissionMode: targetPerm,
        effort: updated.effort,
      });
      setTimeout(() => refreshDiff(activeWorktreeId), 1200);
      return;
    }

    if (action.kind === 'reply') {
      const replyText = action.replyText || action.label;
      setNotifications((prev) =>
        prev.map((n) => (n.sessionId === sess.id && !n.read ? { ...n, read: true } : n)),
      );
      await api.sendMessage(sess.id, replyText, {
        model: sess.model,
        permissionMode: sess.permissionMode,
        effort: sess.effort,
      });
      setTimeout(() => refreshDiff(activeWorktreeId), 1200);
    }
  };

  const handleNotificationQuickAction = async (item: NotificationItem, action: MessageAction) => {
    const targetSess = sessions.find((s) => s.id === item.sessionId);
    if (!targetSess) {
      await handleJumpToNotification(item);
      return;
    }
    try {
      await handleActionClick(
        targetSess,
        {
          id: item.messageId || '',
          sessionId: item.sessionId,
          role: 'assistant',
          content: item.summary,
          stepsJson: '[]',
          model: targetSess.model,
          createdAt: item.createdAt,
        },
        action,
      );
      if (!item.read) {
        await handleMarkNotificationRead(item.id);
      }
      showToast(`已回复「${action.label}」`);
    } catch (err: any) {
      showToast(`操作失败: ${err.message}`);
    }
  };

  const handleStopSession = async (sessionId: string) => {
    try {
      await api.stopSession(sessionId);
    } catch (err: any) {
      showToast(`停止失败: ${err.message}`);
    }
  };

  const executeRecallMessage = async (sess: Session, msg: ChatMessage) => {
    if (recallingMsgId) return;
    setRecallingMsgId(msg.id);
    try {
      const res = await api.recallMessage(sess.id, msg.id);
      setStreamingMsgBySession((prev) => {
        if (!prev[sess.id]) return prev;
        const next = { ...prev };
        delete next[sess.id];
        return next;
      });
      setLiveProgressBySession((prev) => {
        if (!prev[sess.id]) return prev;
        const next = { ...prev };
        delete next[sess.id];
        return next;
      });
      setMessagesBySession((prev) => ({ ...prev, [sess.id]: res.messages || [] }));
      if (res.session) {
        setSessions((prev) => prev.map((s) => (s.id === sess.id ? res.session : s)));
      }
      setNotifications((prev) =>
        prev.map((n) => (n.sessionId === sess.id && !n.read ? { ...n, read: true } : n)),
      );

      // Restore recalled content & attachments into composer if still viewing this session
      if (activeSessionIdRef.current === sess.id && res.recalled) {
        if (res.recalled.content) {
          setPrompt(res.recalled.content);
        }
        if (res.recalled.attachmentsJson && res.recalled.attachmentsJson !== '[]') {
          try {
            const parsedAtts = JSON.parse(res.recalled.attachmentsJson);
            if (Array.isArray(parsedAtts) && parsedAtts.length > 0) {
              setAttachmentsBySession((prev) => ({ ...prev, [sess.id]: parsedAtts }));
            }
          } catch {
            // ignore malformed attachment JSON
          }
        }
        window.setTimeout(() => {
          const el = textareaRef.current;
          if (!el) return;
          el.focus();
          const sel = window.getSelection();
          if (sel) {
            const range = document.createRange();
            range.selectNodeContents(el);
            range.collapse(false);
            sel.removeAllRanges();
            sel.addRange(range);
          }
        }, 25);
      }

      showToast(
        res.deletedCount > 2
          ? `已撤回本轮及后续对话（共 ${res.deletedCount} 条），内容已放回输入框`
          : '已撤回本轮对话，内容已放回输入框',
      );
    } catch (err: any) {
      showToast(`撤回失败: ${err.message}`);
    } finally {
      setRecallingMsgId(null);
    }
  };

  const handleRecallMessage = (sess: Session, msg: ChatMessage, laterTurnsCount: number) => {
    if (recallingMsgId) return;
    if (laterTurnsCount === 0) {
      void executeRecallMessage(sess, msg);
      return;
    }
    setConfirmDialog({
      title: `撤回本轮及后续 ${laterTurnsCount} 轮对话？`,
      description: '将删除这条提问及其后的全部对话记录，并把原内容放回输入框以便修改重发。已写入本地磁盘的代码文件不会被自动回滚。',
      confirmLabel: '确认撤回',
      tone: 'warning',
      onConfirm: async () => {
        setConfirmDialog(null);
        await executeRecallMessage(sess, msg);
      },
    });
  };

  const handleSendPrompt = async () => {
    const text = prompt.trim();
    const pendingAttachments = activeSession ? attachmentsBySession[activeSession.id] || [] : [];
    if ((!text && pendingAttachments.length === 0) || sending || uploading) return;
    if (!activeSession) {
      showToast('请先选择一个项目或工作区');
      return;
    }

    setSending(true);
    setPrompt('');
    if (pendingAttachments.length > 0) {
      setAttachmentsBySession((prev) => ({ ...prev, [activeSession.id]: [] }));
    }
    // Sending a user reply resolves any pending confirmation todo on this session.
    setNotifications((prev) =>
      prev.map((n) => (n.sessionId === activeSession.id && !n.read ? { ...n, read: true } : n)),
    );
    try {
      await api.sendMessage(activeSession.id, text, {
        model: activeSession.model,
        permissionMode: activeSession.permissionMode,
        effort: activeSession.effort,
        attachments: pendingAttachments.length > 0 ? pendingAttachments : undefined,
      });
      setTimeout(() => {
        refreshDiff(activeWorktreeId);
        if (activeSession.role === 'lead' && activeRepo) {
          refreshLeadWorkers(activeRepo.id);
        }
      }, 1400);
    } catch (err: any) {
      showToast(`发送失败: ${err.message}`);
      setPrompt(text);
      if (pendingAttachments.length > 0) {
        setAttachmentsBySession((prev) => ({ ...prev, [activeSession.id]: pendingAttachments }));
      }
    } finally {
      setSending(false);
      textareaRef.current?.focus();
    }
  };

  // Global keyboard shortcuts: Ctrl+K, Ctrl+N, Ctrl+B, Ctrl+D, Ctrl+Tab
  useEffect(() => {
    const onKeyDown = (e: KeyboardEvent) => {
      if ((e.ctrlKey || e.metaKey) && e.key.toLowerCase() === 'k') {
        e.preventDefault();
        setShowPalette((v) => !v);
      } else if ((e.ctrlKey || e.metaKey) && e.key.toLowerCase() === 'n') {
        e.preventDefault();
        openNewTaskHome();
      } else if ((e.ctrlKey || e.metaKey) && e.key.toLowerCase() === 'b') {
        e.preventDefault();
        setSidebarOpen((v) => !v);
      } else if ((e.ctrlKey || e.metaKey) && e.key.toLowerCase() === 'd') {
        e.preventDefault();
        toggleDiffModal();
      } else if (e.ctrlKey && e.key === 'Tab' && worktreeSessions.length > 1) {
        e.preventDefault();
        const curIdx = worktreeSessions.findIndex((s) => s.id === activeSessionId);
        const nextIdx = (curIdx + 1) % worktreeSessions.length;
        navigationIntentRef.current += 1;
        setActiveSessionId(worktreeSessions[nextIdx].id);
      }
    };
    window.addEventListener('keydown', onKeyDown);
    return () => window.removeEventListener('keydown', onKeyDown);
  }, [worktreeSessions, activeSessionId, openNewTaskHome, toggleDiffModal]);

  // Derived floating pill stats (declared before any early return)
  const diffTotals = useMemo(() => {
    let add = 0;
    let del = 0;
    for (const f of diffFiles) {
      add += f.additions || 0;
      del += f.deletions || 0;
    }
    return { add, del };
  }, [diffFiles]);

  if (booting) {
    return (
      <div
        className="h-full w-full flex items-center justify-center p-6"
        style={{
          background: 'var(--bg-sidebar)',
          color: 'var(--text-primary)',
        }}
      >
        <div
          className="px-5 py-4 rounded-2xl"
          style={{
            background: 'var(--bg-elevated)',
            boxShadow: 'var(--shadow-popover)',
          }}
        >
          <div>
            <div className="text-[13.5px] font-semibold tracking-tight">正在启动 Forktail 工作台...</div>
            <div className="text-[12px]" style={{ color: 'var(--text-muted)' }}>
              正在连接本地服务并加载 Worktree 会话
            </div>
          </div>
        </div>
      </div>
    );
  }

  if (authError) {
    return (
      <div
        className="h-full w-full flex items-center justify-center p-6"
        style={{
          background: 'var(--bg-sidebar)',
          color: 'var(--text-primary)',
        }}
      >
        <form
          onSubmit={handleManualTokenLogin}
          className="w-full max-w-md rounded-2xl p-6 space-y-4"
          style={{
            background: 'var(--bg-elevated)',
            boxShadow: 'var(--shadow-modal)',
          }}
        >
          <div className="text-[16px] font-semibold tracking-tight">Forktail 本地会话验证</div>
          <div className="text-[12.5px] leading-relaxed" style={{ color: 'var(--text-secondary)' }}>
            {authError}
          </div>
          <input
            type="password"
            value={tokenInput}
            onChange={(e) => setTokenInput(e.target.value)}
            placeholder="粘贴启动日志中的 authToken"
            className="w-full px-3 py-2 rounded-lg text-[13px] font-mono outline-none"
            style={{
              background: 'var(--bg-canvas)',
              boxShadow: 'inset 0 0 0 1px var(--border-strong)',
              color: 'var(--text-primary)',
            }}
          />
          <button
            type="submit"
            className="w-full py-2 rounded-lg text-[13px] font-medium cursor-pointer hover:opacity-90 transition-opacity"
            style={{ background: 'var(--ink-bg)', color: 'var(--ink-fg)' }}
          >
            验证并进入
          </button>
        </form>
      </div>
    );
  }

  const activeAdapter = activeSession ? adapterMap.get(activeSession.adapterId) : undefined;
  const activeRunning = activeSession?.status === 'running' || activeSession?.status === 'starting';
  const worktreeBusy = sessions.some((session) => session.worktreeId === activeWorktreeId &&
    (session.status === 'running' || session.status === 'starting'));

  const workspaceLocation = (
    <div className="flex items-center gap-2 min-w-0">
            {newTaskOpen || !activeWorktree ? (
              <div className="flex items-center text-[14px] font-medium" style={{ color: 'var(--text-secondary)' }}>
                <span>新建任务</span>
              </div>
            ) : activeRepo && activeWorktree ? (
              <div className="flex items-center gap-2 min-w-0 text-[14px]">
                <span
                  className="w-4 h-4 inline-flex items-center justify-center shrink-0"
                  style={{ color: 'var(--text-muted)' }}
                >
                  {(activeRepo.isGit ?? !!activeRepo.defaultBranch) ? (
                    <FolderGit2 size={14} strokeWidth={1.85} />
                  ) : (
                    <Folder size={14} strokeWidth={1.85} />
                  )}
                </span>
                <span className="font-semibold truncate max-w-[140px]" style={{ color: 'var(--text-primary)' }}>
                  {activeRepo.name}
                </span>
                <span style={{ color: 'var(--text-faint)' }}>/</span>
                {activeWorktree.isLead && activeSession?.role === 'lead' ? (
                  <>
                    <span className="font-semibold shrink-0" style={{ color: 'var(--text-primary)' }}>{leadDisplayName}</span>
                    {activeRepo.defaultBranch && (
                      <span className="hidden lg:inline-flex items-center gap-1 rounded-md px-2 py-1 font-mono text-[11px]" style={{ background: 'var(--bg-surface)', color: 'var(--text-muted)' }}>
                        <GitBranch size={11} />{activeRepo.defaultBranch}
                      </span>
                    )}
                  </>
                ) : activeWorktree.isLead ? (
                  <>
                    <span className="font-medium truncate max-w-[180px]" style={{ color: 'var(--text-primary)' }}>
                      {activeSession?.title || '主目录对话'}
                    </span>
                    <button
                      type="button"
                      onClick={() => handleSelectLead(activeRepo)}
                      className="cove-btn-ghost hidden sm:inline-flex items-center gap-1 h-6 px-2 rounded-md text-[11.5px] font-medium cursor-pointer shrink-0"
                      style={{ color: 'var(--text-muted)' }}
                      title={`返回 ${activeRepo.name} 的 ${leadDisplayName}`}
                    >
                      <ArrowLeft size={11.5} />
                      <span>返回 {leadDisplayName}</span>
                    </button>
                  </>
                ) : (
                  <>
                    <span
                      className="inline-flex items-center gap-1.5 font-mono text-[12px] truncate max-w-[220px]"
                      style={{ color: 'var(--text-primary)' }}
                    >
                      <GitBranch size={12} className="shrink-0" style={{ color: 'var(--text-muted)' }} />
                      <span className="truncate">{activeWorktree.branch}</span>
                    </span>
                    <button
                      type="button"
                      onClick={() => handleSelectLead(activeRepo)}
                      className="cove-btn-ghost hidden sm:inline-flex items-center gap-1 h-6 px-2 rounded-md text-[11.5px] font-medium cursor-pointer shrink-0"
                      style={{ color: 'var(--text-muted)' }}
                      title={`返回 ${activeRepo.name} 的 ${leadDisplayName}`}
                    >
                      <ArrowLeft size={11.5} />
                      <span>返回 {leadDisplayName}</span>
                    </button>
                  </>
                )}
              </div>
            ) : null}
    </div>
  );

  const headerControls = (
          <div data-mullion-no-drag className="cove-window-no-drag flex items-center gap-2.5 shrink-0">
            <div className="flex items-center gap-0.5">
            {!newTaskOpen && activeWorktree && (activeRepo?.isGit ?? !!activeRepo?.defaultBranch) && (
              <button
                type="button"
                onClick={() => openDiffModal()}
                className="h-7 px-2 rounded-md inline-flex items-center gap-1.5 text-[12px] font-medium transition-colors cursor-pointer hover:bg-[var(--bg-hover)]"
                style={{
                  background: diffOpen ? 'var(--accent-soft)' : 'transparent',
                  color: diffOpen ? 'var(--accent)' : 'var(--text-primary)',
                }}
                title="打开 Git Diff 审查窗口 (Ctrl+D)"
              >
                <FileDiff size={14} strokeWidth={1.8} style={{ color: diffOpen ? 'var(--accent)' : 'var(--text-secondary)' }} />
                <span>Diff</span>
                {diffFiles.length > 0 && (
                  diffTotals.add > 0 || diffTotals.del > 0 ? (
                    <span className="font-mono text-[11px] font-medium inline-flex items-center gap-1 ml-0.5">
                      {diffTotals.add > 0 && <span style={{ color: 'var(--status-ok)' }}>+{diffTotals.add}</span>}
                      {diffTotals.del > 0 && <span style={{ color: 'var(--status-err)' }}>-{diffTotals.del}</span>}
                    </span>
                  ) : (
                    <span className="font-mono text-[11px] font-medium" style={{ color: 'var(--text-muted)' }}>
                      {diffFiles.length}
                    </span>
                  )
                )}
              </button>
            )}

            {!newTaskOpen && activeWorktree && (
              <OpenInEditorButton
                editors={editorOptions}
                defaultEditorId={effectiveEditorId}
                targetPath={activeWorktree.path}
                onOpen={(id) =>
                  openInEditor(id, {
                    worktreeId: activeWorktree.id,
                    label: activeWorktree.isLead ? activeRepo?.name : activeWorktree.name,
                    remember: true,
                  })
                }
                onManage={() => openSettings('editors')}
              />
            )}
            </div>

            <div className="flex items-center gap-0.5">
            <button
              type="button"
              onClick={() => setShowPalette(true)}
              className="cove-btn-ghost h-7 w-7 rounded-md inline-flex items-center justify-center cursor-pointer"
              style={{ color: 'var(--text-secondary)' }}
              title="快速命令面板 (Ctrl+K)"
              aria-label="快速命令面板 (Ctrl+K)"
            >
              <Search size={15} strokeWidth={1.8} />
            </button>

            <NotificationBell
              notifications={notifications}
              notifyWorkerDone={notifyWorkerDone}
              leadDisplayName={leadDisplayName}
              leadAvatar={leadAvatar}
              workerAvatar={workerAvatar}
              onJump={handleJumpToNotification}
              onQuickAction={handleNotificationQuickAction}
              onMarkRead={handleMarkNotificationRead}
              onMarkAllRead={handleMarkAllNotificationsRead}
            />

            {!sidebarOpen && (
              <button
                type="button"
                onClick={() => openSettings()}
                className="cove-btn-ghost h-7 w-7 rounded-md inline-flex items-center justify-center cursor-pointer"
                style={{ color: 'var(--text-secondary)' }}
                title="设置（外观 / 字体 / CLI / 通知）"
                aria-label="设置"
              >
                <Settings size={14.5} strokeWidth={1.8} />
              </button>
            )}
            </div>
          </div>
  );

  return (
    <div className="h-full flex flex-col overflow-hidden" style={{ background: 'var(--bg-canvas)' }}>
      {isDesktopApp && (
        <div data-mullion-drag className="cove-window-drag-region h-[52px] shrink-0 flex select-none border-b" style={{ borderColor: 'var(--border-subtle)' }}>
          <div
            data-mullion-no-drag
            className="cove-window-no-drag flex shrink-0 items-center px-2"
            style={{
              width: `${sidebarOpen ? sidebarWidth : 40}px`,
              background: sidebarOpen ? 'var(--bg-sidebar)' : 'var(--bg-canvas)',
            }}
          >
            <button
              type="button"
              onClick={() => setSidebarOpen((open) => !open)}
              className="cove-btn-ghost w-10 h-full rounded-md inline-flex items-center justify-center cursor-pointer shrink-0"
              style={{ color: 'var(--text-muted)' }}
              title={sidebarOpen ? '折叠侧边栏 (Ctrl+B)' : '展开侧边栏 (Ctrl+B)'}
              aria-label={sidebarOpen ? '折叠侧边栏' : '展开侧边栏'}
            >
              {sidebarOpen ? <PanelLeftClose size={15} strokeWidth={1.8} /> : <PanelLeftOpen size={15} strokeWidth={1.8} />}
            </button>
            {sidebarOpen && (
              <div className="flex items-center gap-1.5 ml-1 pointer-events-none" style={{ color: 'var(--text-secondary)' }}>
                <img src="/icon-32.png" alt="" className="w-5 h-5 object-contain" aria-hidden="true" />
                <span className="text-[12px] font-semibold">Forktail</span>
                <span className="text-[11px]">0.9</span>
              </div>
            )}
          </div>
          <div className="flex flex-1 min-w-0 items-stretch justify-between" style={{ background: 'var(--bg-header-glass)' }}>
            {!sidebarOpen && (
              <div className="flex items-center gap-1.5 px-3 pointer-events-none" style={{ color: 'var(--text-secondary)' }}>
                <img src="/icon-32.png" alt="" className="w-5 h-5 object-contain" aria-hidden="true" />
                <span className="text-[12px] font-semibold">Forktail</span>
                <span className="text-[11px]">0.9</span>
              </div>
            )}
            <div className="flex items-center min-w-0 px-5">
              {workspaceLocation}
            </div>
            <div className="flex items-center ml-auto">
              {headerControls}
            </div>
            <div className="flex items-stretch">
            <button
              type="button"
              data-mullion-no-drag
              onClick={() => window.mullion?.window.minimise()}
              className="cove-window-no-drag w-[46px] h-full inline-flex items-center justify-center transition-colors hover:bg-[var(--bg-hover)]"
              style={{ color: 'var(--text-secondary)' }}
              title="最小化"
              aria-label="最小化窗口"
            >
              <Minus size={14} strokeWidth={1.8} />
            </button>
            <button
              type="button"
              data-mullion-no-drag
              onClick={() => window.mullion?.window.toggleMaximise()}
              className="cove-window-no-drag w-[46px] h-full inline-flex items-center justify-center transition-colors hover:bg-[var(--bg-hover)]"
              style={{ color: 'var(--text-secondary)' }}
              title="最大化 / 还原"
              aria-label="最大化或还原窗口"
            >
              <Square size={12} strokeWidth={1.7} />
            </button>
            <button
              type="button"
              data-mullion-no-drag
              onClick={() => window.mullion?.window.close()}
              className="cove-window-no-drag w-[46px] h-full inline-flex items-center justify-center transition-colors hover:bg-[#C42B1C] hover:text-white"
              style={{ color: 'var(--text-secondary)' }}
              title="关闭"
              aria-label="关闭窗口"
            >
              <X size={14} strokeWidth={1.8} />
            </button>
            </div>
          </div>
        </div>
      )}
      <div className="flex flex-1 min-h-0 overflow-hidden">
      {/* Full-Height Sidebar + Draggable Hairline Resizer */}
      {sidebarOpen && (
        <>
          <Sidebar
            width={sidebarWidth}
            desktopHeader={isDesktopApp}
            repos={repos}
            worktrees={worktrees}
            sessions={sessions}
            adapters={adapters}
            notifications={notifications}
            activeWorktreeId={activeWorktreeId}
            activeSessionId={activeSessionId}
            isNewTaskActive={newTaskOpen || !activeWorktree}
            changeCounts={changeCounts}
            leadDisplayName={leadDisplayName}
            onCollapseSidebar={() => setSidebarOpen(false)}
            onOpenNewTask={openNewTaskHome}
            onSelectWorktree={(id) => {
              navigationIntentRef.current += 1;
              setActiveWorktreeId(id);
              setNewTaskOpen(false);
            }}
            onSelectSession={(wtId, sessId) => {
              navigationIntentRef.current += 1;
              setActiveWorktreeId(wtId);
              setActiveSessionId(sessId);
              setNewTaskOpen(false);
            }}
            onSelectLead={handleSelectLead}
            onOpenAddRepo={() => setShowAddRepo(true)}
            onOpenCleanupRepo={(repo) => setCleanupRepo(repo)}
            onOpenSettings={() => openSettings()}
            onDeleteRepo={handleDeleteRepo}
            onDeleteWorktree={handleDeleteWorktree}
            onDeleteSession={handleDeleteSession}
          />
          <div
            onMouseDown={() => setResizingSidebar(true)}
            onDoubleClick={() => setSidebarWidth(272)}
            className={`cove-sidebar-resizer ${resizingSidebar ? 'is-dragging' : ''}`}
            title="拖拽调节侧边栏宽度，双击恢复默认"
          />
        </>
      )}

      {/* Main Workspace Column */}
      <div className="flex-1 min-w-0 h-full flex flex-col relative" style={{ background: 'var(--bg-canvas)' }}>
        {/* Minimal workspace header */}
        {!isDesktopApp && <header
          className="h-[52px] px-6 flex items-center justify-between gap-3 shrink-0 border-b select-none z-10"
          style={{ background: 'var(--bg-header-glass)', borderColor: 'var(--border-subtle)' }}
        >
          <div className="flex items-center gap-2 min-w-0">
            {!sidebarOpen && !isDesktopApp && (
              <>
                <button
                  type="button"
                  onClick={() => setSidebarOpen(true)}
                  className="cove-btn-ghost w-7 h-7 rounded-md inline-flex items-center justify-center cursor-pointer shrink-0"
                  style={{ color: 'var(--text-secondary)' }}
                  title="展开侧边栏 (Ctrl+B)"
                >
                  <PanelLeftOpen size={15} strokeWidth={1.8} />
                </button>
                <span className="h-3.5 w-px mx-0.5 shrink-0" style={{ background: 'var(--border)' }} />
              </>
            )}

            {workspaceLocation}
          </div>

          {headerControls}
        </header>}

        {/* Focused Center Workspace */}
        <main className="flex-1 min-w-0 min-h-0 flex flex-col">
          {newTaskOpen || !activeWorktree ? (
            <NewTaskHome
              repos={repos}
              initialRepoId={newTaskRepoId || activeRepo?.id || repos[0]?.id || null}
              adapters={adapters}
              defaultAdapterId={pickDefaultAdapter()?.id || 'claude'}
              defaultPermissionMode={configRes?.config.defaultPermissionMode || 'default'}
              leadPermissions={leadPermissions}
              leadDisplayName={leadDisplayName}
              onAddRepo={() => setShowAddRepo(true)}
              onLaunch={handleLaunchNewTask}
              onRefreshAdapterModels={handleRefreshAdapterModels}
              onNotify={showToast}
              onOpenFile={(repoId, relPath) => {
                setPreviewFileRepoId(repoId);
                setPreviewFileWorktreeId(null);
                setPreviewFilePath(relPath);
              }}
            />
          ) : (
            <>
              {/* Minimal Session Tabs (only shown on non-lead worktrees with >1 session) */}
              {!activeWorktree.isLead && worktreeSessions.length > 1 && (
                <div
                  className="h-9 px-4 flex items-center gap-1.5 border-b shrink-0 overflow-x-auto select-none"
                  style={{ background: 'var(--bg-surface)', borderColor: 'var(--border)' }}
                >
                  {worktreeSessions.map((sess) => {
                    const isPrimary = sess.id === activeSessionId;
                    return (
                      <div
                        key={sess.id}
                        onClick={() => {
                          navigationIntentRef.current += 1;
                          setActiveSessionId(sess.id);
                        }}
                        className={`cove-row group flex items-center gap-1.5 px-2.5 py-1 rounded-md text-[12px] cursor-pointer shrink-0 ${
                          isPrimary ? 'is-active' : ''
                        }`}
                        style={{
                          color: isPrimary ? 'var(--text-primary)' : 'var(--text-secondary)',
                        }}
                      >
                        <span
                          className={`w-[7px] h-[7px] rounded-full shrink-0 ${
                            sess.status === 'running' ? 'cove-pulse-ring' : ''
                          }`}
                          style={{
                            background:
                              sess.status === 'running'
                                ? 'var(--status-ok-dot)'
                                : sess.status === 'waiting'
                                  ? 'var(--status-warn-dot)'
                                  : 'var(--text-faint)',
                            color:
                              sess.status === 'running'
                                ? 'var(--status-ok-dot)'
                                : 'var(--status-warn-dot)',
                          }}
                        />
                        <span className="font-medium max-w-[130px] truncate">{sess.title}</span>
                        {sess.model && (
                          <span
                            className="text-[10.5px] font-mono px-1 rounded hidden md:inline"
                            style={{ background: 'var(--bg-hover)', color: 'var(--text-muted)' }}
                          >
                            {sess.model}
                          </span>
                        )}
                        <button
                          type="button"
                          onClick={(e) => {
                            e.stopPropagation();
                            handleDeleteSession(sess.id);
                          }}
                          className="p-0.5 rounded opacity-55 hover:opacity-100 hover:bg-[var(--bg-hover)] cursor-pointer"
                          title="关闭此会话"
                        >
                          <X size={12} />
                        </button>
                      </div>
                    );
                  })}
                </div>
              )}

              {/* Workspace Canvas */}
              {worktreeSessions.length === 0 || !activeSession ? (
                <div className="flex-1 flex flex-col items-center justify-center p-8 text-center">
                  <div
                    className="w-12 h-12 rounded-2xl flex items-center justify-center mb-3.5"
                    style={{ background: 'var(--bg-surface)', boxShadow: 'var(--shadow-card)', color: 'var(--text-primary)' }}
                  >
                    <Bot size={22} strokeWidth={1.7} />
                  </div>
                  <div className="text-[15.5px] font-semibold tracking-tight mb-1">{activeWorktree.name} 已就绪</div>
                  <div className="text-[12.5px] font-mono mb-5" style={{ color: 'var(--text-muted)' }}>
                    {activeWorktree.path}
                  </div>
                  <button
                    type="button"
                    onClick={handleStartDefaultSession}
                    className="inline-flex items-center gap-1.5 h-9 px-4 rounded-[9px] text-[13px] font-medium cursor-pointer hover:opacity-90 transition-opacity"
                    style={{ background: 'var(--ink-bg)', color: 'var(--ink-fg)' }}
                  >
                    <Bot size={15} />
                    <span>开始对话</span>
                  </button>
                </div>
              ) : (
                <>
                  {/* Focused Chat View */}
                  <div className="relative flex-1 min-h-0 flex">
                    <ChatPane
                      timelineStyle={configRes?.config.timelineStyle}
                      session={activeSession}
                      adapter={activeAdapter}
                      messages={messagesBySession[activeSession.id] || []}
                      diffFiles={diffFiles}
                      branchDiffFiles={branchDiffFiles}
                      worktreePath={activeWorktree?.path}
                      streamingMessageId={streamingMsgBySession[activeSession.id] || null}
                      liveProgress={liveProgressBySession[activeSession.id] || null}
                      leadDisplayName={leadDisplayName}
                      leadAvatar={leadAvatar}
                      userAvatar={userAvatar}
                      workerAvatar={workerAvatar}
                      onActionClick={handleActionClick}
                      onRecallMessage={handleRecallMessage}
                      recallingMessageId={recallingMsgId}
                      onOpenFile={(relPath, sourceWtId) => {
                        setPreviewFileRepoId(null);
                        setPreviewFileWorktreeId(sourceWtId || null);
                        setPreviewFilePath(relPath);
                      }}
                      onOpenDiff={openDiffModal}
                      onRestoreFile={activeWorktreeId && !worktreeBusy
                        ? (path) => confirmRestoreWorktreeFile(activeWorktreeId, path)
                        : undefined}
                      onRestoreFiles={activeWorktreeId && !worktreeBusy
                        ? (paths) => confirmRestoreWorktreeFiles(activeWorktreeId, paths)
                        : undefined}
                      onScrolledUpChange={setChatScrolledUp}
                      scrollToBottomSignal={scrollToBottomSignal}
                    />
                    {chatScrolledUp && (
                      <button
                        type="button"
                        onClick={() => setScrollToBottomSignal((n) => n + 1)}
                        className="absolute left-1/2 bottom-3 z-30 w-8 h-8 -translate-x-1/2 rounded-full inline-flex items-center justify-center cursor-pointer transition-colors hover:bg-[var(--bg-hover)]"
                        style={{
                          background: 'var(--bg-elevated)',
                          color: 'var(--text-secondary)',
                          boxShadow: 'var(--shadow-card)',
                        }}
                        title="回到底部"
                        aria-label="回到底部"
                      >
                        <ArrowDown size={14} />
                      </button>
                    )}
                  </div>

                  <div className="marc-chat-gutter pt-2 pb-4 shrink-0" style={{ background: 'var(--bg-canvas)' }}>
                    {runningWorkers.length > 0 && (
                      <div className="marc-chat-column mb-2 flex flex-wrap items-center gap-1.5">
                        {runningWorkers.map((w) => (
                          <button
                            key={w.session.id}
                            type="button"
                            onClick={() => handleJumpToWorker(w)}
                            className="h-7 px-2.5 rounded-full inline-flex items-center gap-1.5 text-[12px] font-medium cursor-pointer transition-all hover:opacity-90"
                            style={{
                              background: 'var(--bg-elevated)',
                              color: 'var(--text-primary)',
                              boxShadow: 'var(--shadow-card)',
                            }}
                            title={`点击快捷进入子 Worker「${w.session.title || w.worktree.name}」(${w.branch})`}
                          >
                            <span
                              className={`w-1.5 h-1.5 rounded-full shrink-0 ${
                                w.status === 'running' || w.status === 'starting' ? 'cove-pulse-ring' : ''
                              }`}
                              style={{
                                background:
                                  w.status === 'waiting' ? 'var(--status-warn-dot)' : 'var(--status-ok-dot)',
                                color:
                                  w.status === 'waiting' ? 'var(--status-warn-dot)' : 'var(--status-ok-dot)',
                              }}
                            />
                            <span className="max-w-[150px] truncate">{w.session.title || w.worktree.name}</span>
                            {w.status === 'waiting' && (
                              <span className="text-[11px]" style={{ color: 'var(--text-muted)' }}>等待输入</span>
                            )}
                            <ArrowUpRight size={11.5} className="shrink-0" style={{ color: 'var(--text-muted)' }} />
                          </button>
                        ))}
                      </div>
                    )}

                    {activeTodos.some((item) => item.status !== 'completed') && (
                      <TaskChecklist key={activeSession.id} todos={activeTodos} />
                    )}

                    <ChatComposer
                      session={activeSession}
                      worktreeId={activeWorktreeId}
                      repoId={activeRepo?.id ?? null}
                      adapters={adapters}
                      activeAdapter={activeAdapter}
                      leadDisplayName={leadDisplayName}
                      messages={messagesBySession[activeSession.id] || []}
                      prompt={prompt}
                      onPromptChange={setPrompt}
                      attachments={attachmentsBySession[activeSession.id] || []}
                      uploading={uploading}
                      onUploadFiles={handleUploadFiles}
                      onAddFileRef={handleAddFileRef}
                      onRemoveAttachment={(attId) => handleRemoveAttachment(activeSession.id, attId)}
                      onPermissionChange={(pm) => handlePermissionChange(activeSession.id, pm)}
                      onEffortChange={(ef) => handleEffortChange(activeSession.id, ef)}
                      onModelChange={(m) => handleModelChange(activeSession.id, m)}
                      onAdapterChange={(adId) => handleAdapterChange(activeSession.id, adId)}
                      onRefreshModels={
                        activeAdapter ? () => handleRefreshAdapterModels(activeAdapter.id) : undefined
                      }
                      onContextWindowChange={(cw) => handleContextWindowChange(activeSession.id, cw)}
                      onCompactContext={() => handleCompactSession(activeSession.id)}
                      compacting={compactingSessionId === activeSession.id}
                      onOpenLeadMemory={
                        activeSession.role === 'lead' && activeRepo
                          ? () => setLeadMemoryRepoId(activeRepo.id)
                          : undefined
                      }
                      onOpenFile={(relPath) => {
                        setPreviewFileRepoId(null);
                        setPreviewFileWorktreeId(null);
                        setPreviewFilePath(relPath);
                      }}
                      onNotify={showToast}
                      sending={sending}
                      isRunning={!!activeRunning}
                      onSend={handleSendPrompt}
                      onStop={() => {
                        if (activeSession) handleStopSession(activeSession.id);
                      }}
                      textareaRef={textareaRef}
                    />
                  </div>
                </>
              )}
            </>
          )}
        </main>

        {/* Non-blocking Top-Center Frosted Toast Pill (Never overlaps Composer or Sidebar) */}
        {toast && (() => {
          const isErr = /失败|错误|无法|异常|不存在/.test(toast.message);
          const isWarn = !isErr && /取消|提醒|注意|非 Git|未配置/.test(toast.message);
          const dotColor = isErr
            ? 'var(--status-err)'
            : isWarn
              ? 'var(--status-warn-dot)'
              : 'var(--status-ok-dot)';
          return (
            <div
              role="status"
              aria-live="polite"
              className="cove-pop absolute top-[56px] left-1/2 -translate-x-1/2 z-40 pl-3 pr-2 py-1.5 rounded-full text-[12px] font-medium flex items-center gap-2.5 max-w-[min(460px,calc(100%-32px))] backdrop-blur-md"
              style={{
                background: 'var(--bg-elevated)',
                boxShadow: 'var(--shadow-popover)',
                color: 'var(--text-primary)',
              }}
            >
              <span
                className="w-[7px] h-[7px] rounded-full shrink-0"
                style={{ background: dotColor }}
              />
              <span className="truncate">{toast.message}</span>
              {toast.actionLabel && toast.onAction && (
                <button
                  type="button"
                  onClick={() => {
                    const fn = toast.onAction;
                    setToast(null);
                    fn?.();
                  }}
                  className="px-2 py-0.5 rounded-full text-[11.5px] font-medium cursor-pointer shrink-0 transition-opacity hover:opacity-85"
                  style={{ background: 'var(--accent-soft)', color: 'var(--accent)' }}
                >
                  {toast.actionLabel}
                </button>
              )}
              <button
                type="button"
                onClick={() => setToast(null)}
                className="w-5 h-5 rounded-full inline-flex items-center justify-center cursor-pointer shrink-0 hover:bg-[var(--bg-hover)]"
                style={{ color: 'var(--text-muted)' }}
                title="关闭提示"
              >
                <X size={11.5} />
              </button>
            </div>
          );
        })()}
      </div>

      </div>

      {/* Spacious IDE-Style Git Diff Review Modal */}
      {diffOpen && (
        <DiffModal
          key={activeWorktreeId + ':' + (diffInitialScope || 'auto') + ':' + (diffInitialFile || '')}
          worktreeId={activeWorktreeId}
          branch={activeWorktree?.branch}
          baseBranch={activeRepo?.defaultBranch}
          isLead={activeWorktree?.isLead}
          repoName={activeRepo?.name}
          files={diffFiles}
          initialFile={diffInitialFile}
          initialScope={diffInitialScope ?? (!diffFiles.length && branchDiffFiles.length ? 'branch' : 'working')}
          loading={diffLoading}
          onRefresh={() => refreshDiff(activeWorktreeId)}
          onOpenRawFile={(relPath) => {
            setPreviewFileRepoId(null);
            setPreviewFileWorktreeId(null);
            setPreviewFilePath(relPath);
          }}
          onRestoreFile={activeWorktreeId && !worktreeBusy
            ? (path) => confirmRestoreWorktreeFile(activeWorktreeId, path)
            : undefined}
          onMergeBranch={(targetBranch, sourceBranch) =>
            activeWorktreeId && confirmMergeWorktree(activeWorktreeId, targetBranch, sourceBranch)
          }
          onRunChecks={runChecksForActiveWorktree}
          onClose={() => setDiffOpen(false)}
        />
      )}

      {/* Spacious Centered File Preview Modal */}
      <FilePreviewDrawer
        worktreeId={previewFileRepoId ? null : activeWorktreeId}
        preferWorktreeId={previewFileWorktreeId}
        repoId={previewFileRepoId ?? activeRepo?.id ?? null}
        isLead={previewFileRepoId ? true : activeWorktree?.isLead}
        filePath={previewFilePath}
        onClose={() => {
          setPreviewFilePath(null);
          setPreviewFileRepoId(null);
          setPreviewFileWorktreeId(null);
        }}
      />

      {/* Modals */}
      {configRes && !configRes.config.onboardingCompleted && (
        <FirstRunModal
          initialDataDir={configRes.dataDir}
          onCompleted={async (newDir) => {
            setMessagesBySession({});
            await loadAll();
            showToast(`Forktail 数据目录已就绪：${newDir}`);
          }}
        />
      )}

      {leadMemoryRepoId && (() => {
        const memRepo = repos.find((r) => r.id === leadMemoryRepoId);
        if (!memRepo) return null;
        return (
          <LeadMemoryModal
            repoId={memRepo.id}
            repoName={memRepo.name}
            onNotify={showToast}
            onClose={() => setLeadMemoryRepoId(null)}
          />
        );
      })()}

      {showSettings && configRes && (
        <SettingsModal
          configRes={configRes}
          adapters={adapters}
          editors={editorOptions}
          onRefreshEditors={refreshEditors}
          initialSection={settingsInitialSection}
          onSaveConfig={saveConfig}
          onRelocateDataDir={handleRelocateDataDir}
          onReloadConfig={async () => {
            const cfg = await api.getConfig();
            setConfigRes(cfg);
          }}
          onSaveAdapter={async (ad: AdapterConfig) => {
            const list = await api.saveAdapter(ad);
            setAdapters(list);
          }}
          onCreateAdapter={async (ad: AdapterConfig) => {
            const list = await api.createAdapter(ad);
            setAdapters(list);
          }}
          onDeleteAdapter={async (id: string) => {
            const list = await api.deleteAdapter(id);
            setAdapters(list);
          }}
          onRefreshAdapterModels={handleRefreshAdapterModels}
          onUploadAvatar={async (role, file) => {
            const res = await api.uploadAvatar(role, file);
            setConfigRes((prev) => (prev ? { ...prev, config: res.config } : prev));
            return res.url;
          }}
          onClose={() => setShowSettings(false)}
        />
      )}

      {showPalette && (
        <CommandPalette
          repos={repos}
          worktrees={worktrees}
          theme={theme}
          diffOpen={diffOpen}
          leadDisplayName={leadDisplayName}
          editorOptions={editorOptions}
          activeWorktreePath={activeWorktree?.path}
          onOpenNewTask={() => openNewTaskHome()}
          onSelectWorktree={(id) => {
            navigationIntentRef.current += 1;
            setActiveWorktreeId(id);
            setNewTaskOpen(false);
          }}
          onSelectLead={handleSelectLead}
          onToggleDiff={toggleDiffModal}
          onToggleTheme={toggleTheme}
          onOpenSettings={() => openSettings()}
          onOpenInEditor={(id) =>
            activeWorktree
              ? openInEditor(id, {
                  worktreeId: activeWorktree.id,
                  label: activeWorktree.isLead ? activeRepo?.name : activeWorktree.name,
                  remember: true,
                })
              : undefined
          }
          onManageEditors={() => openSettings('editors')}
          onClose={() => setShowPalette(false)}
        />
      )}

      {showAddRepo && <AddRepoModal onAdd={handleAddRepo} onClose={() => setShowAddRepo(false)} />}

      {cleanupRepo && (
        <WorkspaceCleanupModal
          repo={cleanupRepo}
          onCleaned={(deletedIds) => {
            if (deletedIds.length > 0) {
              const delSet = new Set(deletedIds);
              setWorktrees((prev) => prev.filter((w) => !delSet.has(w.id)));
              setSessions((prev) => prev.filter((s) => !delSet.has(s.worktreeId)));
              if (activeWorktreeId && delSet.has(activeWorktreeId)) {
                navigationIntentRef.current += 1;
                setActiveWorktreeId(null);
                setNewTaskOpen(true);
              }
              showToast(`已清理 ${deletedIds.length} 个工作区并整理 Git 索引`);
            } else {
              showToast(`已执行 git worktree prune 整理 ${cleanupRepo.name} 索引`);
            }
          }}
          onClose={() => setCleanupRepo(null)}
        />
      )}

      <ConfirmModal dialog={confirmDialog} onClose={() => setConfirmDialog(null)} />
    </div>
  );
};

export default App;
