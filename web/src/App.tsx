import React, { useCallback, useEffect, useMemo, useRef, useState } from 'react';
import {
  Bot,
  Columns2,
  Command,
  FileDiff,
  FolderGit2,
  GitBranch,
  Moon,
  PanelLeftClose,
  PanelLeftOpen,
  Plus,
  Settings,
  Sun,
  X,
} from 'lucide-react';
import { api, bootstrapAuth, wsURL } from './api';
import type {
  AdapterConfig,
  AdapterStatus,
  AttachmentItem,
  ChatMessage,
  ConfigResponse,
  CoveConfig,
  EffortLevel,
  FileChange,
  MessageAction,
  PermissionMode,
  Repo,
  ServerEvent,
  Session,
  ThemeMode,
  TodoItem,
  ViewMode,
  Worktree,
} from './types';
import { Sidebar } from './components/Sidebar';
import { ChatPane } from './components/ChatPane';
import { ChatComposer } from './components/ChatComposer';
import { TaskChecklist } from './components/TaskChecklist';
import { TerminalPane } from './components/TerminalPane';
import { DiffDrawer } from './components/DiffDrawer';
import { NewAgentModal } from './components/NewAgentModal';
import { SettingsModal } from './components/SettingsModal';
import { CommandPalette } from './components/CommandPalette';
import { AddRepoModal, NewWorktreeModal } from './components/RepoModals';

