import React, { useEffect, useMemo, useRef, useState } from 'react';
import {
  Bot,
  Columns2,
  FileDiff,
  GitBranch,
  Moon,
  Search,
  Settings,
  Sun,
  Terminal,
} from 'lucide-react';
import type { AdapterStatus, Repo, ThemeMode, ViewMode, Worktree } from '../types';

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
  adapters: AdapterStatus[];
  theme: ThemeMode;
  viewMode: ViewMode;
  splitMode: boolean;
  diffOpen: boolean;
  onSelectWorktree: (wtId: string) => void;
  onStartAgent: (ad: AdapterStatus) => void;
  onToggleSplit: () => void;
  onToggleDiff: () => void;
  onToggleTheme: () => void;
  onToggleViewMode: () => void;
  onOpenSettings: () => void;
  onClose: () => void;
}

export const CommandPalette: React.FC<CommandPaletteProps> = ({
  repos,
  worktrees,
  adapters,
  theme,
  viewMode,
  splitMode,
  diffOpen,
  onSelectWorktree,
  onStartAgent,
  onToggleSplit,
  onToggleDiff,
  onToggleTheme,
  onToggleViewMode,
  onOpenSettings,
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
        id: 'action-view-mode',
        label: viewMode === 'chat' ? '切换到原始终端视图 (xterm.js)' : '切换到 Chat 对话视图',
        subtitle: `当前: ${viewMode === 'chat' ? 'Chat 视图' : '原始终端'}`,
        group: '工作台操作',
        icon: <Terminal size={14} />,
        action: onToggleViewMode,
      },
      {
        id: 'action-split',
        label: splitMode ? '关闭双屏对比' : '开启双屏 A/B 对比',
        group: '工作台操作',
        icon: <Columns2 size={14} />,
        action: onToggleSplit,
      },
      {
        id: 'action-diff',
        label: diffOpen ? '收起 Git Diff 抽屉 (Ctrl+D)' : '展开 Git Diff 抽屉 (Ctrl+D)',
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
        label: '打开设置（常规 / CLI & 模型预设）',
        group: '工作台操作',
        icon: <Settings size={14} />,
        action: onOpenSettings,
      },
    ];

    for (const wt of worktrees) {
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

    for (const ad of adapters) {
      list.push({
        id: `ad-${ad.id}`,
        label: `启动 ${ad.name}`,
        subtitle: ad.available ? ad.command : `${ad.command} (未检测到)`,
        group: '启动 Agent',
        icon: <Bot size={14} />,
        action: () => onStartAgent(ad),
      });
    }

    return list;
  }, [
    adapters,
    diffOpen,
    onOpenSettings,
    onSelectWorktree,
    onStartAgent,
    onToggleDiff,
    onToggleSplit,
    onToggleTheme,
    onToggleViewMode,
    repoMap,
    splitMode,
    theme,
    viewMode,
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
      className="fixed inset-0 z-50 flex items-start justify-center pt-[12vh] px-4"
      style={{ background: 'rgba(15, 23, 42, 0.36)' }}
      onMouseDown={onClose}
    >
      <div
        className="w-full max-w-xl rounded-2xl border overflow-hidden"
        style={{
          background: 'var(--bg-elevated)',
          borderColor: 'var(--border-strong)',
          boxShadow: 'var(--shadow-modal)',
        }}
        onMouseDown={(e) => e.stopPropagation()}
      >
        <div
          className="px-3.5 py-2.5 flex items-center gap-2.5 border-b"
          style={{ borderColor: 'var(--border)' }}
        >
          <Search size={15} style={{ color: 'var(--text-muted)' }} />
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
            placeholder="搜索 Worktree、启动 Agent、切换 Chat/原始终端 或 主题..."
            className="flex-1 bg-transparent outline-none text-[13.5px]"
            style={{ color: 'var(--text-primary)' }}
          />
          <kbd
            className="text-[10.5px] font-mono px-1.5 py-0.5 rounded border"
            style={{ borderColor: 'var(--border)', color: 'var(--text-muted)' }}
          >
            ESC
          </kbd>
        </div>

        <div className="max-h-[55vh] overflow-y-auto p-1.5">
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
                className="w-full flex items-center justify-between gap-3 px-3 py-2 rounded-lg text-left cursor-pointer"
                style={{
                  background: idx === selectedIdx ? 'var(--bg-active)' : 'transparent',
                }}
              >
                <div className="flex items-center gap-2.5 min-w-0">
                  <span style={{ color: 'var(--accent)' }}>{item.icon}</span>
                  <div className="min-w-0">
                    <div className="text-[13px] font-medium truncate">{item.label}</div>
                    {item.subtitle && (
                      <div className="text-[11px] font-mono truncate" style={{ color: 'var(--text-muted)' }}>
                        {item.subtitle}
                      </div>
                    )}
                  </div>
                </div>
                <span
                  className="text-[10.5px] px-1.5 py-0.5 rounded shrink-0"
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
