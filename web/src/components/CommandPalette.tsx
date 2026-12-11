import React, { useEffect, useMemo, useRef, useState } from 'react';
import {
  Crown,
  FileDiff,
  GitBranch,
  Moon,
  PlusCircle,
  Search,
  Settings,
  Sun,
} from 'lucide-react';
import type { EditorId, ExternalEditor, Repo, ThemeMode, Worktree } from '../types';
import { EditorLogo, editorActionLabel } from './OpenInEditorButton';

interface CommandItem {
  id: string;
  label: string;
  subtitle?: string;
  group: string;
  icon: React.ReactNode;
  action: () => void;
}

interface CommandPaletteProps {
  repos: Repo[];
  worktrees: Worktree[];
  theme: ThemeMode;
  diffOpen: boolean;
  leadDisplayName?: string;
  editorOptions: ExternalEditor[];
  activeWorktreePath?: string;
  onOpenNewTask: () => void;
  onSelectWorktree: (wtId: string) => void;
  onSelectLead: (repo: Repo) => void;
  onToggleDiff: () => void;
  onToggleTheme: () => void;
  onOpenSettings: () => void;
  onOpenInEditor: (editorId: EditorId) => void;
  onManageEditors: () => void;
  onClose: () => void;
}

export const CommandPalette: React.FC<CommandPaletteProps> = ({
  repos,
  worktrees,
  theme,
  diffOpen,
  leadDisplayName = 'Lead',
  editorOptions,
  activeWorktreePath,
  onOpenNewTask,
  onSelectWorktree,
  onSelectLead,
  onToggleDiff,
  onToggleTheme,
  onOpenSettings,
  onOpenInEditor,
  onManageEditors,
  onClose,
}) => {
  const [query, setQuery] = useState('');
  const [selectedIdx, setSelectedIdx] = useState(0);
  const inputRef = useRef<HTMLInputElement>(null);

  useEffect(() => {
    inputRef.current?.focus();
  }, []);

  const repoMap = useMemo(() => new Map(repos.map((r) => [r.id, r])), [repos]);

  const items = useMemo<CommandItem[]>(() => {
    const list: CommandItem[] = [
      {
        id: 'action-new-task',
        label: '新建任务 (Ctrl+N)',
        subtitle: '打开任务首屏，选择项目与分支快速启动',
        group: '工作台操作',
        icon: <PlusCircle size={14} />,
        action: onOpenNewTask,
      },
      {
        id: 'action-diff',
        label: diffOpen ? '关闭 Git Diff 审查 (Ctrl+D)' : '打开 Git Diff 审查 (Ctrl+D)',
        group: '工作台操作',
        icon: <FileDiff size={14} />,
        action: onToggleDiff,
      },
      {
        id: 'action-theme',
        label: theme === 'light' ? '切换到深色主题' : '切换到浅色主题',
        group: '工作台操作',
        icon: theme === 'light' ? <Moon size={14} /> : <Sun size={14} />,
        action: onToggleTheme,
      },
      {
        id: 'action-settings',
        label: '打开设置（外观 / 字体 / CLI / 通知）',
        group: '工作台操作',
        icon: <Settings size={14} />,
        action: onOpenSettings,
      },
    ];

    for (const repo of repos) {
      list.push({
        id: `lead-${repo.id}`,
        label: `${repo.name} · ${leadDisplayName}`,
        subtitle: repo.leadModel || repo.leadAdapterId || 'claude',
        group: leadDisplayName,
        icon: <Crown size={14} />,
        action: () => onSelectLead(repo),
      });
    }

    for (const wt of worktrees) {
      if (wt.isLead) continue;
      const repo = repoMap.get(wt.repoId);
      list.push({
        id: `wt-${wt.id}`,
        label: `${repo ? repo.name + ' / ' : ''}${wt.name}`,
        subtitle: wt.branch,
        group: '切换 Worktree',
        icon: <GitBranch size={14} />,
        action: () => onSelectWorktree(wt.id),
      });
    }

    if (activeWorktreePath) {
      for (const ed of editorOptions) {
        list.push({
          id: `editor-${ed.id}`,
          label: `${editorActionLabel(ed.id)}当前目录`,
          subtitle: `${activeWorktreePath}${ed.available ? '' : ' · 未检测到启动器'}`,
          group: '编辑器',
          icon: <EditorLogo id={ed.id} size={14} />,
          action: () => onOpenInEditor(ed.id),
        });
      }
      list.push({
        id: 'editor-manage',
        label: '管理外部编辑器',
        subtitle: '默认编辑器与本地启动器检测',
        group: '编辑器',
        icon: <Settings size={14} />,
        action: onManageEditors,
      });
    }

    return list;
  }, [
    activeWorktreePath,
    diffOpen,
    editorOptions,
    leadDisplayName,
    onManageEditors,
    onOpenInEditor,
    onOpenNewTask,
    onOpenSettings,
    onSelectLead,
    onSelectWorktree,
    onToggleDiff,
    onToggleTheme,
    repoMap,
    repos,
    theme,
    worktrees,
  ]);

  const filtered = useMemo(() => {
    const q = query.trim().toLowerCase();
    if (!q) return items;
    return items.filter(
      (it) =>
        it.label.toLowerCase().includes(q) ||
        (it.subtitle && it.subtitle.toLowerCase().includes(q)) ||
        it.group.toLowerCase().includes(q),
    );
  }, [items, query]);

  useEffect(() => {
    setSelectedIdx(0);
  }, [query]);

  const runItem = (item: CommandItem) => {
    onClose();
    item.action();
  };

  return (
    <div
      className="fixed inset-0 z-50 flex items-start justify-center pt-[12vh] px-4 backdrop-blur-[2px]"
      style={{ background: 'var(--backdrop)' }}
      onMouseDown={onClose}
    >
      <div
        className="cove-pop w-full max-w-[540px] rounded-2xl overflow-hidden"
        style={{
          background: 'var(--bg-elevated)',
          boxShadow: 'var(--shadow-modal)',
        }}
        onMouseDown={(e) => e.stopPropagation()}
      >
        <div
          className="px-4 py-3 flex items-center gap-3 border-b"
          style={{ borderColor: 'var(--border)' }}
        >
          <Search size={15.5} style={{ color: 'var(--text-muted)' }} />
          <input
            ref={inputRef}
            type="text"
            value={query}
            onChange={(e) => setQuery(e.target.value)}
            onKeyDown={(e) => {
              if (e.key === 'ArrowDown') {
                e.preventDefault();
                setSelectedIdx((i) => Math.min(filtered.length - 1, i + 1));
              } else if (e.key === 'ArrowUp') {
                e.preventDefault();
                setSelectedIdx((i) => Math.max(0, i - 1));
              } else if (e.key === 'Enter' && filtered[selectedIdx]) {
                e.preventDefault();
                runItem(filtered[selectedIdx]);
              } else if (e.key === 'Escape') {
                onClose();
              }
            }}
            placeholder="搜索 Worktree、新建任务、切换主题或打开设置..."
            className="flex-1 bg-transparent outline-none text-[14px]"
            style={{ color: 'var(--text-primary)' }}
          />
          <span className="cove-kbd">ESC</span>
        </div>

        <div className="max-h-[55vh] overflow-y-auto p-2 space-y-0.5">
          {filtered.length === 0 ? (
            <div className="py-8 text-center text-[12.5px]" style={{ color: 'var(--text-muted)' }}>
              没有匹配的命令
            </div>
          ) : (
            filtered.map((item, idx) => (
              <button
                key={item.id}
                type="button"
                onClick={() => runItem(item)}
                onMouseEnter={() => setSelectedIdx(idx)}
                className="w-full flex items-center justify-between gap-3 px-2.5 py-2 rounded-lg text-left cursor-pointer transition-colors"
                style={{
                  background: idx === selectedIdx ? 'var(--bg-hover)' : 'transparent',
                }}
              >
                <div className="flex items-center gap-2.5 min-w-0">
                  <span style={{ color: idx === selectedIdx ? 'var(--accent)' : 'var(--text-muted)' }}>
                    {item.icon}
                  </span>
                  <div className="min-w-0">
                    <div className="text-[13px] font-medium truncate" style={{ color: 'var(--text-primary)' }}>
                      {item.label}
                    </div>
                    {item.subtitle && (
                      <div className="text-[11px] font-mono truncate" style={{ color: 'var(--text-muted)' }}>
                        {item.subtitle}
                      </div>
                    )}
                  </div>
                </div>
                <span
                  className="text-[10.5px] px-1.5 py-0.5 rounded-md shrink-0"
                  style={{ background: 'var(--bg-surface)', color: 'var(--text-muted)' }}
                >
                  {item.group}
                </span>
              </button>
            ))
          )}
        </div>
      </div>
    </div>
  );
};
