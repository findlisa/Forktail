import React, { useCallback, useEffect, useMemo, useRef, useState } from 'react';
import {
  ArrowUp,
  AtSign,
  Check,
  ChevronDown,
  FileCode2,
  FileText,
  Folder,
  FolderGit2,
  GitBranch,
  Loader2,
  Paperclip,
  Plus,
  Search,
  Shield,
  ShieldAlert,
  ShieldCheck,
  Slash,
  X,
} from 'lucide-react';
import { api } from '../api';
import type {
  AdapterStatus,
  EffortLevel,
  PermissionMode,
  Repo,
  WorkspaceFileEntry,
} from '../types';
import {
  detectMentionAtCursor,
  filterMentionFiles,
  renderHighlightedMatch,
  type MentionCategory,
  type MentionToken,
} from './mentionUtils';
import { MAX_CONTEXT_WINDOW, ModelPickerPopover } from './ModelPickerPopover';
import {
  detectSlashAtCursor,
  filterSlashCommands,
  parseLeadingSlashCommand,
  type SlashCommandDef,
  type SlashToken,
} from './slashCommands';
import { ActiveSlashPill, SlashCommandPopover } from './SlashCommandPopover';

export type NewTaskMode = 'worktree' | 'managed' | 'direct';

export interface LaunchTaskPayload {
  repoId: string;
  baseBranch: string;
  mode: NewTaskMode;
  customName?: string;
  prompt: string;
  adapterId: string;
  model: string;
  permissionMode: PermissionMode;
  inheritPermission?: boolean;
  effort: EffortLevel;
  contextWindow: number;
  fileRefs: WorkspaceFileEntry[];
  stagedFiles: File[];
}

interface NewTaskHomeProps {
  repos: Repo[];
  initialRepoId: string | null;
  adapters: AdapterStatus[];
  defaultAdapterId: string;
  defaultPermissionMode: PermissionMode;
  leadPermissions: Record<string, PermissionMode>;
  leadDisplayName: string;
  onAddRepo: () => void;
  onLaunch: (payload: LaunchTaskPayload) => Promise<void>;
  onRefreshAdapterModels?: (adapterId: string) => Promise<unknown>;
  onNotify?: (msg: string) => void;
  onOpenFile?: (repoId: string, relPath: string) => void;
}

const PERMISSION_OPTIONS: {
  value: PermissionMode;
  label: string;
  desc: string;
  color: string;
  bg?: string;
}[] = [
  {
    value: 'default',
    label: '默认询问',
    desc: '遵循 CLI 默认确认策略',
    color: 'var(--text-secondary)',
  },
  {
    value: 'acceptEdits',
    label: '允许改文件',
    desc: '放行文件编辑，拦截危险命令',
    color: 'var(--status-ok)',
    bg: 'var(--status-ok-bg)',
  },
  {
    value: 'plan',
    label: '只读规划',
    desc: '仅阅读分析，不修改不执行',
    color: 'var(--accent)',
    bg: 'var(--accent-soft)',
  },
  {
    value: 'bypassPermissions',
    label: '全部放行含 Bash',
    desc: '自动编辑文件与执行命令',
    color: 'var(--status-warn)',
    bg: 'var(--status-warn-bg)',
  },
];

const STARTER_CHIPS = [
  { label: '代码审查', text: '帮我审查当前分支最近改动，重点关注边界条件和潜在 bug：' },
  { label: '报错修复', text: '排查并修复下面这个报错问题：' },
  { label: '新功能开发', text: '基于现有架构设计并实现以下新功能：' },
  { label: '重构优化', text: '梳理并重构以下模块的冗余逻辑与结构：' },
];

