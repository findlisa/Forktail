import React, { useEffect, useState } from 'react';
import { FolderGit2, GitBranch, X } from 'lucide-react';
import { api } from '../api';
import type { Repo } from '../types';

interface AddRepoModalProps {
  onAdd: (rootPath: string, name?: string) => Promise<void>;
  onClose: () => void;
}

export const AddRepoModal: React.FC<AddRepoModalProps> = ({ onAdd, onClose }) => {
  const [rootPath, setRootPath] = useState('');
  const [name, setName] = useState('');
  const [submitting, setSubmitting] = useState(false);
  const [error, setError] = useState<string | null>(null);

  const handleSubmit = async (e: React.FormEvent) => {
    e.preventDefault();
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
      className="fixed inset-0 z-50 flex items-center justify-center p-4"
      style={{ background: 'rgba(15, 23, 42, 0.42)' }}
      onMouseDown={onClose}
    >
      <form
        onSubmit={handleSubmit}
        className="w-full max-w-md rounded-2xl border overflow-hidden"
        style={{
          background: 'var(--bg-elevated)',
          borderColor: 'var(--border-strong)',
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
            className="p-1 rounded hover:bg-[var(--bg-hover)] cursor-pointer"
          >
            <X size={15} />
          </button>
        </div>

        <div className="p-5 space-y-3.5">
          <div>
            <label className="block text-[12px] font-semibold mb-1">本地仓库根目录路径</label>
            <input
              type="text"
              required
              autoFocus
              value={rootPath}
              onChange={(e) => setRootPath(e.target.value)}
              placeholder="例如 D:\code\my-project"
              className="w-full px-3 py-2 rounded-lg border text-[13px] font-mono outline-none"
              style={{ background: 'var(--bg-canvas)', borderColor: 'var(--border-strong)' }}
            />
          </div>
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
              className="px-3.5 py-1.5 rounded-lg border text-[12.5px] cursor-pointer"
              style={{ borderColor: 'var(--border-strong)' }}
            >
              取消
            </button>
            <button
              type="submit"
              disabled={submitting}
              className="px-4 py-1.5 rounded-lg text-[12.5px] font-medium text-white cursor-pointer disabled:opacity-60"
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

interface NewWorktreeModalProps {
  repo: Repo;
  onCreate: (payload: { repoId: string; name: string; branch?: string; baseBranch?: string }) => Promise<void>;
  onClose: () => void;
}

export const NewWorktreeModal: React.FC<NewWorktreeModalProps> = ({ repo, onCreate, onClose }) => {
  const [name, setName] = useState('');
  const [branch, setBranch] = useState('');
  const [baseBranch, setBaseBranch] = useState(repo.defaultBranch || 'main');
  const [branches, setBranches] = useState<string[]>([repo.defaultBranch || 'main']);
  const [submitting, setSubmitting] = useState(false);
  const [error, setError] = useState<string | null>(null);

  useEffect(() => {
    api
      .listBranches(repo.id)
      .then((res) => {
        if (res.branches.length > 0) {
          setBranches(res.branches);
        }
        if (res.defaultBranch) {
          setBaseBranch(res.defaultBranch);
        }
      })
      .catch(() => {
        // fallback to repo defaultBranch
      });
  }, [repo.id]);

  const handleSubmit = async (e: React.FormEvent) => {
    e.preventDefault();
    setError(null);
    setSubmitting(true);
    try {
      await onCreate({
        repoId: repo.id,
        name: name.trim(),
        branch: branch.trim() || undefined,
        baseBranch: baseBranch.trim() || undefined,
      });
      onClose();
    } catch (err: any) {
      setError(err.message || '创建 Worktree 失败');
    } finally {
      setSubmitting(false);
    }
  };

  return (
    <div
      className="fixed inset-0 z-50 flex items-center justify-center p-4"
      style={{ background: 'rgba(15, 23, 42, 0.42)' }}
      onMouseDown={onClose}
    >
      <form
        onSubmit={handleSubmit}
        className="w-full max-w-md rounded-2xl border overflow-hidden"
        style={{
          background: 'var(--bg-elevated)',
          borderColor: 'var(--border-strong)',
          boxShadow: 'var(--shadow-modal)',
        }}
        onMouseDown={(e) => e.stopPropagation()}
      >
        <div
          className="px-5 py-3.5 flex items-center justify-between border-b"
          style={{ borderColor: 'var(--border)' }}
        >
          <div className="flex items-center gap-2 font-semibold text-[14.5px]">
            <GitBranch size={16} style={{ color: repo.color }} />
            <span>新建 Worktree · {repo.name}</span>
          </div>
          <button
            type="button"
            onClick={onClose}
            className="p-1 rounded hover:bg-[var(--bg-hover)] cursor-pointer"
          >
            <X size={15} />
          </button>
        </div>

        <div className="p-5 space-y-3.5">
          <div>
            <label className="block text-[12px] font-semibold mb-1">任务 / Worktree 名称</label>
            <input
              type="text"
              required
              autoFocus
              value={name}
              onChange={(e) => setName(e.target.value)}
              placeholder="例如 feat-login 或 fix-timeout"
              className="w-full px-3 py-2 rounded-lg border text-[13px] outline-none"
              style={{ background: 'var(--bg-canvas)', borderColor: 'var(--border-strong)' }}
            />
          </div>

          <div>
            <label className="block text-[12px] font-semibold mb-1">新分支名（可选）</label>
            <input
              type="text"
              value={branch}
              onChange={(e) => setBranch(e.target.value)}
              placeholder={name ? `默认 cove/${name.toLowerCase().replace(/[^a-z0-9]+/g, '-')}` : '默认 cove/<名称>'}
              className="w-full px-3 py-2 rounded-lg border text-[12.5px] font-mono outline-none"
              style={{ background: 'var(--bg-canvas)', borderColor: 'var(--border-strong)' }}
            />
          </div>

          <div>
            <label className="block text-[12px] font-semibold mb-1">基线分支</label>
            <select
              value={baseBranch}
              onChange={(e) => setBaseBranch(e.target.value)}
              className="w-full px-3 py-2 rounded-lg border text-[12.5px] font-mono outline-none"
              style={{ background: 'var(--bg-canvas)', borderColor: 'var(--border-strong)' }}
            >
              {branches.map((b) => (
                <option key={b} value={b}>
                  {b}
                </option>
              ))}
            </select>
          </div>

          {error && (
            <div className="px-3 py-2 rounded-lg text-[12px] bg-red-500/10 text-red-600">{error}</div>
          )}

          <div className="flex justify-end gap-2 pt-1">
            <button
              type="button"
              onClick={onClose}
              className="px-3.5 py-1.5 rounded-lg border text-[12.5px] cursor-pointer"
              style={{ borderColor: 'var(--border-strong)' }}
            >
              取消
            </button>
            <button
              type="submit"
              disabled={submitting}
              className="px-4 py-1.5 rounded-lg text-[12.5px] font-medium text-white cursor-pointer disabled:opacity-60"
              style={{ background: 'var(--accent)' }}
            >
              {submitting ? '创建中...' : '创建 Worktree'}
            </button>
          </div>
        </div>
      </form>
    </div>
  );
};
