import React, { useEffect, useState } from 'react';
import { Copy, Eye, EyeOff, Plus, Save, Trash2, X } from 'lucide-react';
import type {
  AdapterConfig,
  AdapterStatus,
  ConfigResponse,
  CoveConfig,
  PermissionMode,
  ThemeMode,
  ViewMode,
} from '../types';

interface SettingsModalProps {
  configRes: ConfigResponse;
  adapters: AdapterStatus[];
  onSaveConfig: (next: CoveConfig) => Promise<void>;
  onSaveAdapter: (ad: AdapterConfig) => Promise<void>;
  onCreateAdapter: (ad: AdapterConfig) => Promise<void>;
  onDeleteAdapter: (id: string) => Promise<void>;
  onClose: () => void;
}

interface EnvRow {
  key: string;
  value: string;
}

export const SettingsModal: React.FC<SettingsModalProps> = ({
  configRes,
  adapters,
  onSaveConfig,
  onSaveAdapter,
  onCreateAdapter,
  onDeleteAdapter,
  onClose,
}) => {
  const [tab, setTab] = useState<'general' | 'adapters'>('general');
  const [saving, setSaving] = useState(false);
  const [notice, setNotice] = useState<string | null>(null);

  // General form state
  const [viewMode, setViewMode] = useState<ViewMode>(configRes.config.defaultViewMode);
  const [defaultPermissionMode, setDefaultPermissionMode] = useState<PermissionMode>(
    configRes.config.defaultPermissionMode || 'bypassPermissions',
  );
  const [leadStrictOrchestration, setLeadStrictOrchestration] = useState<boolean>(
    configRes.config.leadStrictOrchestration ?? true,
  );
  const [leadAutoReport, setLeadAutoReport] = useState<boolean>(
    configRes.config.leadAutoReport ?? true,
  );
  const [theme, setTheme] = useState<ThemeMode>(configRes.config.theme);
  const [gitPath, setGitPath] = useState(configRes.config.gitPath);
  const [workspacesDir, setWorkspacesDir] = useState(configRes.config.workspacesDir);
  const [port, setPort] = useState(String(configRes.config.port));
  const [autoOpen, setAutoOpen] = useState(configRes.config.autoOpenBrowser);

  // Adapter editor state
  const [selectedId, setSelectedId] = useState<string>(adapters[0]?.id ?? 'trae');
  const [isCreatingNew, setIsCreatingNew] = useState(false);
  const [adId, setAdId] = useState('');
  const [adName, setAdName] = useState('');
  const [adKind, setAdKind] = useState('custom');
  const [adCommand, setAdCommand] = useState('');
  const [adArgs, setAdArgs] = useState('');
  const [adModels, setAdModels] = useState('');
  const [adDefaultModel, setAdDefaultModel] = useState('');
  const [envRows, setEnvRows] = useState<EnvRow[]>([]);
  const [showSecrets, setShowSecrets] = useState(false);

  const selectedAdapter = adapters.find((a) => a.id === selectedId);

  useEffect(() => {
    if (isCreatingNew) return;
    const ad = adapters.find((a) => a.id === selectedId) ?? adapters[0];
    if (!ad) return;
    setSelectedId(ad.id);
    setAdId(ad.id);
    setAdName(ad.name);
    setAdKind(ad.kind || 'custom');
    setAdCommand(ad.command);
    setAdArgs((ad.defaultArgs || []).join(' '));
    setAdModels((ad.models || []).join('\n'));
    setAdDefaultModel(ad.defaultModel || '');
    setEnvRows(
      Object.entries(ad.env || {}).map(([key, value]) => ({
        key,
        value,
      })),
    );
  }, [selectedId, adapters, isCreatingNew]);

  const flashNotice = (msg: string) => {
    setNotice(msg);
    setTimeout(() => setNotice(null), 2600);
  };

  const handleSaveGeneral = async (e: React.FormEvent) => {
    e.preventDefault();
    setSaving(true);
    try {
      const parsedPort = Math.max(0, Math.min(65535, Number.parseInt(port, 10) || 0));
      await onSaveConfig({
        ...configRes.config,
        defaultViewMode: viewMode,
        defaultPermissionMode,
        leadStrictOrchestration,
        leadAutoReport,
        theme,
        gitPath: gitPath.trim(),
        workspacesDir: workspacesDir.trim() || './data/workspaces',
        port: parsedPort,
        autoOpenBrowser: autoOpen,
      });
      flashNotice('常规设置已保存');
    } catch (err: any) {
      flashNotice(`保存失败: ${err.message}`);
    } finally {
      setSaving(false);
    }
  };

  const handleStartNew = (cloneFrom?: AdapterStatus) => {
    setIsCreatingNew(true);
    const suffix = Math.random().toString(36).slice(2, 6);
    if (cloneFrom) {
      setAdId(`${cloneFrom.id}-${suffix}`);
      setAdName(`${cloneFrom.name} (副本)`);
      setAdKind(cloneFrom.kind);
      setAdCommand(cloneFrom.command);
      setAdArgs((cloneFrom.defaultArgs || []).join(' '));
      setAdModels((cloneFrom.models || []).join('\n'));
      setAdDefaultModel(cloneFrom.defaultModel || '');
      setEnvRows(Object.entries(cloneFrom.env || {}).map(([key, value]) => ({ key, value })));
    } else {
      setAdId(`custom-${suffix}`);
      setAdName('自定义 CLI 预设');
      setAdKind('custom');
      setAdCommand('');
      setAdArgs('');
      setAdModels('');
      setAdDefaultModel('');
      setEnvRows([]);
    }
  };

  const handleSaveAdapterForm = async (e: React.FormEvent) => {
    e.preventDefault();
    setSaving(true);
    try {
      const envObj: Record<string, string> = {};
      for (const row of envRows) {
        const k = row.key.trim();
        if (k) envObj[k] = row.value;
      }
      const modelsList = adModels
        .split(/[\n,]/)
        .map((s) => s.trim())
        .filter(Boolean);
      const argsList = adArgs
        .split(/\s+/)
        .map((s) => s.trim())
        .filter(Boolean);

      const payload: AdapterConfig = {
        id: adId.trim(),
        name: adName.trim() || adId.trim(),
        kind: adKind,
        command: adCommand.trim(),
        defaultArgs: argsList,
        models: modelsList,
        defaultModel: adDefaultModel.trim() || modelsList[0] || '',
        env: envObj,
        builtin: !isCreatingNew && !!selectedAdapter?.builtin,
      };

      if (isCreatingNew) {
        await onCreateAdapter(payload);
        setIsCreatingNew(false);
        setSelectedId(payload.id);
        flashNotice(`已创建预设 ${payload.name}`);
      } else {
        await onSaveAdapter(payload);
        flashNotice(`已保存预设 ${payload.name}`);
      }
    } catch (err: any) {
      flashNotice(`保存失败: ${err.message}`);
    } finally {
      setSaving(false);
    }
  };

  const handleDeleteCurrentAdapter = async () => {
    if (!selectedAdapter || selectedAdapter.builtin) return;
    setSaving(true);
    try {
      await onDeleteAdapter(selectedAdapter.id);
      setSelectedId('trae');
      flashNotice('已删除自定义预设');
    } catch (err: any) {
      flashNotice(`删除失败: ${err.message}`);
    } finally {
      setSaving(false);
    }
  };

  const isSecretKey = (k: string) => /token|key|secret|password/i.test(k);

  return (
    <div
      className="fixed inset-0 z-50 flex items-center justify-center p-4"
      style={{ background: 'rgba(15, 23, 42, 0.44)' }}
      onMouseDown={onClose}
    >
      <div
        className="w-full max-w-4xl h-[82vh] rounded-2xl border flex flex-col overflow-hidden"
        style={{
          background: 'var(--bg-elevated)',
          borderColor: 'var(--border-strong)',
          boxShadow: 'var(--shadow-modal)',
        }}
        onMouseDown={(e) => e.stopPropagation()}
      >
        {/* Header */}
        <div
          className="px-5 py-3.5 flex items-center justify-between border-b shrink-0"
          style={{ borderColor: 'var(--border)' }}
        >
          <div className="flex items-center gap-4">
            <h3 className="text-[15px] font-semibold">设置</h3>
            <div
              className="inline-flex rounded-lg p-0.5 border"
              style={{ background: 'var(--bg-surface)', borderColor: 'var(--border)' }}
            >
              <button
                type="button"
                onClick={() => setTab('general')}
                className="px-3 py-1 rounded-md text-[12.5px] font-medium cursor-pointer transition-colors"
                style={{
                  background: tab === 'general' ? 'var(--bg-elevated)' : 'transparent',
                  color: tab === 'general' ? 'var(--text-primary)' : 'var(--text-secondary)',
                }}
              >
                常规
              </button>
              <button
                type="button"
                onClick={() => setTab('adapters')}
                className="px-3 py-1 rounded-md text-[12.5px] font-medium cursor-pointer transition-colors"
                style={{
                  background: tab === 'adapters' ? 'var(--bg-elevated)' : 'transparent',
                  color: tab === 'adapters' ? 'var(--text-primary)' : 'var(--text-secondary)',
                }}
              >
                CLI &amp; 模型预设
              </button>
            </div>
          </div>

          <div className="flex items-center gap-3">
            {notice && (
              <span
                className="text-[12px] px-2.5 py-0.5 rounded-full"
                style={{ background: 'var(--accent-soft)', color: 'var(--accent)' }}
              >
                {notice}
              </span>
            )}
            <button
              type="button"
              onClick={onClose}
              className="p-1.5 rounded-lg hover:bg-[var(--bg-hover)] cursor-pointer"
              style={{ color: 'var(--text-secondary)' }}
            >
              <X size={16} />
            </button>
          </div>
        </div>

        {/* Body */}
        {tab === 'general' ? (
          <form onSubmit={handleSaveGeneral} className="flex-1 overflow-y-auto p-6 space-y-5">
            <div className="grid grid-cols-1 md:grid-cols-2 gap-5">
              <div>
                <label className="block text-[12.5px] font-semibold mb-1.5">默认交互视图</label>
                <div className="grid grid-cols-2 gap-2">
                  {(['chat', 'terminal'] as ViewMode[]).map((m) => (
                    <button
                      key={m}
                      type="button"
                      onClick={() => setViewMode(m)}
                      className="px-3 py-2.5 rounded-lg border text-left cursor-pointer transition-colors"
                      style={{
                        background: viewMode === m ? 'var(--accent-soft)' : 'var(--bg-surface)',
                        borderColor: viewMode === m ? 'var(--accent)' : 'var(--border)',
                      }}
                    >
                      <div className="text-[13px] font-semibold">
                        {m === 'chat' ? 'Chat 视图' : '原始终端'}
                      </div>
                      <div className="text-[11px] mt-0.5" style={{ color: 'var(--text-muted)' }}>
                        {m === 'chat' ? '结构化对话与双屏对比' : '完整 ConPTY + xterm.js'}
                      </div>
                    </button>
                  ))}
                </div>
              </div>

              <div>
                <label className="block text-[12.5px] font-semibold mb-1.5">界面主题</label>
                <div className="grid grid-cols-2 gap-2">
                  {(['light', 'dark'] as ThemeMode[]).map((t) => (
                    <button
                      key={t}
                      type="button"
                      onClick={() => setTheme(t)}
                      className="px-3 py-2.5 rounded-lg border text-left cursor-pointer transition-colors"
                      style={{
                        background: theme === t ? 'var(--accent-soft)' : 'var(--bg-surface)',
                        borderColor: theme === t ? 'var(--accent)' : 'var(--border)',
                      }}
                    >
                      <div className="text-[13px] font-semibold">{t === 'light' ? '浅色主题' : '深色主题'}</div>
                      <div className="text-[11px] mt-0.5" style={{ color: 'var(--text-muted)' }}>
                        {t === 'light' ? '默认柔和冷灰 + 纯白画布' : '低眩光暗色控制台'}
                      </div>
                    </button>
                  ))}
                </div>
              </div>
            </div>

            <div className="grid grid-cols-1 md:grid-cols-2 gap-5">
              <div>
                <label className="block text-[12.5px] font-semibold mb-1.5">默认权限模式（新建会话与子 Worker）</label>
                <div className="grid grid-cols-2 gap-2">
                  {(
                    [
                      { value: 'bypassPermissions', label: '全部放行含 Bash', desc: '推荐：自动执行构建与测试命令' },
                      { value: 'acceptEdits', label: '允许改文件', desc: '放行编辑，拦截未授权命令' },
                      { value: 'default', label: '默认询问', desc: '遵循 CLI 默认确认策略' },
                      { value: 'plan', label: '只读规划', desc: '仅分析代码，不修改不执行' },
                    ] as { value: PermissionMode; label: string; desc: string }[]
                  ).map((opt) => (
                    <button
                      key={opt.value}
                      type="button"
                      onClick={() => setDefaultPermissionMode(opt.value)}
                      className="px-2.5 py-2 rounded-lg border text-left cursor-pointer transition-colors"
                      style={{
                        background: defaultPermissionMode === opt.value ? 'var(--accent-soft)' : 'var(--bg-surface)',
                        borderColor: defaultPermissionMode === opt.value ? 'var(--accent)' : 'var(--border)',
                      }}
                    >
                      <div className="text-[12.5px] font-semibold">{opt.label}</div>
                      <div className="text-[10.5px] mt-0.5 leading-snug" style={{ color: 'var(--text-muted)' }}>
                        {opt.desc}
                      </div>
                    </button>
                  ))}
                </div>
              </div>

              <div>
                <label className="block text-[12.5px] font-semibold mb-1.5">主控 Agent 编排护栏</label>
                <div
                  className="p-3 rounded-lg border space-y-3"
                  style={{ background: 'var(--bg-surface)', borderColor: 'var(--border)' }}
                >
                  <label className="inline-flex items-start gap-2.5 cursor-pointer text-[13px]">
                    <input
                      type="checkbox"
                      checked={leadStrictOrchestration}
                      onChange={(e) => setLeadStrictOrchestration(e.target.checked)}
                      className="w-4 h-4 mt-0.5 accent-[var(--accent)] shrink-0"
                    />
                    <span>
                      <span className="font-semibold block">主控严格编排模式 (Lead Strict Orchestration)</span>
                      <span className="text-[11.5px] block mt-0.5 leading-relaxed" style={{ color: 'var(--text-muted)' }}>
                        开启后，项目主控将在独立协调目录运行，并物理禁用 Edit / Write / NotebookEdit / Agent / Skill
                        工具，强制通过隔离 Git Worktree 子 Worker 异步执行开发与审查，绝不污染主仓库或阻塞对话。
                      </span>
                    </span>
                  </label>
                  <div className="border-t pt-2.5" style={{ borderColor: 'var(--border)' }}>
                    <label className="inline-flex items-start gap-2.5 cursor-pointer text-[13px]">
                      <input
                        type="checkbox"
                        checked={leadAutoReport}
                        onChange={(e) => setLeadAutoReport(e.target.checked)}
                        className="w-4 h-4 mt-0.5 accent-[var(--accent)] shrink-0"
                      />
                      <span>
                        <span className="font-semibold block">子 Worker 完成后自动唤醒主控汇报</span>
                        <span className="text-[11.5px] block mt-0.5 leading-relaxed" style={{ color: 'var(--text-muted)' }}>
                          子 Worker 完成或失败时自动向主控发送 [worker_done] 汇报；若主控正在与你对话，会自动排队等待当前轮次结束，绝不中断输入。
                        </span>
                      </span>
                    </label>
                  </div>
                </div>
              </div>
            </div>

            <div className="grid grid-cols-1 md:grid-cols-2 gap-4">
              <div>
                <label className="block text-[12.5px] font-semibold mb-1">自定义 git.exe 路径（可选）</label>
                <input
                  type="text"
                  value={gitPath}
                  onChange={(e) => setGitPath(e.target.value)}
                  placeholder="留空自动从 PATH 查找，或填 D:\PortableGit\bin\git.exe"
                  className="w-full px-3 py-2 rounded-lg border text-[12.5px] font-mono outline-none"
                  style={{ background: 'var(--bg-canvas)', borderColor: 'var(--border-strong)' }}
                />
              </div>

              <div>
                <label className="block text-[12.5px] font-semibold mb-1">Worktree 存放目录</label>
                <input
                  type="text"
                  value={workspacesDir}
                  onChange={(e) => setWorkspacesDir(e.target.value)}
                  placeholder="./data/workspaces"
                  className="w-full px-3 py-2 rounded-lg border text-[12.5px] font-mono outline-none"
                  style={{ background: 'var(--bg-canvas)', borderColor: 'var(--border-strong)' }}
                />
              </div>
            </div>

            <div className="grid grid-cols-1 md:grid-cols-2 gap-4">
              <div>
                <label className="block text-[12.5px] font-semibold mb-1">本机监听端口（下次启动生效）</label>
                <input
                  type="number"
                  min={0}
                  max={65535}
                  value={port}
                  onChange={(e) => setPort(e.target.value)}
                  className="w-full px-3 py-2 rounded-lg border text-[12.5px] font-mono outline-none"
                  style={{ background: 'var(--bg-canvas)', borderColor: 'var(--border-strong)' }}
                />
                <div className="text-[11px] mt-1" style={{ color: 'var(--text-muted)' }}>
                  0 表示自动分配空闲端口，始终仅绑定 127.0.0.1
                </div>
              </div>

              <div className="flex items-center pt-5">
                <label className="inline-flex items-center gap-2 cursor-pointer text-[13px]">
                  <input
                    type="checkbox"
                    checked={autoOpen}
                    onChange={(e) => setAutoOpen(e.target.checked)}
                    className="w-4 h-4 accent-[var(--accent)]"
                  />
                  <span>启动 cove.exe 时自动打开浏览器</span>
                </label>
              </div>
            </div>

            <div
              className="p-3.5 rounded-xl border text-[12px] space-y-1"
              style={{ background: 'var(--bg-surface)', borderColor: 'var(--border)' }}
            >
              <div className="font-semibold">绿色便携目录信息</div>
              <div className="font-mono break-all" style={{ color: 'var(--text-secondary)' }}>
                数据目录: {configRes.dataDir}
              </div>
              <div className="font-mono break-all" style={{ color: 'var(--text-secondary)' }}>
                配置文件: {configRes.configPath}
              </div>
              <div className="font-mono break-all" style={{ color: 'var(--text-secondary)' }}>
                Worktrees: {configRes.workspacesDir}
              </div>
            </div>

            <div className="flex justify-end">
              <button
                type="submit"
                disabled={saving}
                className="inline-flex items-center gap-1.5 px-4 py-2 rounded-lg text-[13px] font-medium text-white cursor-pointer disabled:opacity-60"
                style={{ background: 'var(--accent)' }}
              >
                <Save size={14} />
                <span>{saving ? '保存中...' : '保存常规设置'}</span>
              </button>
            </div>
          </form>
        ) : (
          <div className="flex-1 min-h-0 flex">
            {/* Left profile list */}
            <div
              className="w-[220px] shrink-0 border-r flex flex-col"
              style={{ background: 'var(--bg-surface)', borderColor: 'var(--border)' }}
            >
              <div className="flex-1 overflow-y-auto p-2 space-y-1">
                {adapters.map((ad) => {
                  const active = !isCreatingNew && ad.id === selectedId;
                  return (
                    <button
                      key={ad.id}
                      type="button"
                      onClick={() => {
                        setIsCreatingNew(false);
                        setSelectedId(ad.id);
                      }}
                      className="w-full text-left px-2.5 py-2 rounded-lg text-[12.5px] cursor-pointer transition-colors"
                      style={{
                        background: active ? 'var(--bg-active)' : 'transparent',
                        color: 'var(--text-primary)',
                      }}
                    >
                      <div className="font-medium truncate">{ad.name}</div>
                      <div className="flex items-center justify-between text-[10.5px] font-mono mt-0.5">
                        <span className="truncate" style={{ color: 'var(--text-muted)' }}>
                          {ad.id}
                        </span>
                        <span style={{ color: ad.available ? '#059669' : 'var(--text-muted)' }}>
                          {ad.available ? 'OK' : '未检出'}
                        </span>
                      </div>
                    </button>
                  );
                })}
              </div>
              <div className="p-2 border-t space-y-1.5" style={{ borderColor: 'var(--border)' }}>
                <button
                  type="button"
                  onClick={() => handleStartNew(selectedAdapter)}
                  className="w-full flex items-center justify-center gap-1.5 py-1.5 px-2 rounded-lg border text-[12px] cursor-pointer"
                  style={{ background: 'var(--bg-canvas)', borderColor: 'var(--border-strong)' }}
                >
                  <Copy size={12} />
                  <span>克隆当前预设</span>
                </button>
                <button
                  type="button"
                  onClick={() => handleStartNew()}
                  className="w-full flex items-center justify-center gap-1.5 py-1.5 px-2 rounded-lg text-[12px] text-white cursor-pointer"
                  style={{ background: 'var(--accent)' }}
                >
                  <Plus size={13} />
                  <span>新建自定义预设</span>
                </button>
              </div>
            </div>

            {/* Right profile editor */}
            <form onSubmit={handleSaveAdapterForm} className="flex-1 overflow-y-auto p-5 space-y-4">
              <div className="grid grid-cols-1 sm:grid-cols-3 gap-3">
                <div>
                  <label className="block text-[12px] font-semibold mb-1">预设 ID</label>
                  <input
                    type="text"
                    required
                    disabled={!isCreatingNew}
                    value={adId}
                    onChange={(e) => setAdId(e.target.value)}
                    className="w-full px-2.5 py-1.5 rounded-lg border text-[12.5px] font-mono outline-none disabled:opacity-60"
                    style={{ background: 'var(--bg-canvas)', borderColor: 'var(--border-strong)' }}
                  />
                </div>
                <div>
                  <label className="block text-[12px] font-semibold mb-1">显示名称</label>
                  <input
                    type="text"
                    required
                    value={adName}
                    onChange={(e) => setAdName(e.target.value)}
                    className="w-full px-2.5 py-1.5 rounded-lg border text-[12.5px] outline-none"
                    style={{ background: 'var(--bg-canvas)', borderColor: 'var(--border-strong)' }}
                  />
                </div>
                <div>
                  <label className="block text-[12px] font-semibold mb-1">CLI 协议类型</label>
                  <select
                    value={adKind}
                    onChange={(e) => setAdKind(e.target.value)}
                    className="w-full px-2.5 py-1.5 rounded-lg border text-[12.5px] outline-none"
                    style={{ background: 'var(--bg-canvas)', borderColor: 'var(--border-strong)' }}
                  >
                    <option value="trae">Trae 2.0 CLI</option>
                    <option value="claude">Claude Code</option>
                    <option value="claude-deepseek">Claude Code (DeepSeek/兼容网关)</option>
                    <option value="codex">Codex CLI</option>
                    <option value="gemini">Gemini CLI</option>
                    <option value="shell">PowerShell</option>
                    <option value="custom">自定义命令</option>
                  </select>
                </div>
              </div>

              <div className="grid grid-cols-1 sm:grid-cols-2 gap-3">
                <div>
                  <label className="block text-[12px] font-semibold mb-1">可执行命令 / 绝对路径</label>
                  <input
                    type="text"
                    required
                    value={adCommand}
                    onChange={(e) => setAdCommand(e.target.value)}
                    placeholder="例如 claude、trae-cli 或 D:\tools\agent.exe"
                    className="w-full px-2.5 py-1.5 rounded-lg border text-[12.5px] font-mono outline-none"
                    style={{ background: 'var(--bg-canvas)', borderColor: 'var(--border-strong)' }}
                  />
                </div>
                <div>
                  <label className="block text-[12px] font-semibold mb-1">默认附加参数（空格分隔）</label>
                  <input
                    type="text"
                    value={adArgs}
                    onChange={(e) => setAdArgs(e.target.value)}
                    placeholder="例如 interactive 或 --config-file ..."
                    className="w-full px-2.5 py-1.5 rounded-lg border text-[12.5px] font-mono outline-none"
                    style={{ background: 'var(--bg-canvas)', borderColor: 'var(--border-strong)' }}
                  />
                </div>
              </div>

              <div className="grid grid-cols-1 sm:grid-cols-2 gap-3">
                <div>
                  <label className="block text-[12px] font-semibold mb-1">可选模型列表（每行或逗号分隔）</label>
                  <textarea
                    rows={3}
                    value={adModels}
                    onChange={(e) => setAdModels(e.target.value)}
                    placeholder="doubao-seed-code&#10;deepseek-v3&#10;claude-sonnet-4"
                    className="w-full px-2.5 py-1.5 rounded-lg border text-[12px] font-mono outline-none resize-none"
                    style={{ background: 'var(--bg-canvas)', borderColor: 'var(--border-strong)' }}
                  />
                </div>
                <div>
                  <label className="block text-[12px] font-semibold mb-1">默认模型</label>
                  <input
                    type="text"
                    value={adDefaultModel}
                    onChange={(e) => setAdDefaultModel(e.target.value)}
                    placeholder="留空则取列表第一项"
                    className="w-full px-2.5 py-1.5 rounded-lg border text-[12.5px] font-mono outline-none"
                    style={{ background: 'var(--bg-canvas)', borderColor: 'var(--border-strong)' }}
                  />
                  {selectedAdapter?.resolvedPath && !isCreatingNew && (
                    <div className="mt-2 text-[11px] font-mono break-all" style={{ color: '#059669' }}>
                      已探测路径: {selectedAdapter.resolvedPath}
                    </div>
                  )}
                </div>
              </div>

              {/* Per-session environment variables */}
              <div>
                <div className="flex items-center justify-between mb-1.5">
                  <label className="text-[12px] font-semibold">
                    会话隔离环境变量（仅注入该预设子进程，不污染系统全局环境）
                  </label>
                  <div className="flex items-center gap-2">
                    <button
                      type="button"
                      onClick={() => setShowSecrets((v) => !v)}
                      className="inline-flex items-center gap-1 text-[11.5px] cursor-pointer"
                      style={{ color: 'var(--text-secondary)' }}
                    >
                      {showSecrets ? <EyeOff size={12} /> : <Eye size={12} />}
                      <span>{showSecrets ? '隐藏密钥' : '显示密钥'}</span>
                    </button>
                    <button
                      type="button"
                      onClick={() => setEnvRows((rows) => [...rows, { key: '', value: '' }])}
                      className="inline-flex items-center gap-1 px-2 py-0.5 rounded border text-[11.5px] cursor-pointer"
                      style={{ borderColor: 'var(--border-strong)' }}
                    >
                      <Plus size={11} />
                      <span>添加变量</span>
                    </button>
                  </div>
                </div>

                <div className="space-y-1.5">
                  {envRows.length === 0 ? (
                    <div
                      className="px-3 py-2 rounded-lg border text-[12px]"
                      style={{ borderColor: 'var(--border)', color: 'var(--text-muted)' }}
                    >
                      暂无自定义环境变量（可在此配置 ANTHROPIC_BASE_URL、ANTHROPIC_AUTH_TOKEN、HTTP_PROXY 等）
                    </div>
                  ) : (
                    envRows.map((row, idx) => (
                      <div key={idx} className="flex items-center gap-2">
                        <input
                          type="text"
                          value={row.key}
                          onChange={(e) =>
                            setEnvRows((prev) => prev.map((r, i) => (i === idx ? { ...r, key: e.target.value } : r)))
                          }
                          placeholder="KEY"
                          className="w-[42%] px-2.5 py-1.5 rounded-lg border text-[12px] font-mono outline-none"
                          style={{ background: 'var(--bg-canvas)', borderColor: 'var(--border-strong)' }}
                        />
                        <input
                          type={!showSecrets && isSecretKey(row.key) ? 'password' : 'text'}
                          value={row.value}
                          onChange={(e) =>
                            setEnvRows((prev) => prev.map((r, i) => (i === idx ? { ...r, value: e.target.value } : r)))
                          }
                          placeholder="VALUE"
                          className="flex-1 px-2.5 py-1.5 rounded-lg border text-[12px] font-mono outline-none"
                          style={{ background: 'var(--bg-canvas)', borderColor: 'var(--border-strong)' }}
                        />
                        <button
                          type="button"
                          onClick={() => setEnvRows((prev) => prev.filter((_, i) => i !== idx))}
                          className="p-1.5 rounded hover:text-red-500 cursor-pointer"
                          style={{ color: 'var(--text-muted)' }}
                        >
                          <Trash2 size={13} />
                        </button>
                      </div>
                    ))
                  )}
                </div>
              </div>

              <div className="flex items-center justify-between pt-2 border-t" style={{ borderColor: 'var(--border)' }}>
                {!isCreatingNew && selectedAdapter && !selectedAdapter.builtin ? (
                  <button
                    type="button"
                    onClick={handleDeleteCurrentAdapter}
                    className="inline-flex items-center gap-1.5 px-3 py-1.5 rounded-lg border text-[12.5px] text-red-600 cursor-pointer"
                    style={{ borderColor: 'rgba(220,38,38,0.35)' }}
                  >
                    <Trash2 size={13} />
                    <span>删除此预设</span>
                  </button>
                ) : (
                  <span />
                )}

                <button
                  type="submit"
                  disabled={saving}
                  className="inline-flex items-center gap-1.5 px-4 py-2 rounded-lg text-[13px] font-medium text-white cursor-pointer disabled:opacity-60"
                  style={{ background: 'var(--accent)' }}
                >
                  <Save size={14} />
                  <span>{isCreatingNew ? '创建预设' : '保存预设'}</span>
                </button>
              </div>
            </form>
          </div>
        )}
      </div>
    </div>
  );
};