export const NewTaskHome: React.FC<NewTaskHomeProps> = ({
  repos,
  initialRepoId,
  adapters,
  defaultAdapterId,
  defaultPermissionMode,
  leadPermissions,
  leadDisplayName,
  onAddRepo,
  onLaunch,
  onRefreshAdapterModels,
  onNotify,
  onOpenFile,
}) => {
  const [repoChoice, setRepoChoice] = useState(initialRepoId);
  const selectedRepo = repos.find((repo) => repo.id === repoChoice) ?? repos[0] ?? null;
  const selectedRepoId = selectedRepo?.id || '';
  const [branches, setBranches] = useState<string[]>([]);
  const [baseBranch, setBaseBranch] = useState<string>('');
  const [mode, setMode] = useState<NewTaskMode>(() => {
    try {
      const saved = window.localStorage.getItem('cove.newTaskMode.v2');
      if (saved === 'worktree' || saved === 'managed' || saved === 'direct') return saved;
    } catch {
      // ignore
    }
    return 'direct';
  });
  const leadDefaultsAppliedRef = useRef(mode === 'managed');
  const [showCustomName, setShowCustomName] = useState(false);
  const [customName, setCustomName] = useState('');

  const [prompt, setPrompt] = useState('');
  const [adapterId, setAdapterId] = useState(defaultAdapterId);
  const [model, setModel] = useState('');
  const [projectPermissionMode, setProjectPermissionMode] = useState<PermissionMode>(defaultPermissionMode);
  const [worktreePermission, setWorktreePermission] = useState<{ repoId: string; mode: PermissionMode }>();
  const worktreeOverride = worktreePermission?.repoId === selectedRepoId ? worktreePermission.mode : undefined;
  const permissionMode = mode === 'worktree'
    ? worktreeOverride ?? leadPermissions[selectedRepoId] ?? projectPermissionMode
    : projectPermissionMode;
  const [effort, setEffort] = useState<EffortLevel>('high');
  const [contextWindow, setContextWindow] = useState<number>(MAX_CONTEXT_WINDOW);
  const [fileRefs, setFileRefs] = useState<WorkspaceFileEntry[]>([]);
  const [stagedFiles, setStagedFiles] = useState<{ id: string; file: File; previewUrl?: string }[]>([]);
  const [submitting, setSubmitting] = useState(false);
  const [dragOver, setDragOver] = useState(false);
  // Popovers
  const [permOpen, setPermOpen] = useState(false);
  const [modelOpen, setModelOpen] = useState(false);
  const [repoOpen, setRepoOpen] = useState(false);
  const [branchOpen, setBranchOpen] = useState(false);
  const [modeOpen, setModeOpen] = useState(false);
  const [branchFilter, setBranchFilter] = useState('');
  const permRef = useRef<HTMLDivElement>(null);
  const repoRef = useRef<HTMLDivElement>(null);
  const branchRef = useRef<HTMLDivElement>(null);
  const modeRef = useRef<HTMLDivElement>(null);
  const modeButtonRef = useRef<HTMLButtonElement>(null);
  const fileInputRef = useRef<HTMLInputElement>(null);
  const textareaRef = useRef<HTMLTextAreaElement>(null);

  // @ Real-time file search & / Slash command state
  const [mention, setMention] = useState<MentionToken | null>(null);
  const [mentionFiles, setMentionFiles] = useState<WorkspaceFileEntry[]>([]);
  const [mentionLoading, setMentionLoading] = useState(false);
  const [mentionCategory, setMentionCategory] = useState<MentionCategory>('all');
  const [mentionIdx, setMentionIdx] = useState(0);
  const [slashToken, setSlashToken] = useState<SlashToken | null>(null);
  const [slashIdx, setSlashIdx] = useState(0);

  // Sync repo selection if initialRepoId changes (e.g. clicking `+` on a specific repo)
  useEffect(() => {
    setRepoChoice(initialRepoId);
  }, [initialRepoId]);

  useEffect(() => {
    setProjectPermissionMode(selectedRepo?.permissionMode || defaultPermissionMode);
  }, [selectedRepo, defaultPermissionMode]);

  useEffect(() => {
    if (!adapterId && defaultAdapterId) setAdapterId(defaultAdapterId);
  }, [adapterId, defaultAdapterId]);

  const isSelectedGit = selectedRepo ? (selectedRepo.isGit ?? !!selectedRepo.defaultBranch) : true;
  const activeAdapter = useMemo(
    () => adapters.find((a) => a.id === adapterId) || adapters[0],
    [adapters, adapterId],
  );

  // Fetch branches when selected repo changes
  useEffect(() => {
    if (!selectedRepo) {
      setBranches([]);
      setBaseBranch('');
      return;
    }
    const repoIsGit = selectedRepo.isGit ?? !!selectedRepo.defaultBranch;
    if (!repoIsGit) {
      setBranches([]);
      setBaseBranch('');
      setFileRefs([]);
      if (mode === 'worktree') setMode('direct');
      return;
    }
    let cancelled = false;
    setBaseBranch(selectedRepo.defaultBranch || 'main');
    setFileRefs([]);
    api
      .listBranches(selectedRepo.id)
      .then((res) => {
        if (cancelled) return;
        const list = res.branches.length > 0 ? res.branches : selectedRepo.defaultBranch ? [selectedRepo.defaultBranch] : [];
        setBranches(list);
        setBaseBranch(res.defaultBranch || list[0] || '');
      })
      .catch(() => {
        if (!cancelled) setBranches(selectedRepo.defaultBranch ? [selectedRepo.defaultBranch] : []);
      });
    return () => {
      cancelled = true;
    };
  }, [selectedRepo?.id]);

  // Persist preferred mode
  const updateMode = (next: NewTaskMode) => {
    setModeOpen(false);
    setMode(next);
    if (next === 'managed' && !leadDefaultsAppliedRef.current) {
      setEffort('high');
      setContextWindow(MAX_CONTEXT_WINDOW);
      leadDefaultsAppliedRef.current = true;
    }
    try {
      window.localStorage.setItem('cove.newTaskMode.v2', next);
    } catch {
      // ignore
    }
  };

  // Close popovers on outside click
  useEffect(() => {
    if (!permOpen && !repoOpen && !branchOpen && !modeOpen) return;
    const onDown = (e: MouseEvent) => {
      const target = e.target as Node;
      if (permOpen && permRef.current && !permRef.current.contains(target)) setPermOpen(false);
      if (repoOpen && repoRef.current && !repoRef.current.contains(target)) setRepoOpen(false);
      if (modeOpen && modeRef.current && !modeRef.current.contains(target)) setModeOpen(false);
      if (branchOpen && branchRef.current && !branchRef.current.contains(target)) {
        setBranchOpen(false);
        setBranchFilter('');
      }
    };
    document.addEventListener('mousedown', onDown);
    return () => document.removeEventListener('mousedown', onDown);
  }, [permOpen, repoOpen, branchOpen, modeOpen]);

  // Revoke object URLs on unmount
  useEffect(() => {
    return () => {
      stagedFiles.forEach((sf) => {
        if (sf.previewUrl) URL.revokeObjectURL(sf.previewUrl);
      });
    };
  }, []);

  // Fetch repo files whenever @mention query changes
  useEffect(() => {
    if (!mention || !selectedRepoId) {
      setMentionFiles([]);
      setMentionLoading(false);
      return;
    }
    let cancelled = false;
    setMentionLoading(true);
    const timer = window.setTimeout(() => {
      api
        .searchRepoFiles(selectedRepoId, mention.query)
        .then((list) => {
          if (!cancelled) {
            setMentionFiles(list);
            setMentionIdx(0);
          }
        })
        .catch(() => {
          if (!cancelled) setMentionFiles([]);
        })
        .finally(() => {
          if (!cancelled) setMentionLoading(false);
        });
    }, 65);
    return () => {
      cancelled = true;
      window.clearTimeout(timer);
    };
  }, [mention?.query, selectedRepoId]);

  const filteredMentionFiles = useMemo(
    () => filterMentionFiles(mentionFiles, mentionCategory),
    [mentionFiles, mentionCategory],
  );
  const filteredSlashCommands = useMemo(
    () => (slashToken ? filterSlashCommands(slashToken.query) : []),
    [slashToken],
  );
  const activeSlashCmd = useMemo(() => {
    if (slashToken) return null;
    return parseLeadingSlashCommand(prompt);
  }, [prompt, slashToken]);

  const selectSlashCommand = useCallback(
    (cmd: SlashCommandDef) => {
      const start = slashToken ? slashToken.start : 0;
      const end = slashToken ? slashToken.end : 0;
      const before = prompt.slice(0, start);
      const after = prompt.slice(end).replace(/^[ \t]+/, '');
      const inserted = `/${cmd.id} `;
      const next = before + inserted + after;
      setPrompt(next);
      setSlashToken(null);
      setSlashIdx(0);
      window.setTimeout(() => {
        const el = textareaRef.current;
        if (el) {
          el.focus();
          const pos = before.length + inserted.length;
          el.setSelectionRange(pos, pos);
        }
      }, 0);
    },
    [slashToken, prompt],
  );

  const triggerSlashInsert = () => {
    const el = textareaRef.current;
    const trimmed = prompt.trimStart();
    if (trimmed.startsWith('/')) {
      const end = trimmed.search(/\s/);
      const tokenEnd = end < 0 ? prompt.length : prompt.length - trimmed.length + end;
      setSlashToken(detectSlashAtCursor(prompt, tokenEnd) || { start: 0, end: 1, query: '' });
      setSlashIdx(0);
      setMention(null);
      el?.focus();
      return;
    }
    const next = trimmed ? `/ ${trimmed}` : '/';
    setPrompt(next);
    setSlashToken({ start: 0, end: 1, query: '' });
    setSlashIdx(0);
    setMention(null);
    window.setTimeout(() => {
      if (el) {
        el.focus();
        el.setSelectionRange(1, 1);
      }
    }, 0);
  };

  const selectMentionFile = useCallback(
    (entry: WorkspaceFileEntry) => {
      setFileRefs((prev) => (prev.some((f) => f.path === entry.path) ? prev : [...prev, entry]));
      if (mention) {
        const before = prompt.slice(0, mention.start);
        const after = prompt.slice(mention.end);
        const next = (before + after).replace(/ {2,}/g, ' ');
        setPrompt(next);
        window.setTimeout(() => {
          const el = textareaRef.current;
          if (el) {
            el.focus();
            const pos = Math.min(before.length, next.length);
            el.setSelectionRange(pos, pos);
          }
        }, 0);
      }
      setMention(null);
    },
    [mention, prompt],
  );

  const addLocalFiles = (files: File[]) => {
    const added = files
      .filter((f) => f.size <= 10 * 1024 * 1024)
      .map((file) => ({
        id: `${Date.now()}_${Math.random().toString(36).slice(2, 7)}`,
        file,
        previewUrl: file.type.startsWith('image/') ? URL.createObjectURL(file) : undefined,
      }));
    if (added.length > 0) {
      setStagedFiles((prev) => [...prev, ...added]);
    }
  };

  const removeStagedFile = (id: string) => {
    setStagedFiles((prev) => {
      const target = prev.find((f) => f.id === id);
      if (target?.previewUrl) URL.revokeObjectURL(target.previewUrl);
      return prev.filter((f) => f.id !== id);
    });
  };

  const triggerAtInsert = () => {
    const el = textareaRef.current;
    const pos = el ? el.selectionStart : prompt.length;
    const before = prompt.slice(0, pos);
    const after = prompt.slice(pos);
    const next = `${before}@${after}`;
    setPrompt(next);
    setMention({ start: pos, end: pos + 1, query: '' });
    setMentionCategory('all');
    window.setTimeout(() => {
      if (el) {
        el.focus();
        el.setSelectionRange(pos + 1, pos + 1);
      }
    }, 0);
  };

  const canSend =
    !!selectedRepo &&
    (prompt.trim().length > 0 || fileRefs.length > 0 || stagedFiles.length > 0) &&
    !submitting;

  const handleSubmit = async () => {
    if (!canSend || !selectedRepo) return;
    setSubmitting(true);
    try {
      await onLaunch({
        repoId: selectedRepo.id,
        baseBranch: baseBranch || selectedRepo.defaultBranch || 'main',
        mode,
        customName: customName.trim() || undefined,
        prompt: prompt.trim(),
        adapterId: activeAdapter?.id || defaultAdapterId,
        model,
        permissionMode,
        inheritPermission: mode === 'worktree' && worktreeOverride === undefined,
        effort,
        contextWindow,
        fileRefs,
        stagedFiles: stagedFiles.map((s) => s.file),
      });
      setPrompt('');
      setCustomName('');
      setFileRefs([]);
      setStagedFiles([]);
    } finally {
      setSubmitting(false);
    }
  };

  const currentPerm = PERMISSION_OPTIONS.find((p) => p.value === permissionMode) ||
    PERMISSION_OPTIONS.find((p) => p.value === 'default') || PERMISSION_OPTIONS[0];

  const changePermissionMode = async (next: PermissionMode) => {
    setPermOpen(false);
    if (mode === 'worktree') {
      setWorktreePermission({ repoId: selectedRepoId, mode: next });
      return;
    }
    setProjectPermissionMode(next);
    if (!selectedRepo || selectedRepo.permissionMode === next) return;
    try {
      await api.patchRepo(selectedRepo.id, { permissionMode: next });
    } catch (err: any) {
      setProjectPermissionMode(selectedRepo.permissionMode || defaultPermissionMode);
      onNotify?.(`保存项目权限失败：${err?.message || '未知错误'}`);
    }
  };

  const modeOptions = {
    direct: {
      label: isSelectedGit ? '当前分支' : '当前目录',
      description: '在当前工作区启动对话',
      disabled: false,
    },
    worktree: {
      label: 'Worktree',
      description: isSelectedGit ? '创建独立工作区后执行' : '仅 Git 仓库支持',
      disabled: !isSelectedGit,
    },
    managed: {
      label: `${leadDisplayName} 托管`,
      description: '拆解任务并分派给 Worker',
      disabled: false,
    },
  } satisfies Record<NewTaskMode, { label: string; description: string; disabled: boolean }>;
  const currentMode = modeOptions[mode];

  const branchOptions = useMemo(() => {
    const all = branches.length > 0 ? branches : selectedRepo?.defaultBranch ? [selectedRepo.defaultBranch] : [];
    const q = branchFilter.trim().toLowerCase();
    return q ? all.filter((b) => b.toLowerCase().includes(q)) : all;
  }, [branches, selectedRepo?.defaultBranch, branchFilter]);

  return (
    <div
      className="flex-1 min-h-0 overflow-y-auto flex flex-col items-center px-4 py-8 sm:px-6"
      style={{ background: 'var(--bg-canvas)' }}
    >
      <div className="my-auto w-full max-w-[680px] shrink-0">
        <h1
          className="mb-6 text-center text-2xl font-semibold tracking-tight"
          style={{ color: 'var(--text-primary)' }}
        >
          新建任务
        </h1>

        {/* Empty Repo State CTA */}
        {repos.length === 0 ? (
          <div className="text-center space-y-4">
            <p className="text-[13px]" style={{ color: 'var(--text-muted)' }}>
              添加 Git 仓库或本地工程目录后即可开始。
            </p>
            <button
              type="button"
              onClick={onAddRepo}
              className="inline-flex items-center gap-1.5 h-9 px-4 rounded-[9px] text-[13px] font-medium cursor-pointer hover:opacity-90 transition-opacity"
              style={{ background: 'var(--ink-bg)', color: 'var(--ink-fg)' }}
            >
              <Plus size={15} />
              <span>添加本地项目</span>
            </button>
          </div>
        ) : (
          <div className="w-full relative">
            <input
              ref={fileInputRef}
              type="file"
              multiple
              accept="image/png,image/jpeg,image/webp,image/gif,.txt,.md,.json"
              className="hidden"
              onChange={(e) => {
                const list = Array.from(e.target.files || []);
                e.target.value = '';
                if (list.length > 0) addLocalFiles(list);
              }}
            />

            {/* Floating / Slash Command Popover (/goal, /plan, /grill-me) */}
            {slashToken && filteredSlashCommands.length > 0 && !mention && (
              <SlashCommandPopover
                commands={filteredSlashCommands}
                activeIdx={Math.min(slashIdx, filteredSlashCommands.length - 1)}
                onHover={setSlashIdx}
                onSelect={selectSlashCommand}
              />
            )}

            {/* Floating @ Real-Time File Search Popover */}
            {mention && (
              <div
                className="cove-pop absolute bottom-[calc(100%+10px)] left-0 right-0 z-40 rounded-2xl overflow-hidden"
                style={{
                  background: 'var(--bg-elevated)',
                  boxShadow: 'var(--shadow-popover)',
                }}
              >
                <div
                  className="px-3.5 py-2 border-b flex flex-wrap items-center justify-between gap-2 text-[11.5px]"
                  style={{ borderColor: 'var(--border)' }}
                >
                  <div className="flex items-center gap-2 min-w-0">
                    <span className="inline-flex items-center gap-1 font-semibold" style={{ color: 'var(--accent)' }}>
                      <AtSign size={12.5} />
                      <span>搜索项目文件</span>
                    </span>
                    {selectedRepo && (
                      <span
                        className="px-2 py-0.5 rounded-md font-mono text-[11px] truncate max-w-[140px]"
                        style={{
                          background: 'var(--bg-surface)',
                          boxShadow: 'inset 0 0 0 1px var(--border)',
                          color: 'var(--text-secondary)',
                        }}
                      >
                        {selectedRepo.name}
                      </span>
                    )}
                    {mention.query && (
                      <span className="truncate" style={{ color: 'var(--text-muted)' }}>
                        “{mention.query}”
                      </span>
                    )}
                  </div>

                  <div className="flex items-center gap-1">
                    {(
                      [
                        { id: 'all', label: '全部' },
                        { id: 'code', label: '代码' },
                        { id: 'doc', label: '配置/文档' },
                      ] as { id: MentionCategory; label: string }[]
                    ).map((cat) => {
                      const active = mentionCategory === cat.id;
                      return (
                        <button
                          key={cat.id}
                          type="button"
                          onMouseDown={(e) => {
                            e.preventDefault();
                            setMentionCategory(cat.id);
                            setMentionIdx(0);
                          }}
                          className="px-2 py-0.5 rounded-md text-[11px] font-medium cursor-pointer transition-colors"
                          style={{
                            background: active ? 'var(--ink-bg)' : 'transparent',
                            color: active ? 'var(--ink-fg)' : 'var(--text-muted)',
                          }}
                        >
                          {cat.label}
                        </button>
                      );
                    })}
                  </div>
                </div>

                <div className="max-h-[250px] overflow-y-auto p-1.5 space-y-0.5">
                  {mentionLoading ? (
                    <div className="py-6 flex items-center justify-center gap-1.5 text-[12px]" style={{ color: 'var(--text-muted)' }}>
                      <Loader2 size={13} className="animate-spin" />
                      <span>实时检索文件中...</span>
                    </div>
                  ) : filteredMentionFiles.length === 0 ? (
                    <div className="py-6 text-center text-[12px]" style={{ color: 'var(--text-muted)' }}>
                      没有匹配的项目文件
                    </div>
                  ) : (
                    filteredMentionFiles.map((f, idx) => {
                      const active = idx === mentionIdx;
                      const dir = f.path.includes('/') ? f.path.slice(0, f.path.lastIndexOf('/')) : '';
                      return (
                        <button
                          key={f.path}
                          type="button"
                          onMouseDown={(e) => {
                            e.preventDefault();
                            selectMentionFile(f);
                          }}
                          onMouseEnter={() => setMentionIdx(idx)}
                          className="w-full px-2.5 py-1.5 rounded-lg flex items-center gap-2 text-left cursor-pointer transition-colors"
                          style={{ background: active ? 'var(--bg-hover)' : 'transparent' }}
                        >
                          <FileCode2
                            size={14}
                            className="shrink-0"
                            style={{ color: active ? 'var(--accent)' : 'var(--text-muted)' }}
                          />
                          <span className="text-[12.5px] font-medium shrink-0" style={{ color: 'var(--text-primary)' }}>
                            {renderHighlightedMatch(f.name, mention.query)}
                          </span>
                          {dir && (
                            <span className="text-[11.5px] font-mono truncate flex-1" style={{ color: 'var(--text-muted)' }}>
                              {renderHighlightedMatch(dir, mention.query)}
                            </span>
                          )}
                        </button>
                      );
                    })
                  )}
                </div>

                <div
                  className="px-3.5 py-1.5 border-t flex items-center justify-between text-[11px]"
                  style={{
                    borderColor: 'var(--border)',
                    background: 'var(--bg-surface)',
                    color: 'var(--text-muted)',
                  }}
                >
                  <span>输入关键词即时筛选文件（支持中文后直接键入 @）</span>
                  <span className="font-mono">↑↓ · Enter · Esc</span>
                </div>
              </div>
            )}

            <div className="relative mb-2 flex flex-wrap items-start gap-x-2 gap-y-0.5">
              <div className="flex min-w-[min(100%,9rem)] flex-1 flex-wrap items-center gap-0.5">
                {/* Custom Repo Dropdown Popover */}
                <div ref={repoRef} className="relative">
                  <button
                    type="button"
                    onClick={() => {
                      setRepoOpen((v) => !v);
                      setBranchOpen(false);
                      setPermOpen(false);
                      setModelOpen(false);
                    }}
                    className="cove-btn-ghost h-8 px-2 rounded-lg inline-flex items-center gap-1.5 text-[12.5px] font-medium cursor-pointer"
                    aria-label={`项目：${selectedRepo?.name || '选择项目'}`}
                    aria-expanded={repoOpen}
                    style={{ color: 'var(--text-primary)' }}
                  >
                    {isSelectedGit ? (
                      <FolderGit2 size={13.5} className="shrink-0" style={{ color: 'var(--text-secondary)' }} />
                    ) : (
                      <Folder size={13.5} className="shrink-0" style={{ color: 'var(--text-secondary)' }} />
                    )}
                    <span className="truncate max-w-[min(150px,32vw)]">{selectedRepo?.name || '选择项目'}</span>
                    <ChevronDown size={11.5} style={{ color: 'var(--text-muted)' }} />
                  </button>

                  {repoOpen && (
                    <div
                      className="cove-pop absolute left-0 top-full mt-1.5 w-[224px] rounded-xl p-1.5 space-y-0.5 z-40"
                      style={{ background: 'var(--bg-elevated)', boxShadow: 'var(--shadow-popover)' }}
                    >
                      <div className="max-h-[220px] overflow-y-auto space-y-0.5">
                        {repos.map((r) => {
                          const active = r.id === selectedRepoId;
                          const rIsGit = r.isGit ?? !!r.defaultBranch;
                          return (
                            <button
                              key={r.id}
                              type="button"
                              onClick={() => {
                                setRepoChoice(r.id);
                                setRepoOpen(false);
                              }}
                              className="w-full px-2.5 py-1.5 rounded-lg flex items-center gap-2 text-[12.5px] font-medium cursor-pointer hover:bg-[var(--bg-hover)] transition-colors"
                              style={{
                                background: active ? 'var(--accent-soft)' : undefined,
                                color: active ? 'var(--accent)' : 'var(--text-primary)',
                              }}
                            >
                              {rIsGit ? (
                                <FolderGit2
                                  size={13.5}
                                  className="shrink-0"
                                  style={{ color: active ? 'var(--accent)' : 'var(--text-muted)' }}
                                />
                              ) : (
                                <Folder
                                  size={13.5}
                                  className="shrink-0"
                                  style={{ color: active ? 'var(--accent)' : 'var(--text-muted)' }}
                                />
                              )}
                              <span className="flex-1 text-left truncate">{r.name}</span>
                              <span className="text-[10.5px] font-mono shrink-0" style={{ color: 'var(--text-muted)' }}>
                                {rIsGit ? r.defaultBranch || 'main' : '目录'}
                              </span>
                            </button>
                          );
                        })}
                      </div>
                      <div className="my-1 border-t" style={{ borderColor: 'var(--border)' }} />
                      <button
                        type="button"
                        onClick={() => {
                          setRepoOpen(false);
                          onAddRepo();
                        }}
                        className="w-full px-2.5 py-1.5 rounded-lg flex items-center gap-2 text-[12px] cursor-pointer hover:bg-[var(--bg-hover)]"
                        style={{ color: 'var(--text-secondary)' }}
                      >
                        <Plus size={12.5} />
                        <span>添加本地项目...</span>
                      </button>
                    </div>
                  )}
                </div>

                {/* Branch selector for Git projects */}
                {isSelectedGit && (
                  <div ref={branchRef} className="sm:relative">
                    <button
                      type="button"
                      onClick={() => {
                        setBranchOpen((v) => !v);
                        setRepoOpen(false);
                        setPermOpen(false);
                        setModelOpen(false);
                      }}
                      className="cove-btn-ghost h-8 px-2 rounded-lg inline-flex items-center gap-1.5 text-[12px] font-mono cursor-pointer max-w-[min(200px,46vw)]"
                      aria-expanded={branchOpen}
                      style={{ color: 'var(--text-secondary)' }}
                      title={baseBranch ? `基线分支：${baseBranch}` : '选择分支'}
                    >
                      <GitBranch size={11.5} className="shrink-0" style={{ color: 'var(--text-muted)' }} />
                      <span className="truncate">{baseBranch || selectedRepo?.defaultBranch || 'main'}</span>
                      <ChevronDown size={11.5} className="shrink-0" style={{ color: 'var(--text-muted)' }} />
                    </button>

                    {branchOpen && (
                      <div
                        className="cove-pop absolute left-0 top-full mt-1.5 w-[220px] max-w-full sm:max-w-none rounded-xl p-1.5 space-y-1 z-40"
                        style={{ background: 'var(--bg-elevated)', boxShadow: 'var(--shadow-popover)' }}
                      >
                        {branches.length > 5 && (
                          <div
                            className="h-7 px-2 rounded-lg flex items-center gap-1.5"
                            style={{ background: 'var(--bg-surface)', boxShadow: 'inset 0 0 0 1px var(--border)' }}
                          >
                            <Search size={12} style={{ color: 'var(--text-muted)' }} />
                            <input
                              type="text"
                              value={branchFilter}
                              onChange={(e) => setBranchFilter(e.target.value)}
                              placeholder="筛选分支..."
                              className="flex-1 min-w-0 bg-transparent outline-none text-[11.5px] font-mono"
                              style={{ color: 'var(--text-primary)' }}
                            />
                          </div>
                        )}
                        <div className="max-h-[210px] overflow-y-auto space-y-0.5">
                          {branchOptions.map((b) => {
                            const active = b === baseBranch;
                            return (
                              <button
                                key={b}
                                type="button"
                                onClick={() => {
                                  setBaseBranch(b);
                                  setBranchOpen(false);
                                  setBranchFilter('');
                                }}
                                className="w-full px-2.5 py-1.5 rounded-lg flex items-center justify-between gap-2 text-left text-[12px] font-mono cursor-pointer hover:bg-[var(--bg-hover)]"
                                style={{
                                  background: active ? 'var(--accent-soft)' : undefined,
                                  color: active ? 'var(--accent)' : 'var(--text-secondary)',
                                }}
                              >
                                <span className="truncate">{b}</span>
                                {active && <Check size={12.5} className="shrink-0" />}
                              </button>
                            );
                          })}
                        </div>
                      </div>
                    )}
                  </div>
                )}

                {/* Optional Custom Branch/Worktree Name */}
                {isSelectedGit && mode === 'worktree' &&
                  (showCustomName ? (
                    <div className="inline-flex items-center gap-1">
                      <input
                        type="text"
                        value={customName}
                        onChange={(e) => setCustomName(e.target.value)}
                        placeholder="分支名（留空自动）"
                        className="h-7 px-2 rounded-[7px] text-[11.5px] font-mono outline-none w-[132px]"
                        style={{
                          background: 'var(--bg-canvas)',
                          boxShadow: 'inset 0 0 0 1px var(--border-strong)',
                          color: 'var(--text-primary)',
                        }}
                      />
                      <button
                        type="button"
                        onClick={() => {
                          setShowCustomName(false);
                          setCustomName('');
                        }}
                        className="cove-btn-ghost p-1 rounded cursor-pointer shrink-0"
                        style={{ color: 'var(--text-muted)' }}
                        title="收起自定义分支名"
                      >
                        <X size={12} />
                      </button>
                    </div>
                  ) : (
                    <button
                      type="button"
                      onClick={() => setShowCustomName(true)}
                      className="cove-btn-ghost inline-flex items-center gap-1 h-7 px-2 rounded-[7px] text-[11.5px] cursor-pointer whitespace-nowrap shrink-0"
                      style={{ color: 'var(--text-muted)' }}
                      title="可选：自定义 Worktree 与分支名；留空将按指令自动命名"
                    >
                      <Plus size={11.5} />
                      <span>分支名</span>
                    </button>
                  ))}
              </div>

              <div
                ref={modeRef}
                className="relative ml-auto shrink-0"
                onKeyDown={(e) => {
                  if (e.key !== 'Escape' || !modeOpen) return;
                  e.stopPropagation();
                  setModeOpen(false);
                  modeButtonRef.current?.focus();
                }}
              >
                <button
                  ref={modeButtonRef}
                  type="button"
                  aria-label={`执行模式：${currentMode.label}`}
                  aria-expanded={modeOpen}
                  title={currentMode.description}
                  onClick={() => {
                    setModeOpen((open) => !open);
                    setRepoOpen(false);
                    setBranchOpen(false);
                    setPermOpen(false);
                    setModelOpen(false);
                  }}
                  className="cove-btn-ghost h-8 px-2 rounded-lg inline-flex items-center gap-1.5 text-[12px] font-medium cursor-pointer"
                  style={{ color: 'var(--text-secondary)' }}
                >
                  <span className="truncate max-w-[min(160px,36vw)]">{currentMode.label}</span>
                  <ChevronDown size={12} className="shrink-0" />
                </button>
                {modeOpen && (
                  <div
                    role="group"
                    aria-label="执行模式"
                    className="cove-pop absolute top-full right-0 z-40 mt-1.5 w-[208px] rounded-xl p-1.5"
                    style={{ background: 'var(--bg-elevated)', boxShadow: 'var(--shadow-popover)' }}
                  >
                    {(['direct', 'worktree', 'managed'] as const).map((id) => {
                      const option = modeOptions[id];
                      const active = mode === id;
                      return (
                        <button
                          key={id}
                          type="button"
                          disabled={option.disabled}
                          aria-pressed={active}
                          onClick={() => {
                            updateMode(id);
                            modeButtonRef.current?.focus();
                          }}
                          className="cove-btn-ghost flex w-full items-center justify-between gap-2 rounded-lg px-2.5 py-2 text-left cursor-pointer disabled:cursor-not-allowed disabled:opacity-45"
                          style={{ color: 'var(--text-primary)', background: active ? 'var(--bg-hover)' : undefined }}
                        >
                          <span className="min-w-0">
                            <span className="block break-words text-[12.5px] font-medium">{option.label}</span>
                            <span className="block text-[11px]" style={{ color: 'var(--text-muted)' }}>
                              {option.description}
                            </span>
                          </span>
                          {active && <Check size={13} className="shrink-0" />}
                        </button>
                      );
                    })}
                  </div>
                )}
              </div>
            </div>

            <div
              onDragOver={(e) => {
                e.preventDefault();
                if (!dragOver) setDragOver(true);
              }}
              onDragLeave={(e) => {
                if (!e.currentTarget.contains(e.relatedTarget as Node)) setDragOver(false);
              }}
              onDrop={(e) => {
                e.preventDefault();
                setDragOver(false);
                const list = Array.from(e.dataTransfer.files || []);
                if (list.length > 0) addLocalFiles(list);
              }}
              className="cove-composer-card relative @container border border-[var(--border)]"
              style={dragOver ? { boxShadow: '0 0 0 3px var(--accent-ring), 0 0 0 1px var(--accent)' } : undefined}
            >

              {/* Referenced Files & Staged Images */}
              {(fileRefs.length > 0 || stagedFiles.length > 0) && (
                <div className="px-4 pt-3 pb-1 space-y-2">
                  {fileRefs.length > 0 && (
                    <div className="flex flex-wrap items-center gap-1.5">
                      {fileRefs.map((ref) => (
                        <div
                          key={ref.path}
                          className="inline-flex items-center gap-1 pl-2 pr-1 py-0.5 rounded-lg border text-[12px] font-mono"
                          style={{
                            background: 'var(--accent-soft)',
                            borderColor: 'var(--border-strong)',
                            color: 'var(--accent)',
                          }}
                        >
                          <button
                            type="button"
                            onClick={() => selectedRepo && onOpenFile?.(selectedRepo.id, ref.path)}
                            className="inline-flex items-center gap-1 cursor-pointer hover:underline"
                          >
                            <FileCode2 size={12} />
                            <span>@{ref.path}</span>
                          </button>
                          <button
                            type="button"
                            onClick={() => setFileRefs((prev) => prev.filter((f) => f.path !== ref.path))}
                            className="p-0.5 rounded hover:bg-[var(--bg-hover)] cursor-pointer"
                            style={{ color: 'var(--text-secondary)' }}
                          >
                            <X size={11} />
                          </button>
                        </div>
                      ))}
                    </div>
                  )}

                  {stagedFiles.length > 0 && (
                    <div className="flex flex-wrap items-center gap-2">
                      {stagedFiles.map((sf, idx) => (
                        <div key={sf.id} className="relative shrink-0">
                          <div
                            className="rounded-xl border overflow-hidden"
                            style={{ borderColor: 'var(--border-strong)', background: 'var(--bg-surface)' }}
                          >
                            {sf.previewUrl ? (
                              <img src={sf.previewUrl} alt={sf.file.name} className="w-12 h-12 object-cover block" />
                            ) : (
                              <div className="h-12 px-2.5 flex items-center gap-1.5 max-w-[140px]">
                                <FileText size={14} style={{ color: 'var(--accent)' }} />
                                <span className="text-[11px] truncate">{sf.file.name}</span>
                              </div>
                            )}
                            <span
                              className="absolute bottom-0.5 left-0.5 px-1 rounded text-[9.5px] font-mono font-semibold text-white"
                              style={{ background: 'rgba(15, 23, 42, 0.72)' }}
                            >
                              #{idx + 1}
                            </span>
                          </div>
                          <button
                            type="button"
                            onClick={() => removeStagedFile(sf.id)}
                            className="absolute -top-1.5 -right-1.5 w-4 h-4 rounded-full border flex items-center justify-center cursor-pointer"
                            style={{
                              background: 'var(--bg-elevated)',
                              borderColor: 'var(--border-strong)',
                              color: 'var(--text-secondary)',
                            }}
                          >
                            <X size={10} />
                          </button>
                        </div>
                      ))}
                    </div>
                  )}
                </div>
              )}

              {/* Active Slash Command Mode Indicator */}
              {activeSlashCmd && (
                <ActiveSlashPill
                  command={activeSlashCmd.command}
                  onClear={() => {
                    setPrompt(activeSlashCmd.body);
                    textareaRef.current?.focus();
                  }}
                />
              )}

              <div className="px-4 pt-3">
                <textarea
                  ref={textareaRef}
                  rows={3}
                  value={prompt}
                  onChange={(e) => {
                    const val = e.target.value;
                    const pos = e.target.selectionStart;
                    setPrompt(val);
                    setMention(detectMentionAtCursor(val, pos));
                    const st = detectSlashAtCursor(val, pos);
                    setSlashToken(st);
                    if (st) setSlashIdx(0);
                  }}
                  onClick={(e) => {
                    const val = e.currentTarget.value;
                    const pos = e.currentTarget.selectionStart;
                    setMention(detectMentionAtCursor(val, pos));
                    setSlashToken(detectSlashAtCursor(val, pos));
                  }}
                  onKeyUp={(e) => {
                    if (['ArrowUp', 'ArrowDown', 'Enter', 'Escape', 'Tab'].includes(e.key)) return;
                    const val = e.currentTarget.value;
                    const pos = e.currentTarget.selectionStart;
                    setMention(detectMentionAtCursor(val, pos));
                    setSlashToken(detectSlashAtCursor(val, pos));
                  }}
                  onPaste={(e) => {
                    const items = e.clipboardData?.items;
                    if (!items) return;
                    const files: File[] = [];
                    for (let i = 0; i < items.length; i++) {
                      if (items[i].kind === 'file') {
                        const f = items[i].getAsFile();
                        if (f) files.push(f);
                      }
                    }
                    if (files.length > 0) {
                      e.preventDefault();
                      addLocalFiles(files);
                    }
                  }}
                  onKeyDown={(e) => {
                    if (slashToken && filteredSlashCommands.length > 0 && !mention) {
                      if (e.key === 'ArrowDown') {
                        e.preventDefault();
                        setSlashIdx((i) => (i + 1) % filteredSlashCommands.length);
                        return;
                      }
                      if (e.key === 'ArrowUp') {
                        e.preventDefault();
                        setSlashIdx((i) => (i - 1 + filteredSlashCommands.length) % filteredSlashCommands.length);
                        return;
                      }
                      if ((e.key === 'Enter' || e.key === 'Tab') && !e.nativeEvent.isComposing) {
                        e.preventDefault();
                        selectSlashCommand(
                          filteredSlashCommands[Math.min(slashIdx, filteredSlashCommands.length - 1)] ||
                            filteredSlashCommands[0],
                        );
                        return;
                      }
                      if (e.key === 'Escape') {
                        e.preventDefault();
                        setSlashToken(null);
                        return;
                      }
                    } else if (slashToken && e.key === 'Escape') {
                      e.preventDefault();
                      setSlashToken(null);
                      return;
                    }

                    if (mention && filteredMentionFiles.length > 0) {
                      if (e.key === 'ArrowDown') {
                        e.preventDefault();
                        setMentionIdx((i) => (i + 1) % filteredMentionFiles.length);
                        return;
                      }
                      if (e.key === 'ArrowUp') {
                        e.preventDefault();
                        setMentionIdx((i) => (i - 1 + filteredMentionFiles.length) % filteredMentionFiles.length);
                        return;
                      }
                      if ((e.key === 'Enter' || e.key === 'Tab') && !e.nativeEvent.isComposing) {
                        e.preventDefault();
                        selectMentionFile(filteredMentionFiles[mentionIdx] || filteredMentionFiles[0]);
                        return;
                      }
                      if (e.key === 'Escape') {
                        e.preventDefault();
                        setMention(null);
                        return;
                      }
                    } else if (mention && e.key === 'Escape') {
                      e.preventDefault();
                      setMention(null);
                      return;
                    }

                    if (e.key === 'Enter' && !e.shiftKey && !e.nativeEvent.isComposing) {
                      e.preventDefault();
                      if (canSend) handleSubmit();
                    }
                  }}
                  aria-label="任务描述"
                  placeholder="描述你想完成的任务…"
                  className="block w-full bg-transparent outline-none resize-none text-[14px] leading-relaxed"
                  style={{ color: 'var(--text-primary)' }}
                />
              </div>

              <div className="flex flex-wrap items-center justify-between gap-1 p-2">
                <div className="flex max-w-full flex-wrap items-center gap-0.5">
                  <button
                    type="button"
                    onClick={() => fileInputRef.current?.click()}
                    className="cove-btn-ghost w-8 h-8 rounded-lg flex items-center justify-center cursor-pointer"
                    style={{ color: 'var(--text-muted)' }}
                    title="上传图片或文件"
                  >
                    <Paperclip size={15} strokeWidth={1.9} />
                  </button>
                  <button
                    type="button"
                    onClick={triggerAtInsert}
                    className="cove-btn-ghost w-8 h-8 rounded-lg flex items-center justify-center cursor-pointer"
                    style={{ color: 'var(--text-muted)' }}
                    title="输入 @ 搜索项目文件"
                  >
                    <AtSign size={15} strokeWidth={1.9} />
                  </button>
                  <button
                    type="button"
                    onClick={triggerSlashInsert}
                    className="cove-btn-ghost w-8 h-8 rounded-lg flex items-center justify-center cursor-pointer"
                    style={{ color: slashToken || activeSlashCmd ? 'var(--accent)' : 'var(--text-muted)' }}
                    title="输入 / 调用执行模式（/goal · /plan · /grill-me）"
                  >
                    <Slash size={14.5} strokeWidth={2} />
                  </button>

                  <div ref={permRef} className="@min-[420px]:relative">
                    <button
                      type="button"
                      onClick={() => {
                        setPermOpen((v) => !v);
                        setModelOpen(false);
                        setRepoOpen(false);
                        setBranchOpen(false);
                      }}
                      aria-expanded={permOpen}
                      className="cove-btn-ghost h-8 px-2 rounded-lg inline-flex items-center gap-1.5 text-[12px] font-medium hover:opacity-90 cursor-pointer"
                      style={{
                        color: currentPerm.color,
                        background: currentPerm.bg || 'transparent',
                      }}
                    >
                      {permissionMode === 'bypassPermissions' ? (
                        <ShieldAlert size={12.5} />
                      ) : permissionMode === 'acceptEdits' ? (
                        <ShieldCheck size={12.5} />
                      ) : (
                        <Shield size={12.5} />
                      )}
                      <span>{currentPerm.label}</span>
                      <ChevronDown size={11.5} className="opacity-70" />
                    </button>

                    {permOpen && (
                      <div
                        className="cove-pop absolute bottom-[calc(100%+8px)] left-2 @min-[420px]:left-0 z-40 w-[min(246px,calc(100cqw-1rem))] rounded-xl p-1.5 space-y-0.5"
                        style={{
                          background: 'var(--bg-elevated)',
                          boxShadow: 'var(--shadow-popover)',
                        }}
                      >
                        <div className="px-2.5 pt-1 pb-1.5 text-[10.5px]" style={{ color: 'var(--text-muted)' }}>
                          {mode === 'worktree' ? '当前 Worktree 的权限' : selectedRepo ? `保存为「${selectedRepo.name}」的新任务默认权限` : '新任务默认权限'}
                        </div>
                        {mode === 'worktree' && (
                          <button
                            type="button"
                            onClick={() => {
                              setWorktreePermission(undefined);
                              setPermOpen(false);
                            }}
                            className="w-full px-2.5 py-2 rounded-lg text-left text-[12.5px] cursor-pointer hover:bg-[var(--bg-hover)] flex justify-between"
                            style={{ background: worktreeOverride === undefined ? 'var(--accent-soft)' : undefined }}
                          >
                            <span>跟随主控</span>
                            {worktreeOverride === undefined && <Check size={13} />}
                          </button>
                        )}
                        {PERMISSION_OPTIONS.map((opt) => {
                          const active = opt.value === (mode === 'worktree' ? worktreeOverride : permissionMode);
                          return (
                            <button
                              key={opt.value}
                              type="button"
                              onClick={() => void changePermissionMode(opt.value)}
                              className="w-full px-2.5 py-2 rounded-lg text-left cursor-pointer hover:bg-[var(--bg-hover)] transition-colors"
                              style={{ background: active ? 'var(--accent-soft)' : undefined }}
                            >
                              <div className="flex items-center justify-between text-[12.5px] font-semibold">
                                <span style={{ color: active ? 'var(--accent)' : opt.color }}>{opt.label}</span>
                                {active && <Check size={13} style={{ color: 'var(--accent)' }} />}
                              </div>
                              <div className="text-[11px] mt-0.5" style={{ color: 'var(--text-muted)' }}>
                                {opt.desc}
                              </div>
                            </button>
                          );
                        })}
                      </div>
                    )}
                  </div>
                </div>

                <div className="ml-auto flex min-w-0 items-center gap-1">
                  <ModelPickerPopover
                    compact
                    adapters={adapters}
                    activeAdapter={activeAdapter}
                    selectedAdapterId={activeAdapter?.id || adapterId}
                    selectedModel={model}
                    effort={effort}
                    contextWindow={contextWindow}
                    open={modelOpen}
                    onToggleOpen={() => {
                      setModelOpen((v) => !v);
                      setPermOpen(false);
                      setRepoOpen(false);
                      setBranchOpen(false);
                    }}
                    onClose={() => setModelOpen(false)}
                    onAdapterChange={(nextId) => {
                      setAdapterId(nextId);
                      const nextAd = adapters.find((a) => a.id === nextId);
                      setModel(nextAd?.defaultModel || '');
                    }}
                    onModelChange={setModel}
                    onEffortChange={setEffort}
                    onContextWindowChange={setContextWindow}
                    onRefreshModels={onRefreshAdapterModels}
                    onNotify={onNotify}
                  />

                  <button
                    type="button"
                    disabled={!canSend}
                    onClick={handleSubmit}
                    className="w-8 h-8 shrink-0 rounded-full flex items-center justify-center cursor-pointer transition-all active:scale-95 disabled:opacity-30 disabled:cursor-default hover:opacity-90"
                    style={{ background: 'var(--ink-bg)', color: 'var(--ink-fg)' }}
                    title="发送并启动任务 (Enter)"
                  >
                    {submitting ? <Loader2 size={15} className="animate-spin" /> : <ArrowUp size={15} strokeWidth={2.4} />}
                  </button>
                </div>
              </div>
            </div>

            <div className="mt-3 flex flex-wrap items-center justify-center gap-x-2" aria-label="任务模板" role="group">
              {STARTER_CHIPS.map((chip) => (
                <button
                  key={chip.label}
                  type="button"
                  onClick={() => {
                    setPrompt(chip.text);
                    setMention(null);
                    setSlashToken(null);
                    textareaRef.current?.focus();
                  }}
                  className="cove-chip-starter h-8 px-2 rounded-md text-[12px] cursor-pointer"
                  style={{ color: 'var(--text-muted)' }}
                >
                  {chip.label}
                </button>
              ))}
            </div>
          </div>
        )}
      </div>
    </div>
  );
};
