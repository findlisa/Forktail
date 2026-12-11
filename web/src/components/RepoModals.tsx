import React, { useEffect, useState } from 'react';
import {
  ArrowLeft,
  Check,
  ChevronRight,
  Folder,
  FolderGit2,
  FolderOpen,
  GitBranch,
  HardDrive,
  Loader2,
  Sparkles,
  Trash2,
  X,
} from 'lucide-react';
import { api } from '../api';
import type { DirEntry, Repo, WorkspaceCleanupItem } from '../types';

interface AddRepoModalProps {
  onAdd: (rootPath: string, name?: string) => Promise<void>;
  onClose: () => void;
}

export const AddRepoModal: React.FC<AddRepoModalProps> = ({ onAdd, onClose }) => {
  const [rootPath, setRootPath] = useState('');
  const [name, setName] = useState('');
  const [submitting, setSubmitting] = useState(false);
  const [picking, setPicking] = useState(false);
  const [error, setError] = useState<string | null>(null);

  // Built-in directory browser (fallback & quick Git repo discovery)
  const [browserOpen, setBrowserOpen] = useState(false);
  const [browsePath, setBrowsePath] = useState('');
  const [browseParent, setBrowseParent] = useState('');
  const [browseEntries, setBrowseEntries] = useState<DirEntry[]>([]);
  const [browseLoading, setBrowseLoading] = useState(false);

  const loadDir = async (targetPath: string) => {
    setBrowseLoading(true);
    setError(null);
    try {
      const res = await api.listFS(targetPath);
      setBrowsePath(res.path || '');
      setBrowseParent(res.parent || '');
      setBrowseEntries(res.entries || []);
    } catch (err: any) {
      setError(err.message || '无法读取目录');
    } finally {
      setBrowseLoading(false);
    }
  };

  useEffect(() => {
    const onKey = (e: KeyboardEvent) => {
      if (e.key === 'Escape') onClose();
    };
    window.addEventListener('keydown', onKey);
    return () => window.removeEventListener('keydown', onKey);
  }, [onClose]);

  const handleNativePick = async () => {
    setError(null);
    setPicking(true);
    try {
      const res = await api.pickFolder(rootPath.trim() || browsePath || undefined);
      if (!res.cancelled && res.path) {
        setRootPath(res.path);
      }
    } catch (err: any) {
      setError(err.message || '打开系统目录选择器失败，可使用下方内置目录浏览');
      setBrowserOpen(true);
      loadDir(rootPath.trim() || '');
    } finally {
      setPicking(false);
    }
  };

  const handleToggleBrowser = () => {
    const next = !browserOpen;
    setBrowserOpen(next);
    if (next && browseEntries.length === 0) {
      loadDir(rootPath.trim() || '');
    }
  };

  const handleSubmit = async (e: React.FormEvent) => {
    e.preventDefault();
    if (!rootPath.trim()) {
      setError('请选择或填写本地 Git 仓库路径');
      return;
    }
    setError(null);
    setSubmitting(true);
    try {
      await onAdd(rootPath.trim(), name.trim() || undefined);
      onClose();
    } catch (err: any) {
      setError(err.message || '添加项目失败');
    } finally {
      setSubmitting(false);
    }
  };

  return (
    <div
      className="fixed inset-0 z-50 flex items-center justify-center p-4 backdrop-blur-[2px]"
      style={{ background: 'var(--backdrop)' }}
      onMouseDown={onClose}
    >
      <form
        onSubmit={handleSubmit}
        className="cove-pop w-full max-w-lg rounded-2xl overflow-hidden"
        style={{
          background: 'var(--bg-elevated)',
          boxShadow: 'var(--shadow-modal)',
        }}
        onMouseDown={(e) => e.stopPropagation()}
      >
        <div
          className="px-5 py-3.5 flex items-center justify-between border-b"
          style={{ borderColor: 'var(--border)' }}
        >
          <div className="flex items-center gap-2 font-semibold text-[14.5px]">
            <FolderGit2 size={16} style={{ color: 'var(--accent)' }} />
            <span>添加本地 Git 项目</span>
          </div>
          <button
            type="button"
            onClick={onClose}
            className="p-1 rounded-lg hover:bg-[var(--bg-hover)] cursor-pointer"
            style={{ color: 'var(--text-secondary)' }}
          >
            <X size={15} />
          </button>
        </div>

        <div className="p-5 space-y-4">
          <div>
            <div className="flex items-center justify-between mb-1.5">
              <label className="text-[12px] font-semibold">本地仓库目录</label>
              <button
                type="button"
                onClick={handleToggleBrowser}
                className="text-[11.5px] font-medium cursor-pointer hover:underline"
                style={{ color: 'var(--accent)' }}
              >
                {browserOpen ? '收起内置目录浏览' : '内置目录浏览（自动识别 Git 仓库）'}
              </button>
            </div>
            <div className="flex items-center gap-2">
              <input
                type="text"
                required
                value={rootPath}
                onChange={(e) => setRootPath(e.target.value)}
                placeholder="点击右侧「选择文件夹」，或粘贴如 D:\code\my-project"
                className="flex-1 min-w-0 px-3 py-2 rounded-lg border text-[12.5px] font-mono outline-none"
                style={{ background: 'var(--bg-canvas)', borderColor: 'var(--border-strong)' }}
              />
              <button
                type="button"
                disabled={picking}
                onClick={handleNativePick}
                className="inline-flex items-center gap-1.5 px-3 py-2 rounded-lg border text-[12.5px] font-medium cursor-pointer hover:bg-[var(--bg-hover)] disabled:opacity-60 shrink-0"
                style={{
                  background: 'var(--bg-surface)',
                  borderColor: 'var(--border-strong)',
                  color: 'var(--text-primary)',
                }}
                title="打开 Windows 系统文件夹选择窗口"
              >
                {picking ? <Loader2 size={14} className="animate-spin" /> : <FolderOpen size={14} style={{ color: 'var(--accent)' }} />}
                <span>{picking ? '选择中...' : '选择文件夹'}</span>
              </button>
            </div>
          </div>

          {/* Built-in Fast Directory Browser */}
          {browserOpen && (
            <div
              className="rounded-xl border overflow-hidden"
              style={{ borderColor: 'var(--border-strong)', background: 'var(--bg-surface)' }}
            >
              <div
                className="px-3 py-2 border-b flex items-center justify-between gap-2 text-[11.5px]"
                style={{ borderColor: 'var(--border)', background: 'var(--bg-elevated)' }}
              >
                <div className="flex items-center gap-1.5 min-w-0">
                  {browsePath ? (
                    <button
                      type="button"
                      onClick={() => loadDir(browseParent)}
                      className="p-1 rounded hover:bg-[var(--bg-hover)] cursor-pointer shrink-0"
                      style={{ color: 'var(--text-secondary)' }}
                      title="返回上级目录"
                    >
                      <ArrowLeft size={13} />
                    </button>
                  ) : (
                    <HardDrive size={13} className="shrink-0" style={{ color: 'var(--text-muted)' }} />
                  )}
                  <span className="font-mono truncate" style={{ color: 'var(--text-secondary)' }}>
                    {browsePath || '此电脑（选择盘符）'}
                  </span>
                </div>
                {browsePath && (
                  <button
                    type="button"
                    onClick={() => setRootPath(browsePath)}
                    className="px-2 py-0.5 rounded-md text-[11px] font-medium cursor-pointer shrink-0"
                    style={{ background: 'var(--accent-soft)', color: 'var(--accent)' }}
                  >
                    选中当前目录
                  </button>
                )}
              </div>

              <div className="max-h-[200px] overflow-y-auto p-1.5 space-y-0.5">
                {browseLoading ? (
                  <div className="py-6 flex items-center justify-center gap-1.5 text-[12px]" style={{ color: 'var(--text-muted)' }}>
                    <Loader2 size={13} className="animate-spin" />
                    <span>读取目录中...</span>
                  </div>
                ) : browseEntries.length === 0 ? (
                  <div className="py-6 text-center text-[12px]" style={{ color: 'var(--text-muted)' }}>
                    此目录下无子文件夹
                  </div>
                ) : (
                  browseEntries.map((entry) => {
                    const selected = rootPath.trim().toLowerCase() === entry.path.toLowerCase();
                    return (
                      <div
                        key={entry.path}
                        className="flex items-center gap-2 px-2.5 py-1.5 rounded-lg hover:bg-[var(--bg-hover)] transition-colors"
                        style={{ background: selected ? 'var(--bg-active)' : undefined }}
                      >
                        <button
                          type="button"
                          onClick={() => {
                            if (entry.isGit) {
                              setRootPath(entry.path);
                            } else {
                              loadDir(entry.path);
                            }
                          }}
                          onDoubleClick={() => loadDir(entry.path)}
                          className="flex-1 min-w-0 flex items-center gap-2 text-left cursor-pointer"
                        >
                          {browsePath === '' ? (
                            <HardDrive size={13.5} className="shrink-0" style={{ color: 'var(--text-muted)' }} />
                          ) : entry.isGit ? (
                            <FolderGit2 size={14} className="shrink-0" style={{ color: '#059669' }} />
                          ) : (
                            <Folder size={13.5} className="shrink-0" style={{ color: 'var(--text-muted)' }} />
                          )}
                          <span className="text-[12.5px] truncate" style={{ color: 'var(--text-primary)' }}>
                            {entry.name}
                          </span>
                          {entry.isGit && (
                            <span
                              className="text-[10px] font-semibold px-1.5 py-0 rounded-full shrink-0"
                              style={{ background: 'rgba(16, 185, 129, 0.14)', color: '#059669' }}
                            >
                              Git
                            </span>
                          )}
                        </button>
                        {entry.isGit ? (
                          <button
                            type="button"
                            onClick={() => setRootPath(entry.path)}
                            className="px-2 py-0.5 rounded text-[11px] font-medium cursor-pointer shrink-0 hover:opacity-90"
                            style={{
                              background: selected ? 'var(--accent)' : 'var(--bg-elevated)',
                              color: selected ? '#fff' : 'var(--text-secondary)',
                              border: selected ? 'none' : '1px solid var(--border)',
                            }}
                          >
                            {selected ? '已选' : '选择'}
                          </button>
                        ) : (
                          <button
                            type="button"
                            onClick={() => loadDir(entry.path)}
                            className="p-1 rounded hover:bg-[var(--bg-active)] cursor-pointer shrink-0"
                            style={{ color: 'var(--text-muted)' }}
                            title="进入目录"
                          >
                            <ChevronRight size={13} />
                          </button>
                        )}
                      </div>
                    );
                  })
                )}
              </div>
            </div>
          )}

          <div>
            <label className="block text-[12px] font-semibold mb-1">显示名称（可选）</label>
            <input
              type="text"
              value={name}
              onChange={(e) => setName(e.target.value)}
              placeholder="留空自动使用目录名"
              className="w-full px-3 py-2 rounded-lg border text-[13px] outline-none"
              style={{ background: 'var(--bg-canvas)', borderColor: 'var(--border-strong)' }}
            />
          </div>

          {error && (
            <div className="px-3 py-2 rounded-lg text-[12px] bg-red-500/10 text-red-600">{error}</div>
          )}

          <div className="flex justify-end gap-2 pt-1">
            <button
              type="button"
              onClick={onClose}
              className="px-3.5 py-1.5 rounded-lg border text-[12.5px] cursor-pointer hover:bg-[var(--bg-hover)]"
              style={{ borderColor: 'var(--border-strong)' }}
            >
              取消
            </button>
            <button
              type="submit"
              disabled={submitting || !rootPath.trim()}
              className="px-4 py-1.5 rounded-lg text-[12.5px] font-medium text-white cursor-pointer disabled:opacity-55"
              style={{ background: 'var(--accent)' }}
            >
              {submitting ? '校验中...' : '添加项目'}
            </button>
          </div>
        </div>
      </form>
    </div>
  );
};

