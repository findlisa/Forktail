import React, { useState } from 'react';
import { Check, FolderOpen, Loader2, ShieldCheck } from 'lucide-react';
import { api } from '../api';
import { CoveLogo } from './CoveLogo';

interface FirstRunModalProps {
  initialDataDir: string;
  onCompleted: (newDataDir: string) => Promise<void> | void;
}

export const FirstRunModal: React.FC<FirstRunModalProps> = ({ initialDataDir, onCompleted }) => {
  const [dataDir, setDataDir] = useState(initialDataDir || 'D:\\cove');
  const [picking, setPicking] = useState(false);
  const [saving, setSaving] = useState(false);
  const [error, setError] = useState<string | null>(null);

  const handlePickFolder = async () => {
    setPicking(true);
    setError(null);
    try {
      const res = await api.pickFolder(dataDir);
      if (!res.cancelled && res.path) {
        setDataDir(res.path);
      }
    } catch (err: any) {
      setError(`打开文件夹选择器失败：${err.message}`);
    } finally {
      setPicking(false);
    }
  };

  const handleConfirm = async (e: React.FormEvent) => {
    e.preventDefault();
    const target = dataDir.trim();
    if (!target) {
      setError('请填写或选择 Cove 统一数据目录');
      return;
    }
    setSaving(true);
    setError(null);
    try {
      const res = await api.setDataDir(target, true);
      await onCompleted(res.dataDir);
    } catch (err: any) {
      setError(`设置目录失败：${err.message}`);
    } finally {
      setSaving(false);
    }
  };

  return (
    <div
      className="fixed inset-0 z-50 flex items-center justify-center p-4 backdrop-blur-[3px]"
      style={{ background: 'var(--backdrop)' }}
    >
      <div
        className="cove-pop w-full max-w-[540px] rounded-2xl overflow-hidden"
        style={{
          background: 'var(--bg-elevated)',
          boxShadow: 'var(--shadow-modal)',
        }}
      >
        <div className="px-6 pt-6 pb-4 border-b" style={{ borderColor: 'var(--border)' }}>
          <div className="flex items-center gap-3">
            <CoveLogo size={36} variant="app" />
            <div>
              <h2 className="text-[16px] font-semibold tracking-tight">欢迎使用 Cove 0.5 · 首次存储目录设置</h2>
              <p className="text-[12px] mt-0.5" style={{ color: 'var(--text-muted)' }}>
                所有生成内容与配置均统一存放在您指定的绿色目录中，零注册表、零 AppData 残留
              </p>
            </div>
          </div>
        </div>

        <form onSubmit={handleConfirm} className="p-6 space-y-5">
          <div className="space-y-2">
            <label className="block text-[12.5px] font-semibold">Cove 统一存放目录</label>
            <div className="flex items-center gap-2">
              <input
                type="text"
                value={dataDir}
                onChange={(e) => setDataDir(e.target.value)}
                placeholder="D:\cove"
                className="flex-1 px-3 py-2 rounded-xl border text-[13px] font-mono outline-none focus:border-[var(--accent)]"
                style={{ background: 'var(--bg-canvas)', borderColor: 'var(--border-strong)' }}
              />
              <button
                type="button"
                disabled={picking || saving}
                onClick={handlePickFolder}
                className="inline-flex items-center gap-1.5 px-3.5 py-2 rounded-xl border text-[12.5px] font-medium cursor-pointer hover:bg-[var(--bg-hover)] disabled:opacity-50 shrink-0"
                style={{ background: 'var(--bg-surface)', borderColor: 'var(--border-strong)' }}
              >
                {picking ? <Loader2 size={14} className="animate-spin" /> : <FolderOpen size={14} />}
                <span>选择目录</span>
              </button>
            </div>
            <div className="text-[11.5px]" style={{ color: 'var(--text-muted)' }}>
              默认路径为 <code className="font-mono">D:\cove</code>；后续也可随时在「设置 → 通知与系统」中更改。
            </div>
          </div>

          <div
            className="p-3.5 rounded-xl border space-y-1.5 text-[12px]"
            style={{ background: 'var(--bg-surface)', borderColor: 'var(--border)', color: 'var(--text-secondary)' }}
          >
            <div className="font-semibold flex items-center gap-1.5" style={{ color: 'var(--text-primary)' }}>
              <ShieldCheck size={14} style={{ color: 'var(--status-ok)' }} />
              <span>该目录将集中存放 Cove 的全部文件：</span>
            </div>
            <ul className="pl-5 list-disc space-y-0.5 text-[11.5px]" style={{ color: 'var(--text-muted)' }}>
              <li>
                <code className="font-mono">config.json</code> / <code className="font-mono">cove.db</code>（配置与会话数据库）
              </li>
              <li>
                <code className="font-mono">workspaces\</code>（子 Worker 的隔离 Git Worktree）
              </li>
              <li>
                <code className="font-mono">leads\</code> / <code className="font-mono">skills\</code>（主控交接记忆与内置/自定义 Skills）
              </li>
              <li>
                <code className="font-mono">logs\</code> / <code className="font-mono">attachments\</code> / <code className="font-mono">app-profile\</code>（日志、附件与桌面版缓存）
              </li>
            </ul>
          </div>

          {error && (
            <div
              className="px-3 py-2 rounded-lg text-[12px]"
              style={{ background: 'var(--status-err-bg)', color: 'var(--status-err)' }}
            >
              {error}
            </div>
          )}

          <div className="flex justify-end gap-2 pt-1">
            <button
              type="submit"
              disabled={saving}
              className="inline-flex items-center gap-1.5 px-5 py-2 rounded-[9px] text-[13px] font-medium cursor-pointer disabled:opacity-60 hover:opacity-90 transition-opacity"
              style={{ background: 'var(--ink-bg)', color: 'var(--ink-fg)' }}
            >
              {saving ? <Loader2 size={14} className="animate-spin" /> : <Check size={14} />}
              <span>{saving ? '正在初始化目录...' : '确认并进入工作台'}</span>
            </button>
          </div>
        </form>
      </div>
    </div>
  );
};