export const App: React.FC = () => {
  const [booting, setBooting] = useState(true);
  const [authError, setAuthError] = useState<string | null>(null);
  const [tokenInput, setTokenInput] = useState('');

  const [configRes, setConfigRes] = useState<ConfigResponse | null>(null);
  const [adapters, setAdapters] = useState<AdapterStatus[]>([]);
  const [repos, setRepos] = useState<Repo[]>([]);
  const [worktrees, setWorktrees] = useState<Worktree[]>([]);
  const [sessions, setSessions] = useState<Session[]>([]);
  const [messagesBySession, setMessagesBySession] = useState<Record<string, ChatMessage[]>>({});

  // UI state
  const [sidebarOpen, setSidebarOpen] = useState(true);
  const [diffOpen, setDiffOpen] = useState(false);
  const [splitMode, setSplitMode] = useState(false);
  const [broadcastSplit, setBroadcastSplit] = useState(true);
  const [selectedRepoFilter, setSelectedRepoFilter] = useState<string | 'all'>('all');
  const [activeWorktreeId, setActiveWorktreeId] = useState<string | null>(null);
  const [activeSessionId, setActiveSessionId] = useState<string | null>(null);
  const [secondarySessionId, setSecondarySessionId] = useState<string | null>(null);

  // Diff state
  const [diffFiles, setDiffFiles] = useState<FileChange[]>([]);
  const [diffLoading, setDiffLoading] = useState(false);
  const [changeCounts, setChangeCounts] = useState<Record<string, number>>({});

  // Modals
  const [showNewAgent, setShowNewAgent] = useState(false);
  const [showSettings, setShowSettings] = useState(false);
  const [showPalette, setShowPalette] = useState(false);
  const [showAddRepo, setShowAddRepo] = useState(false);
  const [newWorktreeRepo, setNewWorktreeRepo] = useState<Repo | null>(null);

  // Composer
  const [prompt, setPrompt] = useState('');
  const [sending, setSending] = useState(false);
  const [uploading, setUploading] = useState(false);
  const [attachmentsBySession, setAttachmentsBySession] = useState<Record<string, AttachmentItem[]>>({});
  const [toast, setToast] = useState<string | null>(null);

  const textareaRef = useRef<HTMLTextAreaElement>(null);

  const theme: ThemeMode = configRes?.config.theme ?? 'light';
  const viewMode: ViewMode = configRes?.config.defaultViewMode ?? 'chat';

  const showToast = useCallback((msg: string) => {
    setToast(msg);
    setTimeout(() => setToast((cur) => (cur === msg ? null : cur)), 3200);
  }, []);

  // Apply light/dark class on <html>
  useEffect(() => {
    const root = document.documentElement;
    if (theme === 'dark') {
      root.classList.add('dark');
    } else {
      root.classList.remove('dark');
    }
  }, [theme]);

  const loadAll = useCallback(async () => {
    const [cfg, adList, repoList, wtList, sessList] = await Promise.all([
      api.getConfig(),
      api.listAdapters(),
      api.listRepos(),
      api.listWorktrees(),
      api.listSessions(),
    ]);
    const safeAdapters = Array.isArray(adList) ? adList : [];
    const safeRepos = Array.isArray(repoList) ? repoList : [];
    const safeWts = Array.isArray(wtList) ? wtList : [];
    const safeSessions = Array.isArray(sessList) ? sessList : [];
    setConfigRes(cfg);
    setAdapters(safeAdapters);
    setRepos(safeRepos);
    setWorktrees(safeWts);
    setSessions(safeSessions);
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
          setAuthError('需要本地会话令牌以访问 Cove（请通过 cove.exe 自动打开的链接访问）');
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
          setAuthError(err.message || '无法连接 Cove 本地服务');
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
        case 'chat.message':
          setMessagesBySession((prev) => {
            const list = prev[p.sessionId] || [];
            if (list.some((m) => m.id === p.id)) return prev;
            return { ...prev, [p.sessionId]: [...list, p] };
          });
          break;
        case 'chat.delta':
          setMessagesBySession((prev) => {
            const list = prev[p.sessionId];
            if (!list) return prev;
            return {
              ...prev,
              [p.sessionId]: list.map((m) =>
                m.id === p.messageId ? { ...m, content: m.content + (p.delta || '') } : m,
              ),
            };
          });
          break;
        case 'chat.step':
          setMessagesBySession((prev) => {
            const list = prev[p.sessionId];
            if (!list) return prev;
            const stepsJson = JSON.stringify(p.steps || []);
            return {
              ...prev,
              [p.sessionId]: list.map((m) => (m.id === p.messageId ? { ...m, stepsJson } : m)),
            };
          });
          break;
        case 'chat.done':
        case 'chat.error':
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
        case 'adapters.updated':
          if (Array.isArray(p)) setAdapters(p);
          break;
        case 'config.updated':
          if (p) setConfigRes((prev) => (prev ? { ...prev, config: p } : prev));
          break;
        case 'repo.created':
          setRepos((prev) => (prev.some((r) => r.id === p.id) ? prev : [...prev, p]));
          break;
        case 'repo.deleted':
          setRepos((prev) => prev.filter((r) => r.id !== p.id));
          setWorktrees((prev) => prev.filter((w) => w.repoId !== p.id));
          break;
        case 'worktree.created':
          setWorktrees((prev) => (prev.some((w) => w.id === p.id) ? prev : [...prev, p]));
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

  const activeWorktree = useMemo(
    () => worktrees.find((w) => w.id === activeWorktreeId) ?? null,
    [worktrees, activeWorktreeId],
  );
  const activeRepo = useMemo(
    () => (activeWorktree ? repos.find((r) => r.id === activeWorktree.repoId) ?? null : null),
    [repos, activeWorktree],
  );

  const worktreeSessions = useMemo(
    () => (activeWorktreeId ? sessions.filter((s) => s.worktreeId === activeWorktreeId) : []),
    [sessions, activeWorktreeId],
  );

  // Keep activeSessionId and secondarySessionId synchronized with current worktree
  useEffect(() => {
    if (worktreeSessions.length === 0) {
      setActiveSessionId(null);
      setSecondarySessionId(null);
      return;
    }
    setActiveSessionId((prev) => {
      if (prev && worktreeSessions.some((s) => s.id === prev)) return prev;
      return worktreeSessions[0].id;
    });
  }, [worktreeSessions]);

  useEffect(() => {
    if (!splitMode) return;
    if (worktreeSessions.length < 2) {
      setSecondarySessionId(null);
      return;
    }
    setSecondarySessionId((prev) => {
      if (prev && prev !== activeSessionId && worktreeSessions.some((s) => s.id === prev)) {
        return prev;
      }
      const other = worktreeSessions.find((s) => s.id !== activeSessionId);
      return other ? other.id : null;
    });
  }, [splitMode, worktreeSessions, activeSessionId]);

  const activeSession = useMemo(
    () => worktreeSessions.find((s) => s.id === activeSessionId) ?? null,
    [worktreeSessions, activeSessionId],
  );
  const secondarySession = useMemo(
    () => worktreeSessions.find((s) => s.id === secondarySessionId) ?? null,
    [worktreeSessions, secondarySessionId],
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

  // Load persisted messages when switching to a session
  const ensureMessagesLoaded = useCallback(async (sessionId: string) => {
    try {
      const msgs = await api.listMessages(sessionId);
      setMessagesBySession((prev) => ({ ...prev, [sessionId]: msgs }));
    } catch {
      // ignore
    }
  }, []);

  useEffect(() => {
    if (activeSessionId) {
      ensureMessagesLoaded(activeSessionId);
    }
  }, [activeSessionId, ensureMessagesLoaded]);

  useEffect(() => {
    if (splitMode && secondarySessionId) {
      ensureMessagesLoaded(secondarySessionId);
    }
  }, [splitMode, secondarySessionId, ensureMessagesLoaded]);

  // Refresh git diff for active worktree
  const refreshDiff = useCallback(async (wtId?: string | null) => {
    const id = wtId ?? activeWorktreeId;
    if (!id) {
      setDiffFiles([]);
      return;
    }
    setDiffLoading(true);
    try {
      const files = await api.listChanges(id);
      setDiffFiles(files);
      setChangeCounts((prev) => ({ ...prev, [id]: files.length }));
    } catch {
      setDiffFiles([]);
    } finally {
      setDiffLoading(false);
    }
  }, [activeWorktreeId]);

  useEffect(() => {
    if (activeWorktreeId) {
      refreshDiff(activeWorktreeId);
    }
  }, [activeWorktreeId, refreshDiff]);

  // Periodically refresh active diff while drawer is open
  useEffect(() => {
    if (!diffOpen || !activeWorktreeId) return;
    const t = window.setInterval(() => refreshDiff(activeWorktreeId), 5000);
    return () => window.clearInterval(t);
  }, [diffOpen, activeWorktreeId, refreshDiff]);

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

  const toggleViewMode = useCallback(() => {
    if (!configRes) return;
    const nextMode: ViewMode = viewMode === 'chat' ? 'terminal' : 'chat';
    saveConfig({ ...configRes.config, defaultViewMode: nextMode })
      .then(() => showToast(nextMode === 'chat' ? '已切换到 Chat 视图' : '已切换到原始终端视图'))
      .catch((err) => showToast(err.message));
  }, [configRes, saveConfig, showToast, viewMode]);

  // Actions
  const handleAddRepo = async (rootPath: string, name?: string) => {
    const repo = await api.addRepo(rootPath, name);
    setRepos((prev) => (prev.some((r) => r.id === repo.id) ? prev : [...prev, repo]));
    showToast(`已添加项目 ${repo.name}`);
  };

  const handleDeleteRepo = async (repo: Repo) => {
    if (!window.confirm(`确定从 Cove 移除项目「${repo.name}」吗？（不会删除本地仓库文件）`)) return;
    try {
      await api.deleteRepo(repo.id);
      setRepos((prev) => prev.filter((r) => r.id !== repo.id));
      setWorktrees((prev) => prev.filter((w) => w.repoId !== repo.id));
      if (selectedRepoFilter === repo.id) setSelectedRepoFilter('all');
      showToast(`已移除项目 ${repo.name}`);
    } catch (err: any) {
      showToast(`移除失败: ${err.message}`);
    }
  };

  const handleCreateWorktree = async (payload: {
    repoId: string;
    name: string;
    branch?: string;
    baseBranch?: string;
  }) => {
    const wt = await api.createWorktree(payload);
    setWorktrees((prev) => (prev.some((w) => w.id === wt.id) ? prev : [...prev, wt]));
    setActiveWorktreeId(wt.id);
    showToast(`已创建 Worktree: ${wt.name}`);
  };

  const handleDeleteWorktree = async (wt: Worktree) => {
    if (!window.confirm(`确定终止所有会话并清理 Worktree「${wt.name}」吗？`)) return;
    try {
      await api.deleteWorktree(wt.id, false);
      setWorktrees((prev) => prev.filter((w) => w.id !== wt.id));
      setSessions((prev) => prev.filter((s) => s.worktreeId !== wt.id));
      if (activeWorktreeId === wt.id) {
        const rest = worktrees.filter((w) => w.id !== wt.id);
        setActiveWorktreeId(rest[0]?.id ?? null);
      }
      showToast(`已清理 Worktree: ${wt.name}`);
    } catch (err: any) {
      if (window.confirm(`清理遇到未提交变更：${err.message}\n\n是否强制删除（--force）？`)) {
        try {
          await api.deleteWorktree(wt.id, true);
          setWorktrees((prev) => prev.filter((w) => w.id !== wt.id));
          setSessions((prev) => prev.filter((s) => s.worktreeId !== wt.id));
          showToast(`已强制清理 Worktree: ${wt.name}`);
        } catch (err2: any) {
          showToast(`强制清理失败: ${err2.message}`);
        }
      }
    }
  };

  const handleStartAgent = async (ad: AdapterStatus) => {
    if (!activeWorktreeId) {
      showToast('请先在左侧选择或创建一个 Worktree');
      return;
    }
    try {
      const sess = await api.createSession({
        worktreeId: activeWorktreeId,
        adapterId: ad.id,
        mode: viewMode,
        model: ad.defaultModel || ad.models?.[0] || '',
      });
      setSessions((prev) => (prev.some((s) => s.id === sess.id) ? prev : [...prev, sess]));
      if (splitMode && activeSessionId && !secondarySessionId) {
        setSecondarySessionId(sess.id);
      } else {
        setActiveSessionId(sess.id);
      }
      setShowNewAgent(false);
    } catch (err: any) {
      showToast(`启动失败: ${err.message}`);
    }
  };

  const handleDeleteSession = async (sessionId: string) => {
    try {
      await api.deleteSession(sessionId);
      setSessions((prev) => prev.filter((s) => s.id !== sessionId));
      if (secondarySessionId === sessionId) setSecondarySessionId(null);
    } catch (err: any) {
      showToast(`关闭会话失败: ${err.message}`);
    }
  };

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

  const handleRemoveAttachment = (sessionId: string, attId: string) => {
    setAttachmentsBySession((prev) => ({
      ...prev,
      [sessionId]: (prev[sessionId] || []).filter((a) => a.id !== attId),
    }));
  };

  const handleActionClick = async (sess: Session, _msg: ChatMessage, action: MessageAction) => {
    if (action.kind === 'switch_terminal') {
      if (configRes) {
        await saveConfig({ ...configRes.config, defaultViewMode: 'terminal' });
        showToast('已切换到原始终端视图，可手动运行命令');
      }
      return;
    }

    if (action.kind === 'set_permission_and_reply') {
      const targetPerm: PermissionMode = action.permissionMode || 'bypassPermissions';
      const updated = await api.patchSession(sess.id, { permissionMode: targetPerm });
      setSessions((prev) => prev.map((s) => (s.id === sess.id ? updated : s)));
      const replyText = action.replyText || '请继续执行刚才的操作。';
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
      await api.sendMessage(sess.id, replyText, {
        model: sess.model,
        permissionMode: sess.permissionMode,
        effort: sess.effort,
      });
      setTimeout(() => refreshDiff(activeWorktreeId), 1200);
    }
  };

  const handleStopSession = async (sessionId: string) => {
    try {
      await api.stopSession(sessionId);
    } catch (err: any) {
      showToast(`停止失败: ${err.message}`);
    }
  };

  const handleSendPrompt = async () => {
    const text = prompt.trim();
    const pendingAttachments = activeSession ? attachmentsBySession[activeSession.id] || [] : [];
    if ((!text && pendingAttachments.length === 0) || sending || uploading) return;
    if (!activeSession) {
      showToast('请先新建一个 Agent 会话');
      return;
    }

    const targets: Session[] = [activeSession];
    if (splitMode && broadcastSplit && secondarySession && secondarySession.id !== activeSession.id) {
      targets.push(secondarySession);
    }

    setSending(true);
    setPrompt('');
    if (pendingAttachments.length > 0) {
      setAttachmentsBySession((prev) => ({ ...prev, [activeSession.id]: [] }));
    }
    try {
      await Promise.all(
        targets.map((s) =>
          api.sendMessage(s.id, text, {
            model: s.model,
            permissionMode: s.permissionMode,
            effort: s.effort,
            attachments: s.id === activeSession.id && pendingAttachments.length > 0 ? pendingAttachments : undefined,
          }),
        ),
      );
      setTimeout(() => refreshDiff(activeWorktreeId), 1200);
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

  // Global keyboard shortcuts: Ctrl+K, Ctrl+B, Ctrl+D, Ctrl+Tab
  useEffect(() => {
    const onKeyDown = (e: KeyboardEvent) => {
      if ((e.ctrlKey || e.metaKey) && e.key.toLowerCase() === 'k') {
        e.preventDefault();
        setShowPalette((v) => !v);
      } else if ((e.ctrlKey || e.metaKey) && e.key.toLowerCase() === 'b') {
        e.preventDefault();
        setSidebarOpen((v) => !v);
      } else if ((e.ctrlKey || e.metaKey) && e.key.toLowerCase() === 'd') {
        e.preventDefault();
        setDiffOpen((v) => !v);
      } else if (e.ctrlKey && e.key === 'Tab' && worktreeSessions.length > 1) {
        e.preventDefault();
        const curIdx = worktreeSessions.findIndex((s) => s.id === activeSessionId);
        const nextIdx = (curIdx + 1) % worktreeSessions.length;
        setActiveSessionId(worktreeSessions[nextIdx].id);
      }
    };
    window.addEventListener('keydown', onKeyDown);
    return () => window.removeEventListener('keydown', onKeyDown);
  }, [worktreeSessions, activeSessionId]);

  if (booting) {
    return (
      <div
        className="h-full w-full flex items-center justify-center p-6"
        style={{
          background: 'var(--bg-sidebar, #f1f3f7)',
          color: 'var(--text-primary, #141925)',
        }}
      >
        <div
          className="flex items-center gap-3 px-5 py-3.5 rounded-2xl border"
          style={{
            background: 'var(--bg-elevated, #ffffff)',
            borderColor: 'var(--border-strong, #cdd4e3)',
            boxShadow: '0 8px 24px rgba(15, 23, 42, 0.08)',
          }}
        >
          <span
            className="w-7 h-7 rounded-lg flex items-center justify-center text-white text-[13px] font-bold shrink-0"
            style={{ background: 'var(--accent, #2563eb)' }}
          >
            C
          </span>
          <div>
            <div className="text-[13.5px] font-semibold">正在启动 Cove 工作台...</div>
            <div className="text-[11.5px]" style={{ color: 'var(--text-muted, #64748b)' }}>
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
          background: 'var(--bg-sidebar, #f1f3f7)',
          color: 'var(--text-primary, #141925)',
        }}
      >
        <form
          onSubmit={handleManualTokenLogin}
          className="w-full max-w-md rounded-2xl border p-6 space-y-4"
          style={{
            background: 'var(--bg-elevated, #ffffff)',
            borderColor: 'var(--border-strong, #cdd4e3)',
            boxShadow: 'var(--shadow-modal, 0 20px 50px rgba(15, 23, 42, 0.14))',
          }}
        >
          <div className="flex items-center gap-2.5">
            <span
              className="w-7 h-7 rounded-lg flex items-center justify-center text-white text-[13px] font-bold shrink-0"
              style={{ background: 'var(--accent, #2563eb)' }}
            >
              C
            </span>
            <div className="text-[17px] font-bold">Cove 本地会话验证</div>
          </div>
          <div className="text-[12.5px]" style={{ color: 'var(--text-secondary, #4c566a)' }}>
            {authError}
          </div>
          <input
            type="password"
            value={tokenInput}
            onChange={(e) => setTokenInput(e.target.value)}
            placeholder="粘贴启动日志中的 authToken"
            className="w-full px-3 py-2 rounded-lg border text-[13px] font-mono outline-none"
            style={{
              background: 'var(--bg-canvas, #ffffff)',
              borderColor: 'var(--border-strong, #cdd4e3)',
              color: 'var(--text-primary, #141925)',
            }}
          />
          <button
            type="submit"
            className="w-full py-2 rounded-lg text-[13px] font-medium text-white cursor-pointer"
            style={{ background: 'var(--accent, #2563eb)' }}
          >
            验证并进入
          </button>
        </form>
      </div>
    );
  }

  const activeAdapter = activeSession ? adapterMap.get(activeSession.adapterId) : undefined;
  const secondaryAdapter = secondarySession ? adapterMap.get(secondarySession.adapterId) : undefined;
  const anyActiveRunning =
    activeSession?.status === 'running' ||
    activeSession?.status === 'starting' ||
    (splitMode && (secondarySession?.status === 'running' || secondarySession?.status === 'starting'));

  return (
    <div className="h-full flex flex-col overflow-hidden" style={{ background: 'var(--bg-canvas)' }}>
      {/* Ultra-clean Top Header (NO Chat/Terminal toggle here; it lives inside Settings & Ctrl+K) */}
      <header
        className="h-11 px-3 flex items-center justify-between gap-3 shrink-0 border-b select-none"
        style={{ background: 'var(--bg-elevated)', borderColor: 'var(--border)' }}
      >
        <div className="flex items-center gap-2.5 min-w-0">
          <button
            type="button"
            onClick={() => setSidebarOpen((v) => !v)}
            className="p-1.5 rounded-md hover:bg-[var(--bg-hover)] cursor-pointer"
            style={{ color: 'var(--text-secondary)' }}
            title="折叠/展开侧边栏 (Ctrl+B)"
          >
            {sidebarOpen ? <PanelLeftClose size={16} /> : <PanelLeftOpen size={16} />}
          </button>

          <div className="flex items-center gap-2 shrink-0">
            <span
              className="w-6 h-6 rounded-md flex items-center justify-center text-white text-[12px] font-bold"
              style={{ background: 'var(--accent)' }}
            >
              C
            </span>
            <span className="font-bold text-[14.5px] tracking-tight">Cove</span>
          </div>

          {activeRepo && activeWorktree && (
            <div
              className="hidden sm:flex items-center gap-1.5 pl-2.5 ml-1 border-l min-w-0 text-[12.5px]"
              style={{ borderColor: 'var(--border)' }}
            >
              <span className="w-2 h-2 rounded-full shrink-0" style={{ background: activeRepo.color }} />
              <span className="font-medium truncate max-w-[140px]">{activeRepo.name}</span>
              <span style={{ color: 'var(--text-muted)' }}>/</span>
              <GitBranch size={12} className="shrink-0" style={{ color: 'var(--text-muted)' }} />
              <span className="font-mono text-[12px] truncate max-w-[200px]" style={{ color: 'var(--text-secondary)' }}>
                {activeWorktree.branch}
              </span>
            </div>
          )}
        </div>

        <div className="flex items-center gap-1.5 shrink-0">
          <button
            type="button"
            onClick={() => setSplitMode((v) => !v)}
            className="inline-flex items-center gap-1.5 px-2.5 py-1 rounded-md text-[12px] font-medium border transition-colors cursor-pointer"
            style={{
              background: splitMode ? 'var(--accent-soft)' : 'transparent',
              borderColor: splitMode ? 'var(--accent)' : 'var(--border)',
              color: splitMode ? 'var(--accent)' : 'var(--text-secondary)',
            }}
            title="并排双屏对比实验"
          >
            <Columns2 size={13} />
            <span>双屏对比</span>
          </button>

          <button
            type="button"
            onClick={() => setDiffOpen((v) => !v)}
            className="inline-flex items-center gap-1.5 px-2.5 py-1 rounded-md text-[12px] font-medium border transition-colors cursor-pointer"
            style={{
              background: diffOpen ? 'var(--accent-soft)' : 'transparent',
              borderColor: diffOpen ? 'var(--accent)' : 'var(--border)',
              color: diffOpen ? 'var(--accent)' : 'var(--text-secondary)',
            }}
            title="展开/收起 Git Diff 抽屉 (Ctrl+D)"
          >
            <FileDiff size={13} />
            <span>Diff ({diffFiles.length})</span>
          </button>

          <button
            type="button"
            onClick={() => setShowSettings(true)}
            className="inline-flex items-center gap-1 px-2.5 py-1 rounded-md text-[12px] font-medium hover:bg-[var(--bg-hover)] cursor-pointer"
            style={{ color: 'var(--text-secondary)' }}
            title="设置（视图模式 / CLI 预设 / 环境变量）"
          >
            <Settings size={13.5} />
            <span className="hidden md:inline">设置</span>
          </button>

          <button
            type="button"
            onClick={() => setShowPalette(true)}
            className="inline-flex items-center gap-1 px-2 py-1 rounded-md border text-[11.5px] font-mono hover:bg-[var(--bg-hover)] cursor-pointer"
            style={{ borderColor: 'var(--border)', color: 'var(--text-muted)' }}
            title="快速命令面板 (Ctrl+K)"
          >
            <Command size={11.5} />
            <span>K</span>
          </button>

          <button
            type="button"
            onClick={toggleTheme}
            className="p-1.5 rounded-md hover:bg-[var(--bg-hover)] cursor-pointer"
            style={{ color: 'var(--text-secondary)' }}
            title={theme === 'light' ? '切换到深色主题' : '切换到浅色主题'}
          >
            {theme === 'light' ? <Moon size={15} /> : <Sun size={15} />}
          </button>
        </div>
      </header>

      {/* Main 3-column Body */}
      <div className="flex-1 min-h-0 flex overflow-hidden">
        {sidebarOpen && (
          <Sidebar
            repos={repos}
            worktrees={worktrees}
            sessions={sessions}
            adapters={adapters}
            activeWorktreeId={activeWorktreeId}
            changeCounts={changeCounts}
            selectedRepoFilter={selectedRepoFilter}
            onSelectRepoFilter={setSelectedRepoFilter}
            onSelectWorktree={(id) => setActiveWorktreeId(id)}
            onOpenAddRepo={() => setShowAddRepo(true)}
            onOpenNewWorktree={(repo) => setNewWorktreeRepo(repo)}
            onDeleteRepo={handleDeleteRepo}
            onDeleteWorktree={handleDeleteWorktree}
          />
        )}

        {/* Center Workspace */}
        <main className="flex-1 min-w-0 min-h-0 flex flex-col">
          {!activeWorktree ? (
            <div className="flex-1 flex flex-col items-center justify-center p-8 text-center">
              <div
                className="w-14 h-14 rounded-2xl flex items-center justify-center mb-4"
                style={{ background: 'var(--accent-soft)', color: 'var(--accent)' }}
              >
                <FolderGit2 size={28} />
              </div>
              <h2 className="text-[18px] font-bold mb-1.5">欢迎使用 Cove</h2>
              <p className="text-[13px] max-w-md mb-5" style={{ color: 'var(--text-secondary)' }}>
                轻量化 Git Worktree 与多 Agent CLI 工作台。先添加一个本地 Git 仓库，再为任务创建隔离的 Worktree
                即可并行运行 Trae 2.0、Claude Code、DeepSeek、Codex、Gemini 或 PowerShell。
              </p>
              <div className="flex items-center gap-2.5">
                <button
                  type="button"
                  onClick={() => setShowAddRepo(true)}
                  className="inline-flex items-center gap-1.5 px-4 py-2 rounded-lg text-[13px] font-medium text-white cursor-pointer"
                  style={{ background: 'var(--accent)' }}
                >
                  <Plus size={15} />
                  <span>添加 Git 项目</span>
                </button>
                {repos.length > 0 && (
                  <button
                    type="button"
                    onClick={() => setNewWorktreeRepo(repos[0])}
                    className="inline-flex items-center gap-1.5 px-4 py-2 rounded-lg border text-[13px] font-medium cursor-pointer"
                    style={{ borderColor: 'var(--border-strong)' }}
                  >
                    <GitBranch size={14} />
                    <span>新建 Worktree</span>
                  </button>
                )}
              </div>
            </div>
          ) : (
            <>
              {/* Session Tab Bar */}
              <div
                className="h-10 px-2.5 flex items-center gap-1.5 border-b shrink-0 overflow-x-auto select-none"
                style={{ background: 'var(--bg-surface)', borderColor: 'var(--border)' }}
              >
                {worktreeSessions.map((sess) => {
                  const isPrimary = sess.id === activeSessionId;
                  const isSecondary = splitMode && sess.id === secondarySessionId;
                  return (
                    <div
                      key={sess.id}
                      onClick={() => setActiveSessionId(sess.id)}
                      className="group flex items-center gap-1.5 px-2.5 py-1 rounded-lg border text-[12px] cursor-pointer shrink-0 transition-colors"
                      style={{
                        background: isPrimary
                          ? 'var(--bg-canvas)'
                          : isSecondary
                            ? 'var(--accent-soft)'
                            : 'transparent',
                        borderColor: isPrimary || isSecondary ? 'var(--border-strong)' : 'transparent',
                        color: isPrimary ? 'var(--text-primary)' : 'var(--text-secondary)',
                      }}
                    >
                      <span
                        className={`w-2 h-2 rounded-full shrink-0 ${sess.status === 'running' ? 'animate-pulse-dot' : ''}`}
                        style={{
                          background:
                            sess.status === 'running'
                              ? '#10b981'
                              : sess.status === 'waiting'
                                ? '#f59e0b'
                                : '#94a3b8',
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
                        title="关闭并清理此会话"
                      >
                        <X size={12} />
                      </button>
                    </div>
                  );
                })}

                <button
                  type="button"
                  onClick={() => setShowNewAgent(true)}
                  className="inline-flex items-center gap-1 px-2.5 py-1 rounded-lg text-[12px] font-medium hover:bg-[var(--bg-hover)] cursor-pointer shrink-0"
                  style={{ color: 'var(--accent)' }}
                >
                  <Plus size={13.5} />
                  <span>New Agent</span>
                </button>
              </div>

              {/* Workspace Canvas */}
              {worktreeSessions.length === 0 || !activeSession ? (
                <div className="flex-1 flex flex-col items-center justify-center p-8 text-center">
                  <div
                    className="w-12 h-12 rounded-2xl flex items-center justify-center mb-3"
                    style={{ background: 'var(--accent-soft)', color: 'var(--accent)' }}
                  >
                    <Bot size={24} />
                  </div>
                  <div className="text-[15.5px] font-semibold mb-1">{activeWorktree.name} 已就绪</div>
                  <div className="text-[12.5px] font-mono mb-4" style={{ color: 'var(--text-muted)' }}>
                    {activeWorktree.path}
                  </div>
                  <button
                    type="button"
                    onClick={() => setShowNewAgent(true)}
                    className="inline-flex items-center gap-1.5 px-4 py-2 rounded-lg text-[13px] font-medium text-white cursor-pointer"
                    style={{ background: 'var(--accent)' }}
                  >
                    <Plus size={15} />
                    <span>启动第一个 Agent</span>
                  </button>
                </div>
              ) : viewMode === 'terminal' ? (
                <div className="flex-1 min-h-0 flex divide-x" style={{ borderColor: 'var(--border)' }}>
                  <div className="flex-1 min-w-0 min-h-0 flex flex-col">
                    <TerminalPane session={activeSession} theme={theme} />
                  </div>
                  {splitMode && (
                    <div
                      className="flex-1 min-w-0 min-h-0 flex flex-col border-l"
                      style={{ borderColor: 'var(--border)' }}
                    >
                      {secondarySession ? (
                        <TerminalPane session={secondarySession} theme={theme} />
                      ) : (
                        <div className="flex-1 flex flex-col items-center justify-center p-6 text-center">
                          <div className="text-[13px] mb-3" style={{ color: 'var(--text-secondary)' }}>
                            当前 Worktree 只有 1 个会话，再启动 1 个即可并排双屏对比
                          </div>
                          <button
                            type="button"
                            onClick={() => setShowNewAgent(true)}
                            className="inline-flex items-center gap-1.5 px-3.5 py-1.5 rounded-lg text-[12.5px] text-white cursor-pointer"
                            style={{ background: 'var(--accent)' }}
                          >
                            <Plus size={14} />
                            <span>新建对比终端</span>
                          </button>
                        </div>
                      )}
                    </div>
                  )}
                </div>
              ) : (
                <>
                  {/* Chat View (Single or Split) */}
                  <div className="flex-1 min-h-0 flex">
                    <ChatPane
                      session={activeSession}
                      sessionsInWorktree={worktreeSessions}
                      adapter={activeAdapter}
                      messages={messagesBySession[activeSession.id] || []}
                      splitMode={splitMode}
                      paneLabel="屏 A"
                      onSelectSession={(id) => setActiveSessionId(id)}
                      onModelChange={handleModelChange}
                      onStop={handleStopSession}
                      onActionClick={handleActionClick}
                    />

                    {splitMode && (
                      <div
                        className="flex-1 min-w-0 min-h-0 flex flex-col border-l"
                        style={{ borderColor: 'var(--border)' }}
                      >
                        {secondarySession ? (
                          <ChatPane
                            session={secondarySession}
                            sessionsInWorktree={worktreeSessions}
                            adapter={secondaryAdapter}
                            messages={messagesBySession[secondarySession.id] || []}
                            splitMode={true}
                            paneLabel="屏 B"
                            onSelectSession={(id) => setSecondarySessionId(id)}
                            onModelChange={handleModelChange}
                            onStop={handleStopSession}
                            onActionClick={handleActionClick}
                          />
                        ) : (
                          <div className="flex-1 flex flex-col items-center justify-center p-6 text-center">
                            <div className="text-[13.5px] font-medium mb-1">双屏 A/B 对比模式</div>
                            <div className="text-[12.5px] mb-4 max-w-xs" style={{ color: 'var(--text-muted)' }}>
                              再创建一个会话（如 Trae 2.0 vs Claude Code DeepSeek），即可同步发送提示词并排对比效果
                            </div>
                            <button
                              type="button"
                              onClick={() => setShowNewAgent(true)}
                              className="inline-flex items-center gap-1.5 px-3.5 py-1.5 rounded-lg text-[12.5px] font-medium text-white cursor-pointer"
                              style={{ background: 'var(--accent)' }}
                            >
                              <Plus size={14} />
                              <span>新建对比 Agent</span>
                            </button>
                          </div>
                        )}
                      </div>
                    )}
                  </div>

                  {/* Bottom Task Checklist + Sleek Minimalist Composer */}
                  <div
                    className="px-4 pt-2 pb-3.5 shrink-0"
                    style={{ background: 'var(--bg-canvas)' }}
                  >
                    <TaskChecklist todos={activeTodos} />
                    <ChatComposer
                      session={activeSession}
                      secondarySession={secondarySession}
                      splitMode={splitMode}
                      broadcastSplit={broadcastSplit}
                      onToggleBroadcast={setBroadcastSplit}
                      adapters={adapters}
                      activeAdapter={activeAdapter}
                      messages={messagesBySession[activeSession.id] || []}
                      prompt={prompt}
                      onPromptChange={setPrompt}
                      attachments={attachmentsBySession[activeSession.id] || []}
                      uploading={uploading}
                      onUploadFiles={handleUploadFiles}
                      onRemoveAttachment={(attId) => handleRemoveAttachment(activeSession.id, attId)}
                      onPermissionChange={(pm) => handlePermissionChange(activeSession.id, pm)}
                      onEffortChange={(ef) => handleEffortChange(activeSession.id, ef)}
                      onModelChange={(m) => handleModelChange(activeSession.id, m)}
                      onAdapterChange={(adId) => handleAdapterChange(activeSession.id, adId)}
                      sending={sending}
                      isRunning={!!anyActiveRunning}
                      onSend={handleSendPrompt}
                      onStop={() => {
                        if (activeSession) handleStopSession(activeSession.id);
                        if (splitMode && secondarySession) handleStopSession(secondarySession.id);
                      }}
                      textareaRef={textareaRef}
                    />
                  </div>
                </>
              )}
            </>
          )}
        </main>

        {/* Right Collapsible Git Diff Drawer */}
        {diffOpen && (
          <DiffDrawer
            worktreeId={activeWorktreeId}
            files={diffFiles}
            loading={diffLoading}
            onRefresh={() => refreshDiff(activeWorktreeId)}
            onClose={() => setDiffOpen(false)}
          />
        )}
      </div>

      {/* Modals */}
      {showNewAgent && (
        <NewAgentModal
          adapters={adapters}
          onSelect={handleStartAgent}
          onClose={() => setShowNewAgent(false)}
        />
      )}

      {showSettings && configRes && (
        <SettingsModal
          configRes={configRes}
          adapters={adapters}
          onSaveConfig={saveConfig}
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
          onClose={() => setShowSettings(false)}
        />
      )}

      {showPalette && (
        <CommandPalette
          repos={repos}
          worktrees={worktrees}
          adapters={adapters}
          theme={theme}
          viewMode={viewMode}
          splitMode={splitMode}
          diffOpen={diffOpen}
          onSelectWorktree={(id) => setActiveWorktreeId(id)}
          onStartAgent={handleStartAgent}
          onToggleSplit={() => setSplitMode((v) => !v)}
          onToggleDiff={() => setDiffOpen((v) => !v)}
          onToggleTheme={toggleTheme}
          onToggleViewMode={toggleViewMode}
          onOpenSettings={() => setShowSettings(true)}
          onClose={() => setShowPalette(false)}
        />
      )}

      {showAddRepo && <AddRepoModal onAdd={handleAddRepo} onClose={() => setShowAddRepo(false)} />}

      {newWorktreeRepo && (
        <NewWorktreeModal
          repo={newWorktreeRepo}
          onCreate={handleCreateWorktree}
          onClose={() => setNewWorktreeRepo(null)}
        />
      )}

      {/* Subtle Toast */}
      {toast && (
        <div
          className="fixed bottom-5 right-5 z-50 px-3.5 py-2 rounded-lg border text-[12.5px] font-medium"
          style={{
            background: 'var(--bg-elevated)',
            borderColor: 'var(--border-strong)',
            boxShadow: 'var(--shadow-modal)',
            color: 'var(--text-primary)',
          }}
        >
          {toast}
        </div>
      )}
    </div>
  );
};

export default App;