interface WorkspaceCleanupModalProps {
  repo: Repo;
  onCleaned: (deletedIds: string[]) => void;
  onClose: () => void;
}

export const WorkspaceCleanupModal: React.FC<WorkspaceCleanupModalProps> = ({
  repo,
  onCleaned,
  onClose,
}) => {
  const [loading, setLoading] = useState(true);
  const [items, setItems] = useState<WorkspaceCleanupItem[]>([]);
  const [selectedIds, setSelectedIds] = useState<Set<string>>(new Set());
  const [force, setForce] = useState(true);
  const [cleaning, setCleaning] = useState(false);
  const [error, setError] = useState<string | null>(null);

  useEffect(() => {
    const onKey = (e: KeyboardEvent) => {
      if (e.key === 'Escape') onClose();
    };
    window.addEventListener('keydown', onKey);
    return () => window.removeEventListener('keydown', onKey);
  }, [onClose]);

  useEffect(() => {
    let cancelled = false;
    setLoading(true);
    setError(null);
    api
      .listRepoWorkspaces(repo.id)
      .then((list) => {
        if (cancelled) return;
        setItems(list);
        // Pre-select idle worktrees (keep running/waiting unchecked by default for safety)
        const idleIds = new Set(list.filter((it) => it.status === 'idle').map((it) => it.worktree.id));
        setSelectedIds(idleIds);
      })
      .catch((err) => {
        if (!cancelled) setError(err.message || '加载工作区列表失败');
      })
      .finally(() => {
        if (!cancelled) setLoading(false);
      });
    return () => {
      cancelled = true;
    };
  }, [repo.id]);

  const toggleId = (id: string) => {
    setSelectedIds((prev) => {
      const next = new Set(prev);
      if (next.has(id)) next.delete(id);
      else next.add(id);
      return next;
    });
  };

  const handleSelectAllIdle = () => {
    setSelectedIds(new Set(items.filter((it) => it.status === 'idle').map((it) => it.worktree.id)));
  };

  const handleSelectAll = () => {
    if (selectedIds.size === items.length) {
      setSelectedIds(new Set());
    } else {
      setSelectedIds(new Set(items.map((it) => it.worktree.id)));
    }
  };

  const handleCleanup = async (pruneOnly = false) => {
    setCleaning(true);
    setError(null);
    try {
      const res = await api.cleanupRepoWorkspaces(repo.id, {
        worktreeIds: pruneOnly ? [] : Array.from(selectedIds),
        force,
        pruneOnly,
      });
      if (res.failed && res.failed.length > 0) {
        setError(`部分工作区清理失败：${res.failed.map((f) => `${f.name} (${f.error})`).join('；')}`);
        if (res.deletedIds.length > 0) {
          onCleaned(res.deletedIds);
          setItems((prev) => prev.filter((it) => !res.deletedIds.includes(it.worktree.id)));
          setSelectedIds((prev) => {
            const next = new Set(prev);
            res.deletedIds.forEach((id) => next.delete(id));
            return next;
          });
        }
      } else {
        onCleaned(res.deletedIds || []);
        onClose();
      }
    } catch (err: any) {
      setError(err.message || '清理工作区失败');
    } finally {
      setCleaning(false);
    }
  };

  return (
    <div
      className="fixed inset-0 z-50 flex items-center justify-center p-4 backdrop-blur-[2px]"
      style={{ background: 'var(--backdrop)' }}
      onMouseDown={onClose}
    >
      <div
        className="cove-pop w-full max-w-lg rounded-2xl overflow-hidden"
        style={{
          background: 'var(--bg-elevated)',
          boxShadow: 'var(--shadow-modal)',
        }}
        onMouseDown={(e) => e.stopPropagation()}
      >
        {/* Header */}
        <div
          className="px-5 py-3.5 flex items-center justify-between border-b"
          style={{ borderColor: 'var(--border)' }}
        >
          <div className="flex items-center gap-2 font-semibold text-[14.5px]">
            <Sparkles size={16} style={{ color: 'var(--accent)' }} />
            <span>清理工作区 · {repo.name}</span>
          </div>
          <button
            type="button"
            onClick={onClose}
            className="p-1 rounded-lg hover:bg-[var(--bg-hover)] cursor-pointer"
            style={{ color: 'var(--text-secondary)' }}
          >
            <X size={15} />
          </button>
        </div>

        {/* Body */}
        <div className="p-5 space-y-3.5">
          <div className="flex items-center justify-between gap-2 text-[12px]" style={{ color: 'var(--text-muted)' }}>
            <span>勾选要清理的隔离 Worktree（将停止会话、移除目录并执行 git worktree prune）</span>
          </div>

          {loading ? (
            <div className="py-10 flex items-center justify-center gap-2 text-[12.5px]" style={{ color: 'var(--text-muted)' }}>
              <Loader2 size={15} className="animate-spin" />
              <span>扫描工作区状态中...</span>
            </div>
          ) : items.length === 0 ? (
            <div
              className="py-8 px-4 rounded-xl border text-center space-y-2"
              style={{ background: 'var(--bg-surface)', borderColor: 'var(--border)' }}
            >
              <div
                className="w-9 h-9 rounded-full mx-auto flex items-center justify-center"
                style={{ background: 'rgba(16,185,129,0.14)', color: '#059669' }}
              >
                <Check size={18} />
              </div>
              <div className="text-[13px] font-semibold">当前没有可清理的隔离 Worktree</div>
              <div className="text-[11.5px]" style={{ color: 'var(--text-muted)' }}>
                你仍可执行一次 git worktree prune 清理残留的 Git 索引记录。
              </div>
            </div>
          ) : (
            <>
              <div className="flex items-center justify-between text-[11.5px]">
                <span style={{ color: 'var(--text-secondary)' }}>
                  共 {items.length} 个隔离工作区，已选 {selectedIds.size} 个
                </span>
                <div className="flex items-center gap-2">
                  <button
                    type="button"
                    onClick={handleSelectAllIdle}
                    className="cursor-pointer hover:underline"
                    style={{ color: 'var(--accent)' }}
                  >
                    仅选空闲
                  </button>
                  <span style={{ color: 'var(--border-strong)' }}>|</span>
                  <button
                    type="button"
                    onClick={handleSelectAll}
                    className="cursor-pointer hover:underline"
                    style={{ color: 'var(--text-secondary)' }}
                  >
                    {selectedIds.size === items.length ? '取消全选' : '全选'}
                  </button>
                </div>
              </div>

              <div className="max-h-[260px] overflow-y-auto space-y-1.5 pr-0.5">
                {items.map((it) => {
                  const checked = selectedIds.has(it.worktree.id);
                  const isRunning = it.status === 'running';
                  const isWaiting = it.status === 'waiting';
                  return (
                    <label
                      key={it.worktree.id}
                      className="p-3 rounded-xl border flex items-center justify-between gap-3 cursor-pointer transition-colors hover:border-[var(--accent)]"
                      style={{
                        background: checked ? 'var(--accent-soft)' : 'var(--bg-surface)',
                        borderColor: checked ? 'var(--accent)' : 'var(--border)',
                      }}
                    >
                      <div className="flex items-center gap-2.5 min-w-0">
                        <input
                          type="checkbox"
                          checked={checked}
                          onChange={() => toggleId(it.worktree.id)}
                          className="w-4 h-4 accent-[var(--accent)] shrink-0 cursor-pointer"
                        />
                        <div className="min-w-0">
                          <div className="flex items-center gap-1.5">
                            <GitBranch size={12} className="shrink-0 opacity-65" />
                            <span className="text-[12.5px] font-semibold truncate">{it.worktree.name}</span>
                            <span
                              className="text-[10px] font-medium px-1.5 py-0 rounded-full shrink-0"
                              style={{
                                background: isRunning
                                  ? 'rgba(16,185,129,0.14)'
                                  : isWaiting
                                    ? 'rgba(245,158,11,0.16)'
                                    : 'rgba(148,163,184,0.16)',
                                color: isRunning ? '#059669' : isWaiting ? '#d97706' : 'var(--text-muted)',
                              }}
                            >
                              {isRunning ? '运行中' : isWaiting ? '待确认' : '空闲'}
                            </span>
                          </div>
                          <div className="text-[11px] font-mono truncate mt-0.5" style={{ color: 'var(--text-muted)' }}>
                            {it.worktree.branch}
                          </div>
                        </div>
                      </div>

                      <div className="shrink-0 text-right">
                        {!it.existsOnDisk ? (
                          <span
                            className="text-[10.5px] px-2 py-0.5 rounded-full"
                            style={{ background: 'rgba(148,163,184,0.16)', color: 'var(--text-muted)' }}
                          >
                            目录已不存在
                          </span>
                        ) : it.changedFiles > 0 ? (
                          <span
                            className="text-[10.5px] font-medium px-2 py-0.5 rounded-full"
                            style={{ background: 'rgba(245,158,11,0.16)', color: '#d97706' }}
                          >
                            {it.changedFiles} 个未提交
                          </span>
                        ) : (
                          <span
                            className="text-[10.5px] font-medium px-2 py-0.5 rounded-full"
                            style={{ background: 'rgba(16,185,129,0.14)', color: '#059669' }}
                          >
                            干净
                          </span>
                        )}
                      </div>
                    </label>
                  );
                })}
              </div>

              <label className="inline-flex items-center gap-2 text-[12px] cursor-pointer" style={{ color: 'var(--text-secondary)' }}>
                <input
                  type="checkbox"
                  checked={force}
                  onChange={(e) => setForce(e.target.checked)}
                  className="w-3.5 h-3.5 accent-[var(--accent)]"
                />
                <span>含未提交修改时强制移除（git worktree remove --force）</span>
              </label>
            </>
          )}

          {error && (
            <div className="px-3 py-2 rounded-lg text-[12px] bg-red-500/10 text-red-600 break-words">{error}</div>
          )}

          <div className="flex items-center justify-between gap-2 pt-1">
            <button
              type="button"
              disabled={cleaning}
              onClick={() => handleCleanup(true)}
              className="px-3 py-1.5 rounded-lg border text-[12px] cursor-pointer hover:bg-[var(--bg-hover)] disabled:opacity-50"
              style={{ borderColor: 'var(--border-strong)', color: 'var(--text-secondary)' }}
              title="仅执行 git worktree prune 清理失效元数据"
            >
              仅整理 Git 索引
            </button>

            <div className="flex items-center gap-2">
              <button
                type="button"
                onClick={onClose}
                className="px-3.5 py-1.5 rounded-lg border text-[12.5px] cursor-pointer hover:bg-[var(--bg-hover)]"
                style={{ borderColor: 'var(--border-strong)' }}
              >
                取消
              </button>
              {items.length > 0 && (
                <button
                  type="button"
                  disabled={cleaning || selectedIds.size === 0}
                  onClick={() => handleCleanup(false)}
                  className="inline-flex items-center gap-1.5 px-4 py-1.5 rounded-lg text-[12.5px] font-medium text-white cursor-pointer disabled:opacity-50"
                  style={{ background: '#dc2626' }}
                >
                  {cleaning ? <Loader2 size={13} className="animate-spin" /> : <Trash2 size={13} />}
                  <span>{cleaning ? '清理中...' : `清理已选 (${selectedIds.size})`}</span>
                </button>
              )}
            </div>
          </div>
        </div>
      </div>
    </div>
  );
};
