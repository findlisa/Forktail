import React, { useEffect, useMemo, useRef, useState } from 'react';
import {
  BellRing,
  Check,
  Copy,
  Eye,
  EyeOff,
  FolderOpen,
  Palette,
  Plus,
  Power,
  RefreshCw,
  Save,
  ShieldCheck,
  Sparkles,
  TerminalSquare,
  Trash2,
  Upload,
  UserCircle,
  Volume2,
  X,
} from 'lucide-react';
import { api, getAdapterDisplayDefault, getAdapterModelInfos } from '../api';
import type {
  AccentPreset,
  AdapterConfig,
  AdapterStatus,
  ConfigResponse,
  CoveConfig,
  EffortLevel,
  FontPreset,
  PermissionMode,
  ThemeMode,
} from '../types';
import { AVATAR_PRESETS, DEFAULT_AVATAR_BY_ROLE, RoleAvatar, type AvatarRole } from './Avatar';
import { SkillsSettingsPanel } from './SkillsSettingsPanel';
import { playGentleChime } from '../sound';

interface SettingsModalProps {
  configRes: ConfigResponse;
  adapters: AdapterStatus[];
  onSaveConfig: (next: CoveConfig) => Promise<void>;
  onRelocateDataDir?: (nextDir: string) => Promise<void>;
  onReloadConfig?: () => Promise<void>;
  onSaveAdapter: (ad: AdapterConfig) => Promise<void>;
  onCreateAdapter: (ad: AdapterConfig) => Promise<void>;
  onDeleteAdapter: (id: string) => Promise<void>;
  onRefreshAdapterModels?: (id: string) => Promise<unknown>;
  onUploadAvatar?: (role: AvatarRole, file: File) => Promise<string>;
  onClose: () => void;
}

type SectionId = 'appearance' | 'identity' | 'orchestration' | 'adapters' | 'skills' | 'notifications';

interface EnvRow {
  key: string;
  value: string;
}

const ToggleSwitch: React.FC<{
  checked: boolean;
  disabled?: boolean;
  onChange: (next: boolean) => void;
}> = ({ checked, disabled, onChange }) => (
  <button
    type="button"
    role="switch"
    aria-checked={checked}
    disabled={disabled}
    onClick={() => onChange(!checked)}
    className="relative inline-flex h-[22px] w-[38px] shrink-0 items-center rounded-full transition-colors cursor-pointer disabled:opacity-50"
    style={{
      background: checked ? 'var(--accent)' : 'var(--border-strong)',
    }}
  >
    <span
      className="inline-block h-[16px] w-[16px] rounded-full bg-white shadow-sm transition-transform"
      style={{
        transform: checked ? 'translateX(19px)' : 'translateX(3px)',
      }}
    />
  </button>
);

const FONT_PRESET_OPTIONS: {
  id: FontPreset;
  label: string;
  badge?: string;
  desc: string;
  sample: string;
  previewFamily: string;
}[] = [
  {
    id: 'modern',
    label: '思源黑体 + Inter',
    badge: '推荐',
    desc: 'Inter Variable 英文数字 + 思源黑体中文，现代精致',
    sample: '清晰优雅的中文排版 · Cove 2026',
    previewFamily: '"Inter Variable", "Noto Sans SC", "Source Han Sans SC", "PingFang SC", sans-serif',
  },
  {
    id: 'clean',
    label: '等线清爽 + Inter',
    desc: 'Inter Variable + Windows 等线，线条轻盈柔和',
    sample: '轻盈克制的界面质感 · Cove 2026',
    previewFamily: '"Inter Variable", "DengXian", "Noto Sans SC", sans-serif',
  },
  {
    id: 'serif',
    label: '思源宋体 + Inter',
    desc: 'Inter Variable + 思源宋体，适合深度阅读与长回复',
    sample: '温润明晰的阅读体验 · Cove 2026',
    previewFamily: '"Inter Variable", "Noto Serif SC", "Source Han Serif SC", Georgia, serif',
  },
  {
    id: 'system',
    label: 'Windows 原生',
    desc: 'Segoe UI Variable + 微软雅黑，系统默认风格',
    sample: '经典原生系统观感 · Cove 2026',
    previewFamily: '"Segoe UI Variable Text", "Segoe UI", "Microsoft YaHei UI", sans-serif',
  },
];

const NAV_ITEMS: {
  id: SectionId;
  label: string;
  title: string;
  subtitle: string;
  Icon: React.FC<{ size?: number }>;
}[] = [
  {
    id: 'appearance',
    label: '外观与体验',
    title: '外观与体验',
    subtitle: '界面主题色彩与字体风格（点击即刻生效）',
    Icon: Palette,
  },
  {
    id: 'identity',
    label: '身份与头像',
    title: '身份与头像',
    subtitle: '自定义协调者名称与各角色头像（内置 SVG 或上传图片）',
    Icon: UserCircle,
  },
  {
    id: 'orchestration',
    label: '编排与权限',
    title: '编排与权限',
    subtitle: '配置多 Agent 派发护栏与新会话默认权限策略',
    Icon: ShieldCheck,
  },
  {
    id: 'adapters',
    label: 'CLI 与模型',
    title: 'CLI 与模型预设',
    subtitle: '管理本地 AI CLI 命令、实时模型探测与会话隔离环境变量',
    Icon: TerminalSquare,
  },
  {
    id: 'skills',
    label: 'Skills 与提示词',
    title: '内置 Skills 与主流 Agent 提示词',
    subtitle: '渐进式加载 Claude Code / Antigravity / 智谱 GLM 规范 Skills，支持自定义扩展',
    Icon: Sparkles,
  },
  {
    id: 'notifications',
    label: '通知与系统',
    title: '通知与系统环境',
    subtitle: 'AI 提问确认提醒、便携存储路径与本机服务端口',
    Icon: BellRing,
  },
];

export const SettingsModal: React.FC<SettingsModalProps> = ({
  configRes,
  adapters,
  onSaveConfig,
  onRelocateDataDir,
  onReloadConfig,
  onSaveAdapter,
  onCreateAdapter,
  onDeleteAdapter,
  onRefreshAdapterModels,
  onUploadAvatar,
  onClose,
}) => {
  const [section, setSection] = useState<SectionId>('appearance');
  const [saving, setSaving] = useState(false);
  const [notice, setNotice] = useState<string | null>(null);
  const [copiedPathKey, setCopiedPathKey] = useState<string | null>(null);

  // Synced config state
  const cfg = configRes.config;
  const [theme, setTheme] = useState<ThemeMode>(cfg.theme || 'light');
  const [fontPreset, setFontPreset] = useState<FontPreset>(cfg.fontPreset || 'modern');
  const [accentPreset, setAccentPreset] = useState<AccentPreset>(cfg.accentPreset || 'indigo');
  const [defaultPermissionMode, setDefaultPermissionMode] = useState<PermissionMode>(
    cfg.defaultPermissionMode || 'bypassPermissions',
  );
  const [leadStrictOrchestration, setLeadStrictOrchestration] = useState<boolean>(
    cfg.leadStrictOrchestration ?? true,
  );
  const [leadAutoReport, setLeadAutoReport] = useState<boolean>(cfg.leadAutoReport ?? true);
  const [responseLanguage, setResponseLanguage] = useState<'zh-CN' | 'auto' | 'en'>(
    cfg.responseLanguage || 'zh-CN',
  );
  const [workerModelStrategy, setWorkerModelStrategy] = useState<'inherit' | 'fixed' | 'smart'>(
    cfg.workerModelStrategy || 'inherit',
  );
  const [workerDefaultAdapterId, setWorkerDefaultAdapterId] = useState<string>(
    cfg.workerDefaultAdapterId || '',
  );
  const [workerDefaultModel, setWorkerDefaultModel] = useState<string>(cfg.workerDefaultModel || '');
  const [workerDefaultEffort, setWorkerDefaultEffort] = useState<'' | EffortLevel>(
    cfg.workerDefaultEffort || '',
  );
  const [workerDefaultContextWindow, setWorkerDefaultContextWindow] = useState<number>(
    cfg.workerDefaultContextWindow ?? 0,
  );
  const [workerDefaultPermissionMode, setWorkerDefaultPermissionMode] = useState<'' | PermissionMode>(
    cfg.workerDefaultPermissionMode || '',
  );
  const [showInactiveCLIs, setShowInactiveCLIs] = useState(false);
  const [refreshingWorkerModels, setRefreshingWorkerModels] = useState(false);
  const [relocatingDir, setRelocatingDir] = useState(false);
  const [leadDisplayName, setLeadDisplayName] = useState<string>(cfg.leadDisplayName || 'Lead');
  const [leadAvatar, setLeadAvatar] = useState<string>(cfg.leadAvatar || DEFAULT_AVATAR_BY_ROLE.lead);
  const [userAvatar, setUserAvatar] = useState<string>(cfg.userAvatar || DEFAULT_AVATAR_BY_ROLE.user);
  const [workerAvatar, setWorkerAvatar] = useState<string>(cfg.workerAvatar || DEFAULT_AVATAR_BY_ROLE.worker);
  const [notifyDesktop, setNotifyDesktop] = useState<boolean>(cfg.notifyDesktop ?? true);
  const [notifySound, setNotifySound] = useState<boolean>(cfg.notifySound ?? false);
  const [notifyWorkerDone, setNotifyWorkerDone] = useState<boolean>(cfg.notifyWorkerDone ?? false);
  const [gitPath, setGitPath] = useState(cfg.gitPath || '');
  const [workspacesDir, setWorkspacesDir] = useState(cfg.workspacesDir || './data/workspaces');
  const [port, setPort] = useState(String(cfg.port ?? 0));
  const [autoOpen, setAutoOpen] = useState(cfg.autoOpenBrowser ?? true);

  const [activeAvatarRole, setActiveAvatarRole] = useState<AvatarRole>('lead');
  const [uploadingAvatarRole, setUploadingAvatarRole] = useState<AvatarRole | null>(null);
  const avatarInputRef = useRef<HTMLInputElement>(null);
  const uploadTargetRoleRef = useRef<AvatarRole>('lead');
  const [notifPerm, setNotifPerm] = useState<string>(() =>
    typeof Notification !== 'undefined' ? Notification.permission : 'unsupported',
  );

  // Sorted adapters: available CLIs first for quick access
  const sortedAdapters = useMemo(() => {
    return [...adapters].sort((a, b) => {
      if (a.available !== b.available) return a.available ? -1 : 1;
      return a.name.localeCompare(b.name);
    });
  }, [adapters]);

  // Active (installed & non-shell) CLIs for Worker / task selection
  const activeWorkerAdapters = useMemo(() => {
    const avail = sortedAdapters.filter(
      (a) => a.kind !== 'shell' && (a.available || a.id === workerDefaultAdapterId),
    );
    return avail.length > 0 ? avail : sortedAdapters.filter((a) => a.kind !== 'shell');
  }, [sortedAdapters, workerDefaultAdapterId]);

  const selectedWorkerAdapter = useMemo(
    () =>
      adapters.find((a) => a.id === workerDefaultAdapterId) ||
      activeWorkerAdapters[0] ||
      sortedAdapters[0],
    [adapters, workerDefaultAdapterId, activeWorkerAdapters, sortedAdapters],
  );

  const workerModelOptions = useMemo(() => {
    const list = getAdapterModelInfos(selectedWorkerAdapter);
    if (workerDefaultModel && !list.some((m) => m.id === workerDefaultModel)) {
      list.push({ id: workerDefaultModel, source: 'custom' });
    }
    return list;
  }, [selectedWorkerAdapter, workerDefaultModel]);

  const inactiveAdapterCount = useMemo(
    () => sortedAdapters.filter((a) => !a.available).length,
    [sortedAdapters],
  );

  // Adapter editor state
  const [selectedId, setSelectedId] = useState<string>(() => sortedAdapters[0]?.id ?? 'claude');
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
  const [refreshingModels, setRefreshingModels] = useState(false);

  const selectedAdapter = adapters.find((a) => a.id === selectedId);
  const noticeTimerRef = useRef<number | null>(null);

  const flashNotice = (msg: string) => {
    setNotice(msg);
    if (noticeTimerRef.current) window.clearTimeout(noticeTimerRef.current);
    noticeTimerRef.current = window.setTimeout(() => setNotice(null), 2600);
  };

  useEffect(() => {
    const onKey = (e: KeyboardEvent) => {
      if (e.key === 'Escape') onClose();
    };
    window.addEventListener('keydown', onKey);
    return () => window.removeEventListener('keydown', onKey);
  }, [onClose]);

  useEffect(() => {
    if (isCreatingNew) return;
    const ad = adapters.find((a) => a.id === selectedId) ?? sortedAdapters[0];
    if (!ad) return;
    setSelectedId(ad.id);
    setAdId(ad.id);
    setAdName(ad.name);
    setAdKind(ad.kind || 'custom');
    setAdCommand(ad.command);
    setAdArgs((ad.defaultArgs || []).join(' '));
    setAdModels((ad.models || []).join('\n'));
    setAdDefaultModel(ad.defaultModel || '');
    setEnvRows(Object.entries(ad.env || {}).map(([key, value]) => ({ key, value })));
  }, [selectedId, adapters, sortedAdapters, isCreatingNew]);

  const buildCurrentConfig = (overrides?: Partial<CoveConfig>): CoveConfig => {
    const parsedPort = Math.max(0, Math.min(65535, Number.parseInt(port, 10) || 0));
    return {
      ...configRes.config,
      theme,
      fontPreset,
      defaultViewMode: 'chat',
      defaultPermissionMode,
      leadStrictOrchestration,
      leadAutoReport,
      responseLanguage,
      workerModelStrategy,
      workerDefaultAdapterId: workerDefaultAdapterId.trim(),
      workerDefaultModel: workerDefaultModel.trim(),
      workerDefaultEffort,
      workerDefaultContextWindow,
      workerDefaultPermissionMode,
      leadDisplayName: leadDisplayName.trim() || 'Lead',
      leadAvatar,
      userAvatar,
      workerAvatar,
      notifyDesktop,
      notifySound,
      notifyWorkerDone,
      gitPath: gitPath.trim(),
      workspacesDir: workspacesDir.trim() || './data/workspaces',
      port: parsedPort,
      autoOpenBrowser: autoOpen,
      ...overrides,
    };
  };

  const persistPatch = async (overrides: Partial<CoveConfig>, msg = '已生效') => {
    setSaving(true);
    try {
      await onSaveConfig(buildCurrentConfig(overrides));
      flashNotice(msg);
    } catch (err: any) {
      flashNotice(`保存失败: ${err.message}`);
    } finally {
      setSaving(false);
    }
  };

  const handleSaveSystemFields = async (e: React.FormEvent) => {
    e.preventDefault();
    await persistPatch({}, '系统路径与端口已保存');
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
        defaultModel: adDefaultModel.trim(),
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

  const handleStartGatewayTemplate = (kind: 'deepseek' | 'glm') => {
    setIsCreatingNew(true);
    const suffix = Math.random().toString(36).slice(2, 5);
    if (kind === 'deepseek') {
      setAdId(`claude-deepseek-${suffix}`);
      setAdName('Claude Code (DeepSeek 网关)');
      setAdKind('claude-deepseek');
      setAdCommand('claude');
      setAdArgs('');
      setAdModels('deepseek-chat\ndeepseek-reasoner');
      setAdDefaultModel('deepseek-chat');
      setEnvRows([
        { key: 'ANTHROPIC_BASE_URL', value: 'https://api.deepseek.com/anthropic' },
        { key: 'ANTHROPIC_AUTH_TOKEN', value: '' },
        { key: 'CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC', value: '1' },
      ]);
    } else {
      setAdId(`claude-glm-${suffix}`);
      setAdName('Claude Code (智谱 GLM 网关)');
      setAdKind('claude-deepseek');
      setAdCommand('claude');
      setAdArgs('');
      setAdModels('glm-4.7\nglm-4.5-air');
      setAdDefaultModel('glm-4.7');
      setEnvRows([
        { key: 'ANTHROPIC_BASE_URL', value: 'https://open.bigmodel.cn/api/anthropic' },
        { key: 'ANTHROPIC_AUTH_TOKEN', value: '' },
        { key: 'CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC', value: '1' },
      ]);
    }
  };

  const handlePickAndRelocateDataDir = async () => {
    if (relocatingDir) return;
    setRelocatingDir(true);
    try {
      const picked = await api.pickFolder(configRes.dataDir);
      if (picked.cancelled || !picked.path) return;
      if (onRelocateDataDir) {
        await onRelocateDataDir(picked.path);
      } else {
        await api.setDataDir(picked.path, true);
      }
      flashNotice(`数据目录已切换至 ${picked.path}`);
    } catch (err: any) {
      flashNotice(`切换目录失败: ${err.message}`);
    } finally {
      setRelocatingDir(false);
    }
  };

  const handleDeleteCurrentAdapter = async () => {
    if (!selectedAdapter || selectedAdapter.builtin) return;
    setSaving(true);
    try {
      await onDeleteAdapter(selectedAdapter.id);
      setSelectedId(sortedAdapters.find((a) => a.id !== selectedAdapter.id)?.id || 'claude');
      flashNotice('已删除自定义预设');
    } catch (err: any) {
      flashNotice(`删除失败: ${err.message}`);
    } finally {
      setSaving(false);
    }
  };

  const handleRefreshSelectedModels = async () => {
    if (!selectedAdapter || !onRefreshAdapterModels || refreshingModels) return;
    setRefreshingModels(true);
    try {
      await onRefreshAdapterModels(selectedAdapter.id);
      flashNotice(`已刷新 ${selectedAdapter.name} 模型列表`);
    } catch (err: any) {
      flashNotice(`获取模型失败: ${err.message}`);
    } finally {
      setRefreshingModels(false);
    }
  };

  const getRoleAvatarValue = (role: AvatarRole): string => {
    if (role === 'lead') return leadAvatar;
    if (role === 'user') return userAvatar;
    return workerAvatar;
  };

  const handleSelectAvatarPreset = async (role: AvatarRole, presetVal: string) => {
    if (role === 'lead') {
      setLeadAvatar(presetVal);
      await persistPatch({ leadAvatar: presetVal }, '头像已更新');
    } else if (role === 'user') {
      setUserAvatar(presetVal);
      await persistPatch({ userAvatar: presetVal }, '头像已更新');
    } else {
      setWorkerAvatar(presetVal);
      await persistPatch({ workerAvatar: presetVal }, '头像已更新');
    }
  };

  const handleTriggerAvatarUpload = (role: AvatarRole) => {
    uploadTargetRoleRef.current = role;
    setActiveAvatarRole(role);
    avatarInputRef.current?.click();
  };

  const handleAvatarFileSelected = async (e: React.ChangeEvent<HTMLInputElement>) => {
    const file = e.target.files?.[0];
    e.target.value = '';
    if (!file || !onUploadAvatar) return;
    const role = uploadTargetRoleRef.current;
    setUploadingAvatarRole(role);
    try {
      const url = await onUploadAvatar(role, file);
      if (role === 'lead') setLeadAvatar(url);
      else if (role === 'user') setUserAvatar(url);
      else setWorkerAvatar(url);
      flashNotice('自定义头像已上传并生效');
    } catch (err: any) {
      flashNotice(`头像上传失败: ${err.message}`);
    } finally {
      setUploadingAvatarRole(null);
    }
  };

  const handleToggleDesktopNotify = async (next: boolean) => {
    setNotifyDesktop(next);
    if (next && typeof Notification !== 'undefined' && Notification.permission === 'default') {
      try {
        const perm = await Notification.requestPermission();
        setNotifPerm(perm);
      } catch {
        // ignore
      }
    }
    await persistPatch({ notifyDesktop: next }, next ? '已开启桌面通知' : '已关闭桌面通知');
  };

  const handleCopyPath = async (key: string, val: string) => {
    try {
      await navigator.clipboard.writeText(val);
      setCopiedPathKey(key);
      window.setTimeout(() => setCopiedPathKey((k) => (k === key ? null : k)), 1600);
    } catch {
      flashNotice('复制失败');
    }
  };

  const isSecretKey = (k: string) => /token|key|secret|password/i.test(k);
  const activeNav = NAV_ITEMS.find((n) => n.id === section)!;

  return (
    <div
      className="fixed inset-0 z-50 flex items-center justify-center p-4 backdrop-blur-[2px]"
      style={{ background: 'var(--backdrop)' }}
      onMouseDown={onClose}
    >
      <div
        className="cove-pop w-full max-w-[900px] h-[82vh] max-h-[740px] rounded-2xl flex overflow-hidden"
        style={{
          background: 'var(--bg-canvas)',
          boxShadow: 'var(--shadow-modal)',
        }}
        onMouseDown={(e) => e.stopPropagation()}
      >
        {/* Left Navigation Column */}
        <nav
          className="w-[196px] shrink-0 border-r flex flex-col justify-between py-3.5 px-2.5 select-none"
          style={{ background: 'var(--bg-sidebar)', borderColor: 'var(--border)' }}
        >
          <div className="space-y-1">
            <div
              className="px-2.5 py-1.5 text-[11px] font-semibold uppercase tracking-wider"
              style={{ color: 'var(--text-muted)' }}
            >
              偏好设置
            </div>

            <div className="space-y-0.5">
              {NAV_ITEMS.map(({ id, label, Icon }) => {
                const active = section === id;
                return (
                  <button
                    key={id}
                    type="button"
                    onClick={() => setSection(id)}
                    className={`cove-row w-full flex items-center gap-2.5 px-2.5 py-1.5 rounded-[7px] text-[12.5px] cursor-pointer ${
                      active ? 'is-active font-medium' : 'font-normal'
                    }`}
                    style={{
                      color: active ? 'var(--text-primary)' : 'var(--text-secondary)',
                    }}
                  >
                    <Icon size={14.5} />
                    <span>{label}</span>
                  </button>
                );
              })}
            </div>
          </div>

          <div
            className="px-2.5 pt-3 border-t flex items-center justify-between text-[11px] font-mono"
            style={{ borderColor: 'var(--border)', color: 'var(--text-muted)' }}
          >
            <span>Cove v0.5</span>
            <span className="cove-kbd">ESC</span>
          </div>
        </nav>

        {/* Right Content Column */}
        <div className="flex-1 min-w-0 flex flex-col overflow-hidden">
          {/* Section Header */}
          <div
            className="h-12 px-6 border-b flex items-center justify-between gap-3 shrink-0"
            style={{ borderColor: 'var(--border)' }}
          >
            <div className="min-w-0 flex items-center gap-2.5">
              <div className="text-[14px] font-semibold tracking-tight">{activeNav.title}</div>
              <span className="hidden md:inline text-[12px] truncate" style={{ color: 'var(--text-muted)' }}>
                · {activeNav.subtitle}
              </span>
            </div>

            <div className="flex items-center gap-2.5 shrink-0">
              {notice && (
                <span
                  className="inline-flex items-center gap-1 text-[11.5px] font-medium px-2.5 py-0.5 rounded-full"
                  style={{ background: 'var(--accent-soft)', color: 'var(--accent)' }}
                >
                  <Check size={11.5} />
                  <span>{notice}</span>
                </span>
              )}
              <button
                type="button"
                onClick={onClose}
                className="cove-btn-ghost w-7 h-7 rounded-md inline-flex items-center justify-center cursor-pointer"
                style={{ color: 'var(--text-secondary)' }}
                title="关闭设置"
              >
                <X size={15} />
              </button>
            </div>
          </div>

          {/* Scrollable Body */}
          <div className="flex-1 min-h-0 overflow-y-auto px-6 py-5">
            {/* 1. 外观与体验 */}
            {section === 'appearance' && (
              <div className="space-y-6 max-w-[660px]">
                {/* Theme Cards with Mini UI Preview */}
                <div>
                  <div className="text-[12.5px] font-semibold mb-2.5">界面外观</div>
                  <div className="grid grid-cols-2 gap-3">
                    {(['light', 'dark'] as ThemeMode[]).map((t) => {
                      const active = theme === t;
                      const isLight = t === 'light';
                      return (
                        <button
                          key={t}
                          type="button"
                          onClick={() => {
                            setTheme(t);
                            persistPatch({ theme: t }, isLight ? '已切换浅色 · Porcelain' : '已切换深色 · Obsidian');
                          }}
                          className="p-2.5 rounded-xl text-left cursor-pointer transition-all hover:opacity-95"
                          style={{
                            background: 'var(--bg-surface)',
                            boxShadow: active ? 'inset 0 0 0 1.5px var(--accent)' : 'inset 0 0 0 1px var(--border)',
                          }}
                        >
                          {/* Mini preview window */}
                          <div
                            className="h-16 rounded-lg border mb-2 flex overflow-hidden"
                            style={{
                              background: isLight ? '#FFFFFF' : '#16171A',
                              borderColor: isLight ? 'rgba(24,24,27,0.08)' : 'rgba(255,255,255,0.08)',
                            }}
                          >
                            <div
                              className="w-1/3 p-1.5 space-y-1 border-r"
                              style={{
                                background: isLight ? '#F5F5F3' : '#111214',
                                borderColor: isLight ? 'rgba(24,24,27,0.06)' : 'rgba(255,255,255,0.06)',
                              }}
                            >
                              <div className="h-1.5 w-3/4 rounded-full" style={{ background: isLight ? '#D4D4D8' : '#3F3F46' }} />
                              <div
                                className="h-3 w-full rounded"
                                style={{
                                  background: isLight ? '#FFFFFF' : '#202228',
                                  boxShadow: isLight ? '0 1px 2px rgba(0,0,0,0.06)' : 'none',
                                }}
                              />
                              <div className="h-1.5 w-2/3 rounded-full" style={{ background: isLight ? '#E4E4E7' : '#27272A' }} />
                            </div>
                            <div className="flex-1 p-2 flex flex-col justify-between">
                              <div className="space-y-1">
                                <div className="h-1.5 w-2/3 rounded-full" style={{ background: isLight ? '#E4E4E7' : '#3F3F46' }} />
                                <div className="h-1.5 w-1/2 rounded-full" style={{ background: isLight ? '#F4F4F5' : '#27272A' }} />
                              </div>
                              <div
                                className="h-4 rounded-md border"
                                style={{
                                  background: isLight ? '#FFFFFF' : '#1E2025',
                                  borderColor: isLight ? 'rgba(24,24,27,0.08)' : 'rgba(255,255,255,0.08)',
                                }}
                              />
                            </div>
                          </div>
                          <div className="flex items-center justify-between">
                            <div>
                              <div className="text-[12.5px] font-medium" style={{ color: 'var(--text-primary)' }}>
                                {isLight ? '浅色 · Porcelain' : '深色 · Obsidian'}
                              </div>
                              <div className="text-[11px] mt-0.5" style={{ color: 'var(--text-muted)' }}>
                                {isLight ? '温润瓷白，适合日间长阅读' : '低眩光中性石墨黑，夜间护眼'}
                              </div>
                            </div>
                            {active && (
                              <span
                                className="w-5 h-5 rounded-full flex items-center justify-center text-white shrink-0"
                                style={{ background: 'var(--accent)' }}
                              >
                                <Check size={11.5} />
                              </span>
                            )}
                          </div>
                        </button>
                      );
                    })}
                  </div>
                </div>

                {/* Curated Accent Presets */}
                <div>
                  <div className="text-[12.5px] font-semibold mb-2.5">点缀色方案</div>
                  <div className="grid grid-cols-3 gap-2.5">
                    {(
                      [
                        { id: 'indigo' as AccentPreset, label: '海湾靛蓝', swatch: '#2F5CE0', desc: '经典深邃（推荐）' },
                        { id: 'teal' as AccentPreset, label: '沉静青瓷', swatch: '#0D7A71', desc: '清朗冷静' },
                        { id: 'clay' as AccentPreset, label: '温润陶釉', swatch: '#C05633', desc: '人文暖调' },
                      ] as const
                    ).map((acc) => {
                      const active = accentPreset === acc.id;
                      return (
                        <button
                          key={acc.id}
                          type="button"
                          onClick={() => {
                            setAccentPreset(acc.id);
                            persistPatch({ accentPreset: acc.id }, `已切换点缀色：${acc.label}`);
                          }}
                          className="p-2.5 rounded-xl flex items-center gap-2.5 text-left cursor-pointer transition-all hover:opacity-95"
                          style={{
                            background: 'var(--bg-surface)',
                            boxShadow: active ? 'inset 0 0 0 1.5px var(--accent)' : 'inset 0 0 0 1px var(--border)',
                          }}
                        >
                          <span
                            className="w-4 h-4 rounded-full shrink-0"
                            style={{ background: acc.swatch }}
                          />
                          <div className="min-w-0 flex-1">
                            <div className="text-[12px] font-medium truncate" style={{ color: 'var(--text-primary)' }}>
                              {acc.label}
                            </div>
                            <div className="text-[10.5px] truncate" style={{ color: 'var(--text-muted)' }}>
                              {acc.desc}
                            </div>
                          </div>
                        </button>
                      );
                    })}
                  </div>
                </div>

                {/* Font Preset Selector with Live CJK+Latin Sample */}
                <div>
                  <div className="flex items-center justify-between mb-2.5">
                    <div className="text-[12.5px] font-semibold">界面字体风格</div>
                    <span className="text-[11px]" style={{ color: 'var(--text-muted)' }}>
                      英文与数字内置 Inter Variable + JetBrains Mono
                    </span>
                  </div>
                  <div className="grid grid-cols-1 sm:grid-cols-2 gap-2.5">
                    {FONT_PRESET_OPTIONS.map((opt) => {
                      const active = fontPreset === opt.id;
                      return (
                        <button
                          key={opt.id}
                          type="button"
                          onClick={() => {
                            setFontPreset(opt.id);
                            persistPatch({ fontPreset: opt.id }, `已切换字体：${opt.label}`);
                          }}
                          className="p-3 rounded-xl text-left cursor-pointer transition-all hover:opacity-95"
                          style={{
                            background: active ? 'var(--accent-soft)' : 'var(--bg-surface)',
                            boxShadow: active ? 'inset 0 0 0 1.5px var(--accent-border)' : 'inset 0 0 0 1px var(--border)',
                          }}
                        >
                          <div className="flex items-center justify-between gap-2 mb-1.5">
                            <div className="flex items-center gap-1.5">
                              <span
                                className="text-[13px] font-semibold"
                                style={{ color: active ? 'var(--accent)' : 'var(--text-primary)' }}
                              >
                                {opt.label}
                              </span>
                              {opt.badge && (
                                <span
                                  className="text-[10px] font-medium px-1.5 py-0 rounded-full"
                                  style={{ background: 'var(--accent)', color: '#fff' }}
                                >
                                  {opt.badge}
                                </span>
                              )}
                            </div>
                            {active && <Check size={14} style={{ color: 'var(--accent)' }} />}
                          </div>
                          <div
                            className="text-[14px] px-2.5 py-1.5 rounded-lg mb-1.5 truncate"
                            style={{
                              fontFamily: opt.previewFamily,
                              background: 'var(--bg-canvas)',
                              boxShadow: 'inset 0 0 0 1px var(--border)',
                              color: 'var(--text-primary)',
                            }}
                          >
                            {opt.sample}
                          </div>
                          <div className="text-[11px] leading-snug" style={{ color: 'var(--text-muted)' }}>
                            {opt.desc}
                          </div>
                        </button>
                      );
                    })}
                  </div>
                </div>
              </div>
            )}

            {/* 2. 身份与头像 */}
            {section === 'identity' && (
              <div className="space-y-6 max-w-[660px]">
                <input
                  ref={avatarInputRef}
                  type="file"
                  accept="image/png,image/jpeg,image/webp,image/gif"
                  className="hidden"
                  onChange={handleAvatarFileSelected}
                />

                {/* Lead Display Name */}
                <div
                  className="p-4 rounded-xl border space-y-3"
                  style={{ background: 'var(--bg-surface)', borderColor: 'var(--border)' }}
                >
                  <div className="text-[13px] font-semibold">协调角色名称</div>
                  <div className="flex items-center gap-2">
                    <input
                      type="text"
                      maxLength={24}
                      value={leadDisplayName}
                      onChange={(e) => setLeadDisplayName(e.target.value)}
                      placeholder="Lead"
                      className="flex-1 px-3 py-1.5 rounded-lg border text-[13px] outline-none"
                      style={{ background: 'var(--bg-canvas)', borderColor: 'var(--border-strong)' }}
                    />
                    <button
                      type="button"
                      disabled={saving}
                      onClick={() =>
                        persistPatch({ leadDisplayName: leadDisplayName.trim() || 'Lead' }, '名称已保存')
                      }
                      className="inline-flex items-center gap-1.5 px-3.5 py-1.5 rounded-lg text-[12.5px] font-medium text-white cursor-pointer disabled:opacity-60"
                      style={{ background: 'var(--accent)' }}
                    >
                      <Save size={13} />
                      <span>保存</span>
                    </button>
                  </div>
                  <div className="flex items-center gap-1.5 flex-wrap">
                    <span className="text-[11.5px] mr-1" style={{ color: 'var(--text-muted)' }}>
                      快捷名称：
                    </span>
                    {['Lead', '指挥官', '总管', '架构师'].map((presetName) => {
                      const active = leadDisplayName.trim() === presetName;
                      return (
                        <button
                          key={presetName}
                          type="button"
                          onClick={() => {
                            setLeadDisplayName(presetName);
                            persistPatch({ leadDisplayName: presetName }, `已设为「${presetName}」`);
                          }}
                          className="px-2.5 py-0.5 rounded-full border text-[11.5px] cursor-pointer transition-colors hover:border-[var(--accent)]"
                          style={{
                            background: active ? 'var(--accent-soft)' : 'var(--bg-elevated)',
                            borderColor: active ? 'var(--accent)' : 'var(--border-strong)',
                            color: active ? 'var(--accent)' : 'var(--text-secondary)',
                          }}
                        >
                          {presetName}
                        </button>
                      );
                    })}
                  </div>
                </div>

                {/* Role Avatars */}
                <div className="space-y-3">
                  <div>
                    <div className="text-[13px] font-semibold">角色头像</div>
                    <div className="text-[11.5px] mt-0.5" style={{ color: 'var(--text-muted)' }}>
                      先选中下方角色卡片，再点击内置头像（即时生效）或上传自定义图片
                    </div>
                  </div>

                  <div className="grid grid-cols-1 sm:grid-cols-3 gap-2.5">
                    {(
                      [
                        { role: 'lead' as AvatarRole, label: leadDisplayName.trim() || 'Lead', sub: '项目协调者' },
                        { role: 'user' as AvatarRole, label: '我（用户）', sub: '聊天与侧栏底栏' },
                        { role: 'worker' as AvatarRole, label: '子 Worker', sub: '隔离执行节点' },
                      ] as const
                    ).map((item) => {
                      const selected = activeAvatarRole === item.role;
                      const val = getRoleAvatarValue(item.role);
                      const isUploading = uploadingAvatarRole === item.role;
                      return (
                        <div
                          key={item.role}
                          onClick={() => setActiveAvatarRole(item.role)}
                          className="p-3 rounded-xl border flex items-center gap-2.5 cursor-pointer transition-all"
                          style={{
                            background: selected ? 'var(--accent-soft)' : 'var(--bg-surface)',
                            borderColor: selected ? 'var(--accent)' : 'var(--border)',
                          }}
                        >
                          <RoleAvatar
                            value={val}
                            role={item.role}
                            size={40}
                            rounded={item.role === 'user' ? 'full' : 'xl'}
                            title={item.label}
                          />
                          <div className="min-w-0 flex-1">
                            <div className="text-[12.5px] font-semibold truncate">{item.label}</div>
                            <div className="text-[10.5px] truncate" style={{ color: 'var(--text-muted)' }}>
                              {item.sub}
                            </div>
                          </div>
                          {onUploadAvatar && (
                            <button
                              type="button"
                              disabled={isUploading}
                              onClick={(e) => {
                                e.stopPropagation();
                                handleTriggerAvatarUpload(item.role);
                              }}
                              className="p-1.5 rounded-lg border cursor-pointer hover:bg-[var(--bg-hover)] disabled:opacity-50 shrink-0"
                              style={{
                                background: 'var(--bg-elevated)',
                                borderColor: 'var(--border-strong)',
                                color: 'var(--text-secondary)',
                              }}
                              title="上传自定义图片 (PNG/JPG/WebP/GIF, ≤5MB)"
                            >
                              <Upload size={13} />
                            </button>
                          )}
                        </div>
                      );
                    })}
                  </div>

                  {/* 10 Built-in SVG Avatar Presets */}
                  <div
                    className="p-3.5 rounded-xl border"
                    style={{ background: 'var(--bg-surface)', borderColor: 'var(--border)' }}
                  >
                    <div className="text-[11.5px] font-medium mb-2.5" style={{ color: 'var(--text-secondary)' }}>
                      为「
                      {activeAvatarRole === 'lead'
                        ? leadDisplayName.trim() || 'Lead'
                        : activeAvatarRole === 'user'
                          ? '我（用户）'
                          : '子 Worker'}
                      」选择内置头像：
                    </div>
                    <div className="grid grid-cols-5 gap-2">
                      {AVATAR_PRESETS.map((preset) => {
                        const presetVal = `preset:${preset.id}`;
                        const active = getRoleAvatarValue(activeAvatarRole) === presetVal;
                        return (
                          <button
                            key={preset.id}
                            type="button"
                            onClick={() => handleSelectAvatarPreset(activeAvatarRole, presetVal)}
                            className="flex flex-col items-center gap-1.5 py-2 px-1 rounded-xl border cursor-pointer transition-all hover:border-[var(--accent)]"
                            style={{
                              background: active ? 'var(--accent-soft)' : 'var(--bg-elevated)',
                              borderColor: active ? 'var(--accent)' : 'var(--border)',
                            }}
                          >
                            <RoleAvatar
                              value={presetVal}
                              role={activeAvatarRole}
                              size={34}
                              rounded={activeAvatarRole === 'user' ? 'full' : 'lg'}
                            />
                            <span
                              className="text-[11px] font-medium"
                              style={{ color: active ? 'var(--accent)' : 'var(--text-secondary)' }}
                            >
                              {preset.label}
                            </span>
                          </button>
                        );
                      })}
                    </div>
                  </div>
                </div>
              </div>
            )}

            {/* 3. 编排与权限 */}
            {section === 'orchestration' && (
              <div className="space-y-6 max-w-[660px]">
                {/* Orchestration Toggles */}
                <div
                  className="rounded-xl border divide-y"
                  style={{
                    background: 'var(--bg-surface)',
                    borderColor: 'var(--border)',
                  }}
                >
                  <div className="p-4 flex items-start justify-between gap-4">
                    <div className="space-y-1">
                      <div className="text-[13px] font-semibold">
                        严格编排模式（Lead Strict Orchestration）
                      </div>
                      <div className="text-[12px] leading-relaxed" style={{ color: 'var(--text-muted)' }}>
                        开启后，{leadDisplayName.trim() || 'Lead'} 将在独立协调目录运行，并物理禁用
                        Edit / Write / NotebookEdit / Agent / Task / Skill
                        工具，强制通过隔离 Git Worktree 子 Worker 异步执行开发与审查，绝不污染主仓库。
                      </div>
                    </div>
                    <ToggleSwitch
                      checked={leadStrictOrchestration}
                      onChange={(v) => {
                        setLeadStrictOrchestration(v);
                        persistPatch({ leadStrictOrchestration: v }, v ? '已开启严格编排模式' : '已关闭严格编排模式');
                      }}
                    />
                  </div>

                  <div className="p-4 flex items-start justify-between gap-4" style={{ borderColor: 'var(--border)' }}>
                    <div className="space-y-1">
                      <div className="text-[13px] font-semibold">
                        子 Worker 完成后自动唤醒 {leadDisplayName.trim() || 'Lead'} 汇报
                      </div>
                      <div className="text-[12px] leading-relaxed" style={{ color: 'var(--text-muted)' }}>
                        子 Worker 完成或失败时自动发送 [worker_done] 汇报；若正在与你对话，会自动排队等待当前轮次结束，绝不中断输入。
                      </div>
                    </div>
                    <ToggleSwitch
                      checked={leadAutoReport}
                      onChange={(v) => {
                        setLeadAutoReport(v);
                        persistPatch({ leadAutoReport: v }, v ? '已开启自动唤醒汇报' : '已关闭自动唤醒汇报');
                      }}
                    />
                  </div>
                </div>

                {/* AI Reply & Dispatch Language */}
                <div>
                  <div className="text-[13px] font-semibold mb-1">AI 回复与子 Worker 派发语言</div>
                  <div className="text-[11.5px] mb-2.5" style={{ color: 'var(--text-muted)' }}>
                    默认强制简体中文，避免主控用英文派发 Worker 或中英混杂回复
                  </div>
                  <div className="grid grid-cols-1 sm:grid-cols-3 gap-2">
                    {(
                      [
                        { value: 'zh-CN', label: '简体中文（默认）', desc: '主控回复、派发指令与 Worker 输出统一中文' },
                        { value: 'auto', label: '跟随用户输入', desc: '自动匹配当前用户提问所使用的语言' },
                        { value: 'en', label: 'English', desc: '主控与子 Worker 统一使用英文沟通' },
                      ] as const
                    ).map((opt) => {
                      const active = responseLanguage === opt.value;
                      return (
                        <button
                          key={opt.value}
                          type="button"
                          onClick={() => {
                            setResponseLanguage(opt.value);
                            persistPatch({ responseLanguage: opt.value }, `语言已设为「${opt.label}」`);
                          }}
                          className="p-3 rounded-xl border text-left cursor-pointer transition-all hover:border-[var(--accent)]"
                          style={{
                            background: active ? 'var(--accent-soft)' : 'var(--bg-surface)',
                            borderColor: active ? 'var(--accent)' : 'var(--border)',
                          }}
                        >
                          <div className="flex items-center justify-between gap-1">
                            <span className="text-[12.5px] font-semibold">{opt.label}</span>
                            {active && <Check size={13} style={{ color: 'var(--accent)' }} />}
                          </div>
                          <div className="text-[11px] mt-1 leading-snug" style={{ color: 'var(--text-muted)' }}>
                            {opt.desc}
                          </div>
                        </button>
                      );
                    })}
                  </div>
                </div>

                {/* Worker Model Dispatch Strategy */}
                <div className="space-y-2.5">
                  <div>
                    <div className="text-[13px] font-semibold">子 Worker 模型分派策略</div>
                    <div className="text-[11.5px] mt-0.5" style={{ color: 'var(--text-muted)' }}>
                      决定主控派发子 Worker 时默认采用哪种 CLI 与模型
                    </div>
                  </div>
                  <div className="grid grid-cols-1 sm:grid-cols-3 gap-2">
                    {(
                      [
                        { value: 'inherit', label: '跟随主控（默认）', desc: '完整继承主控当前 CLI、模型、上下文窗口、推理强度与权限' },
                        { value: 'fixed', label: '独立指定 Worker 参数', desc: '主控用强模型规划，子 Worker 按下方选定的引擎、模型与参数运行' },
                        { value: 'smart', label: '智能按复杂度路由', desc: '向主控注入本机可用 CLI/模型清单，按任务难度自主选型' },
                      ] as const
                    ).map((opt) => {
                      const active = workerModelStrategy === opt.value;
                      return (
                        <button
                          key={opt.value}
                          type="button"
                          onClick={() => {
                            setWorkerModelStrategy(opt.value);
                            persistPatch({ workerModelStrategy: opt.value }, `子 Worker 策略已设为「${opt.label}」`);
                          }}
                          className="p-3 rounded-xl border text-left cursor-pointer transition-all hover:border-[var(--accent)]"
                          style={{
                            background: active ? 'var(--accent-soft)' : 'var(--bg-surface)',
                            borderColor: active ? 'var(--accent)' : 'var(--border)',
                          }}
                        >
                          <div className="flex items-center justify-between gap-1">
                            <span className="text-[12.5px] font-semibold">{opt.label}</span>
                            {active && <Check size={13} style={{ color: 'var(--accent)' }} />}
                          </div>
                          <div className="text-[11px] mt-1 leading-snug" style={{ color: 'var(--text-muted)' }}>
                            {opt.desc}
                          </div>
                        </button>
                      );
                    })}
                  </div>

                  {workerModelStrategy === 'fixed' && (
                    <div
                      className="p-4 rounded-xl border space-y-4"
                      style={{ background: 'var(--bg-surface)', borderColor: 'var(--border)' }}
                    >
                      {/* Row 1: Selectable CLI Engine Pills */}
                      <div>
                        <div className="text-[11.5px] font-semibold mb-1.5" style={{ color: 'var(--text-secondary)' }}>
                          1. 默认 Worker CLI 引擎（仅展示本机已就绪 CLI）
                        </div>
                        <div className="flex flex-wrap gap-1.5">
                          <button
                            type="button"
                            onClick={() => {
                              setWorkerDefaultAdapterId('');
                              setWorkerDefaultModel('');
                              persistPatch(
                                {
                                  workerModelStrategy: 'fixed',
                                  workerDefaultAdapterId: '',
                                  workerDefaultModel: '',
                                },
                                'Worker 引擎已设为跟随主控',
                              );
                            }}
                            className="px-2.5 py-1 rounded-lg border text-[12px] font-medium cursor-pointer transition-colors"
                            style={{
                              background: workerDefaultAdapterId === '' ? 'var(--accent-soft)' : 'var(--bg-elevated)',
                              borderColor: workerDefaultAdapterId === '' ? 'var(--accent)' : 'var(--border-strong)',
                              color: workerDefaultAdapterId === '' ? 'var(--accent)' : 'var(--text-primary)',
                            }}
                          >
                            跟随主控引擎
                          </button>
                          {activeWorkerAdapters.map((a) => {
                            const active = workerDefaultAdapterId === a.id;
                            return (
                              <button
                                key={a.id}
                                type="button"
                                onClick={() => {
                                  setWorkerDefaultAdapterId(a.id);
                                  const nextModel = a.defaultModel || '';
                                  setWorkerDefaultModel(nextModel);
                                  persistPatch(
                                    {
                                      workerModelStrategy: 'fixed',
                                      workerDefaultAdapterId: a.id,
                                      workerDefaultModel: nextModel,
                                    },
                                    `默认 Worker 引擎已设为 ${a.name}`,
                                  );
                                }}
                                className="inline-flex items-center gap-1.5 px-2.5 py-1 rounded-lg border text-[12px] font-medium cursor-pointer transition-colors"
                                style={{
                                  background: active ? 'var(--accent-soft)' : 'var(--bg-elevated)',
                                  borderColor: active ? 'var(--accent)' : 'var(--border-strong)',
                                  color: active ? 'var(--accent)' : 'var(--text-primary)',
                                }}
                              >
                                <span
                                  className="w-1.5 h-1.5 rounded-full shrink-0"
                                  style={{ background: a.available ? '#10b981' : '#94a3b8' }}
                                />
                                <span>{a.name}</span>
                              </button>
                            );
                          })}
                        </div>
                      </div>

                      {/* Row 2: Selectable Model Dropdown + Refresh */}
                      <div>
                        <div className="flex items-center justify-between gap-2 mb-1.5">
                          <span className="text-[11.5px] font-semibold" style={{ color: 'var(--text-secondary)' }}>
                            2. 默认 Worker 模型（{selectedWorkerAdapter?.name || '跟随主控'}）
                          </span>
                          {onRefreshAdapterModels && selectedWorkerAdapter && selectedWorkerAdapter.kind !== 'shell' && (
                            <button
                              type="button"
                              disabled={refreshingWorkerModels}
                              onClick={async () => {
                                setRefreshingWorkerModels(true);
                                try {
                                  await onRefreshAdapterModels(selectedWorkerAdapter.id);
                                  flashNotice(`已刷新 ${selectedWorkerAdapter.name} 模型列表`);
                                } catch (err: any) {
                                  flashNotice(`刷新失败: ${err.message}`);
                                } finally {
                                  setRefreshingWorkerModels(false);
                                }
                              }}
                              className="inline-flex items-center gap-1 text-[11px] px-2 py-0.5 rounded border cursor-pointer hover:bg-[var(--bg-hover)] disabled:opacity-50"
                              style={{ borderColor: 'var(--border-strong)', color: 'var(--text-secondary)' }}
                            >
                              <RefreshCw size={10.5} className={refreshingWorkerModels ? 'animate-spin' : ''} />
                              <span>刷新可选模型</span>
                            </button>
                          )}
                        </div>
                        <select
                          value={workerDefaultModel}
                          onChange={(e) => {
                            const val = e.target.value;
                            setWorkerDefaultModel(val);
                            persistPatch(
                              {
                                workerModelStrategy: 'fixed',
                                workerDefaultModel: val,
                              },
                              val ? `默认 Worker 模型已设为 ${val}` : 'Worker 模型已设为跟随 CLI 默认',
                            );
                          }}
                          className="w-full px-3 py-1.5 rounded-lg border text-[12.5px] font-mono outline-none cursor-pointer"
                          style={{ background: 'var(--bg-canvas)', borderColor: 'var(--border-strong)' }}
                        >
                          <option value="">
                            {getAdapterDisplayDefault(selectedWorkerAdapter)
                              ? `跟随该 CLI 默认模型 (${getAdapterDisplayDefault(selectedWorkerAdapter)})`
                              : workerDefaultAdapterId === ''
                                ? '跟随主控当前模型'
                                : '跟随该 CLI 默认模型'}
                          </option>
                          {workerModelOptions.map((m) => (
                            <option key={m.id} value={m.id}>
                              {m.id}
                              {m.contextWindow ? ` (${Math.round(m.contextWindow / 1000)}K)` : ''}
                            </option>
                          ))}
                        </select>
                      </div>

                      {/* Row 3: Selectable Context Window & Effort */}
                      <div className="grid grid-cols-1 sm:grid-cols-2 gap-3.5">
                        <div>
                          <div className="text-[11.5px] font-semibold mb-1.5" style={{ color: 'var(--text-secondary)' }}>
                            3. 上下文窗口大小
                          </div>
                          <div className="flex flex-wrap gap-1.5">
                            {(
                              [
                                { value: 0, label: '跟随主控' },
                                { value: 64_000, label: '64K' },
                                { value: 128_000, label: '128K' },
                                { value: 200_000, label: '200K' },
                                { value: 1_000_000, label: '1M' },
                                { value: -1, label: '自动' },
                              ] as const
                            ).map((cw) => {
                              const active = workerDefaultContextWindow === cw.value;
                              return (
                                <button
                                  key={cw.value}
                                  type="button"
                                  onClick={() => {
                                    setWorkerDefaultContextWindow(cw.value);
                                    persistPatch(
                                      { workerDefaultContextWindow: cw.value },
                                      `Worker 上下文窗口已设为「${cw.label}」`,
                                    );
                                  }}
                                  className="px-2.5 py-1 rounded-lg border text-[11.5px] font-mono font-medium cursor-pointer transition-colors"
                                  style={{
                                    background: active ? 'var(--accent-soft)' : 'var(--bg-elevated)',
                                    borderColor: active ? 'var(--accent)' : 'var(--border-strong)',
                                    color: active ? 'var(--accent)' : 'var(--text-primary)',
                                  }}
                                >
                                  {cw.label}
                                </button>
                              );
                            })}
                          </div>
                        </div>

                        <div>
                          <div className="text-[11.5px] font-semibold mb-1.5" style={{ color: 'var(--text-secondary)' }}>
                            4. 推理思考强度
                          </div>
                          <div className="flex flex-wrap gap-1.5">
                            {(
                              [
                                { value: '' as const, label: '跟随主控' },
                                { value: 'low' as const, label: '低 (Low)' },
                                { value: 'medium' as const, label: '中 (Medium)' },
                                { value: 'high' as const, label: '高 (High)' },
                              ]
                            ).map((ef) => {
                              const active = workerDefaultEffort === ef.value;
                              return (
                                <button
                                  key={ef.value || 'inherit'}
                                  type="button"
                                  onClick={() => {
                                    setWorkerDefaultEffort(ef.value);
                                    persistPatch(
                                      { workerDefaultEffort: ef.value },
                                      `Worker 推理强度已设为「${ef.label}」`,
                                    );
                                  }}
                                  className="px-2.5 py-1 rounded-lg border text-[11.5px] font-medium cursor-pointer transition-colors"
                                  style={{
                                    background: active ? 'var(--accent-soft)' : 'var(--bg-elevated)',
                                    borderColor: active ? 'var(--accent)' : 'var(--border-strong)',
                                    color: active ? 'var(--accent)' : 'var(--text-primary)',
                                  }}
                                >
                                  {ef.label}
                                </button>
                              );
                            })}
                          </div>
                        </div>
                      </div>

                      {/* Row 4: Selectable Worker Permission Mode */}
                      <div>
                        <div className="text-[11.5px] font-semibold mb-1.5" style={{ color: 'var(--text-secondary)' }}>
                          5. 子 Worker 权限模式
                        </div>
                        <div className="flex flex-wrap gap-1.5">
                          {(
                            [
                              { value: '' as const, label: '跟随主控' },
                              { value: 'bypassPermissions' as const, label: '全部放行含 Bash' },
                              { value: 'acceptEdits' as const, label: '允许改文件' },
                              { value: 'default' as const, label: '默认询问' },
                              { value: 'plan' as const, label: '只读规划' },
                            ]
                          ).map((pm) => {
                            const active = workerDefaultPermissionMode === pm.value;
                            return (
                              <button
                                key={pm.value || 'inherit'}
                                type="button"
                                onClick={() => {
                                  setWorkerDefaultPermissionMode(pm.value);
                                  persistPatch(
                                    { workerDefaultPermissionMode: pm.value },
                                    `Worker 权限已设为「${pm.label}」`,
                                  );
                                }}
                                className="px-2.5 py-1 rounded-lg border text-[11.5px] font-medium cursor-pointer transition-colors"
                                style={{
                                  background: active ? 'var(--accent-soft)' : 'var(--bg-elevated)',
                                  borderColor: active ? 'var(--accent)' : 'var(--border-strong)',
                                  color: active ? 'var(--accent)' : 'var(--text-primary)',
                                }}
                              >
                                {pm.label}
                              </button>
                            );
                          })}
                        </div>
                      </div>
                    </div>
                  )}
                </div>

                {/* Default Permission Mode */}
                <div>
                  <div className="text-[13px] font-semibold mb-1">默认权限模式（新建会话与子 Worker）</div>
                  <div className="text-[11.5px] mb-3" style={{ color: 'var(--text-muted)' }}>
                    每个会话仍可在输入框底部独立调整权限策略
                  </div>
                  <div className="grid grid-cols-1 sm:grid-cols-2 gap-2.5">
                    {(
                      [
                        {
                          value: 'bypassPermissions',
                          label: '全部放行含 Bash',
                          badge: '推荐',
                          desc: '自动执行构建、测试与文件修改，无需反复手动放行',
                        },
                        {
                          value: 'acceptEdits',
                          label: '允许改文件',
                          desc: '自动放行文件编辑，执行 Shell 命令时拦截并提醒确认',
                        },
                        {
                          value: 'default',
                          label: '默认询问',
                          desc: '完全遵循对应 CLI 自身默认的交互确认策略',
                        },
                        {
                          value: 'plan',
                          label: '只读规划',
                          desc: '仅阅读与分析代码，禁止修改文件或执行命令',
                        },
                      ] as { value: PermissionMode; label: string; badge?: string; desc: string }[]
                    ).map((opt) => {
                      const active = defaultPermissionMode === opt.value;
                      return (
                        <button
                          key={opt.value}
                          type="button"
                          onClick={() => {
                            setDefaultPermissionMode(opt.value);
                            persistPatch({ defaultPermissionMode: opt.value }, `默认权限已设为「${opt.label}」`);
                          }}
                          className="p-3.5 rounded-xl border text-left cursor-pointer transition-all hover:border-[var(--accent)]"
                          style={{
                            background: active ? 'var(--accent-soft)' : 'var(--bg-surface)',
                            borderColor: active ? 'var(--accent)' : 'var(--border)',
                          }}
                        >
                          <div className="flex items-center justify-between gap-2">
                            <div className="flex items-center gap-1.5">
                              <span className="text-[13px] font-semibold">{opt.label}</span>
                              {opt.badge && (
                                <span
                                  className="text-[10px] font-medium px-1.5 py-0 rounded-full text-white"
                                  style={{ background: 'var(--accent)' }}
                                >
                                  {opt.badge}
                                </span>
                              )}
                            </div>
                            {active && <Check size={14} style={{ color: 'var(--accent)' }} />}
                          </div>
                          <div className="text-[11.5px] mt-1 leading-relaxed" style={{ color: 'var(--text-muted)' }}>
                            {opt.desc}
                          </div>
                        </button>
                      );
                    })}
                  </div>
                </div>
              </div>
            )}

            {/* 4. CLI 与模型 */}
            {section === 'adapters' && (
              <div className="space-y-4">
                {/* Horizontal Scrollable CLI Pills (active CLIs shown by default; inactive collapsed) */}
                <div className="flex items-center gap-1.5 flex-wrap pb-1">
                  {sortedAdapters
                    .filter((ad) => ad.available || showInactiveCLIs || (!isCreatingNew && ad.id === selectedId))
                    .map((ad) => {
                      const active = !isCreatingNew && ad.id === selectedId;
                      return (
                        <button
                          key={ad.id}
                          type="button"
                          onClick={() => {
                            setIsCreatingNew(false);
                            setSelectedId(ad.id);
                          }}
                          className="inline-flex items-center gap-1.5 px-3 py-1.5 rounded-full border text-[12px] font-medium cursor-pointer transition-all"
                          style={{
                            background: active ? 'var(--accent-soft)' : 'var(--bg-surface)',
                            borderColor: active ? 'var(--accent)' : 'var(--border)',
                            color: active ? 'var(--accent)' : 'var(--text-primary)',
                            opacity: ad.available ? 1 : 0.72,
                          }}
                        >
                          <span
                            className="w-1.5 h-1.5 rounded-full shrink-0"
                            style={{ background: ad.available ? '#10b981' : '#94a3b8' }}
                          />
                          <span>{ad.name}</span>
                        </button>
                      );
                    })}

                  {inactiveAdapterCount > 0 && (
                    <button
                      type="button"
                      onClick={() => setShowInactiveCLIs((v) => !v)}
                      className="inline-flex items-center gap-1 px-2.5 py-1.5 rounded-full border text-[11.5px] cursor-pointer hover:bg-[var(--bg-hover)] transition-colors"
                      style={{ borderColor: 'var(--border)', color: 'var(--text-muted)' }}
                      title="展开或隐藏本机尚未安装的 CLI 预设"
                    >
                      <span>{showInactiveCLIs ? '收起未激活 CLI' : `展开未激活 CLI (${inactiveAdapterCount})`}</span>
                    </button>
                  )}

                  <button
                    type="button"
                    onClick={() => handleStartNew()}
                    className="inline-flex items-center gap-1 px-2.5 py-1.5 rounded-full border border-dashed text-[12px] font-medium cursor-pointer hover:border-[var(--accent)] hover:text-[var(--accent)] transition-colors"
                    style={{
                      background: isCreatingNew ? 'var(--accent-soft)' : 'transparent',
                      borderColor: isCreatingNew ? 'var(--accent)' : 'var(--border-strong)',
                      color: isCreatingNew ? 'var(--accent)' : 'var(--text-secondary)',
                    }}
                  >
                    <Plus size={12.5} />
                    <span>新建</span>
                  </button>

                  <button
                    type="button"
                    onClick={() => handleStartGatewayTemplate('deepseek')}
                    className="inline-flex items-center gap-1 px-2.5 py-1.5 rounded-full border border-dashed text-[11.5px] cursor-pointer hover:border-[var(--accent)] hover:text-[var(--accent)] transition-colors"
                    style={{ borderColor: 'var(--border)', color: 'var(--text-muted)' }}
                    title="快速新建可删除的 DeepSeek Anthropic 兼容网关预设"
                  >
                    <Plus size={11.5} />
                    <span>DeepSeek 网关模板</span>
                  </button>

                  <button
                    type="button"
                    onClick={() => handleStartGatewayTemplate('glm')}
                    className="inline-flex items-center gap-1 px-2.5 py-1.5 rounded-full border border-dashed text-[11.5px] cursor-pointer hover:border-[var(--accent)] hover:text-[var(--accent)] transition-colors"
                    style={{ borderColor: 'var(--border)', color: 'var(--text-muted)' }}
                    title="快速新建可删除的智谱 GLM Anthropic 兼容网关预设"
                  >
                    <Plus size={11.5} />
                    <span>智谱 GLM 网关模板</span>
                  </button>
                </div>

                {/* Selected CLI Status & Quick Actions Bar */}
                {!isCreatingNew && selectedAdapter && (
                  <div
                    className="px-3.5 py-2.5 rounded-xl border flex flex-wrap items-center justify-between gap-2"
                    style={{ background: 'var(--bg-surface)', borderColor: 'var(--border)' }}
                  >
                    <div className="min-w-0 flex items-center gap-2 text-[12px]">
                      <span
                        className="px-2 py-0.5 rounded-full text-[11px] font-medium shrink-0"
                        style={{
                          background: selectedAdapter.available ? 'rgba(16,185,129,0.14)' : 'rgba(148,163,184,0.18)',
                          color: selectedAdapter.available ? '#059669' : 'var(--text-muted)',
                        }}
                      >
                        {selectedAdapter.available ? '已就绪' : '未检出'}
                      </span>
                      <span className="font-mono text-[11.5px] truncate" style={{ color: 'var(--text-secondary)' }}>
                        {selectedAdapter.resolvedPath || selectedAdapter.command || '尚未配置命令路径'}
                      </span>
                    </div>
                    <div className="flex items-center gap-1.5 shrink-0">
                      <button
                        type="button"
                        onClick={() => handleStartNew(selectedAdapter)}
                        className="inline-flex items-center gap-1 px-2.5 py-1 rounded-lg border text-[11.5px] cursor-pointer hover:bg-[var(--bg-hover)]"
                        style={{ background: 'var(--bg-elevated)', borderColor: 'var(--border-strong)', color: 'var(--text-secondary)' }}
                      >
                        <Copy size={11.5} />
                        <span>克隆副本</span>
                      </button>
                      {!selectedAdapter.builtin && (
                        <button
                          type="button"
                          onClick={handleDeleteCurrentAdapter}
                          className="inline-flex items-center gap-1 px-2.5 py-1 rounded-lg border text-[11.5px] text-red-500 cursor-pointer hover:bg-red-500/10"
                          style={{ borderColor: 'rgba(239,68,68,0.3)' }}
                        >
                          <Trash2 size={11.5} />
                          <span>删除</span>
                        </button>
                      )}
                    </div>
                  </div>
                )}

                <form onSubmit={handleSaveAdapterForm} className="space-y-4">
                  {/* Card 1: Discovered Models */}
                  {!isCreatingNew && selectedAdapter && selectedAdapter.kind !== 'shell' && (
                    <div
                      className="p-4 rounded-xl border space-y-2.5"
                      style={{ background: 'var(--bg-surface)', borderColor: 'var(--border)' }}
                    >
                      <div className="flex items-center justify-between gap-2">
                        <div className="text-[12.5px] font-semibold">
                          实时探测到的模型
                          {selectedAdapter.modelSources && selectedAdapter.modelSources.length > 0 && (
                            <span className="ml-2 text-[11px] font-normal" style={{ color: 'var(--text-muted)' }}>
                              来源: {selectedAdapter.modelSources.join(', ')}
                            </span>
                          )}
                        </div>
                        {onRefreshAdapterModels && (
                          <button
                            type="button"
                            onClick={handleRefreshSelectedModels}
                            disabled={refreshingModels}
                            className="inline-flex items-center gap-1 px-2.5 py-1 rounded-lg border text-[11.5px] cursor-pointer hover:bg-[var(--bg-hover)] disabled:opacity-50"
                            style={{ borderColor: 'var(--border-strong)', background: 'var(--bg-elevated)' }}
                          >
                            <RefreshCw size={11.5} className={refreshingModels ? 'animate-spin' : ''} />
                            <span>重新探测</span>
                          </button>
                        )}
                      </div>

                      {selectedAdapter.detectedDefault && (
                        <div className="text-[11.5px]" style={{ color: 'var(--text-secondary)' }}>
                          CLI 当前默认模型：
                          <span className="font-mono font-semibold">{selectedAdapter.detectedDefault}</span>
                        </div>
                      )}

                      {(selectedAdapter.discoveredModels || []).filter((m) => m.source !== 'custom').length > 0 ? (
                        <div className="flex flex-wrap gap-1.5">
                          {(selectedAdapter.discoveredModels || [])
                            .filter((m) => m.source !== 'custom')
                            .map((m) => {
                              const picked = adDefaultModel === m.id;
                              return (
                                <button
                                  key={m.id}
                                  type="button"
                                  onClick={() => setAdDefaultModel(picked ? '' : m.id)}
                                  className="inline-flex items-center gap-1 px-2.5 py-0.5 rounded-full border text-[11.5px] font-mono cursor-pointer transition-colors hover:border-[var(--accent)]"
                                  style={{
                                    background: picked ? 'var(--accent-soft)' : 'var(--bg-elevated)',
                                    borderColor: picked ? 'var(--accent)' : 'var(--border-strong)',
                                    color: picked ? 'var(--accent)' : 'var(--text-primary)',
                                  }}
                                  title={`点击设为默认覆盖模型（再点取消）${m.source ? ` · ${m.source}` : ''}`}
                                >
                                  <span>{m.id}</span>
                                </button>
                              );
                            })}
                        </div>
                      ) : (
                        <div className="text-[11.5px]" style={{ color: 'var(--text-muted)' }}>
                          {selectedAdapter.available
                            ? '暂未自动探测到模型，可点击「重新探测」或在下方手动补充。'
                            : '当前未在 PATH 中检测到该 CLI，安装或填写可执行路径后保存即可自动探测。'}
                        </div>
                      )}

                      {selectedAdapter.modelErrors && selectedAdapter.modelErrors.length > 0 && (
                        <div className="text-[11px] font-mono break-all" style={{ color: '#d97706' }}>
                          探测提示: {selectedAdapter.modelErrors.join(' ; ')}
                        </div>
                      )}
                    </div>
                  )}

                  {/* Card 2: Command & Parameters */}
                  <div
                    className="p-4 rounded-xl border space-y-3"
                    style={{ background: 'var(--bg-surface)', borderColor: 'var(--border)' }}
                  >
                    <div className="text-[12.5px] font-semibold">命令与参数</div>

                    <div className="grid grid-cols-1 sm:grid-cols-3 gap-3">
                      <div>
                        <label className="block text-[11.5px] font-medium mb-1" style={{ color: 'var(--text-secondary)' }}>
                          预设 ID
                        </label>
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
                        <label className="block text-[11.5px] font-medium mb-1" style={{ color: 'var(--text-secondary)' }}>
                          显示名称
                        </label>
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
                        <label className="block text-[11.5px] font-medium mb-1" style={{ color: 'var(--text-secondary)' }}>
                          CLI 协议类型
                        </label>
                        <select
                          value={adKind}
                          onChange={(e) => setAdKind(e.target.value)}
                          className="w-full px-2.5 py-1.5 rounded-lg border text-[12.5px] outline-none"
                          style={{ background: 'var(--bg-canvas)', borderColor: 'var(--border-strong)' }}
                        >
                          <option value="trae">Trae 2.0 CLI</option>
                          <option value="claude">Claude Code</option>
                          <option value="claude-deepseek">Claude Code (DeepSeek/兼容网关)</option>
                          <option value="codebuddy">CodeBuddy Code</option>
                          <option value="opencode">OpenCode 2 CLI</option>
                          <option value="codex">Codex CLI</option>
                          <option value="gemini">Gemini CLI</option>
                          <option value="shell">PowerShell</option>
                          <option value="custom">自定义命令</option>
                        </select>
                      </div>
                    </div>

                    <div className="grid grid-cols-1 sm:grid-cols-2 gap-3">
                      <div>
                        <label className="block text-[11.5px] font-medium mb-1" style={{ color: 'var(--text-secondary)' }}>
                          可执行命令 / 绝对路径
                        </label>
                        <input
                          type="text"
                          required
                          value={adCommand}
                          onChange={(e) => setAdCommand(e.target.value)}
                          placeholder="例如 claude、codebuddy 或 D:\tools\agent.exe"
                          className="w-full px-2.5 py-1.5 rounded-lg border text-[12.5px] font-mono outline-none"
                          style={{ background: 'var(--bg-canvas)', borderColor: 'var(--border-strong)' }}
                        />
                      </div>
                      <div>
                        <label className="block text-[11.5px] font-medium mb-1" style={{ color: 'var(--text-secondary)' }}>
                          默认附加参数（空格分隔）
                        </label>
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
                        <label className="block text-[11.5px] font-medium mb-1" style={{ color: 'var(--text-secondary)' }}>
                          默认模型覆盖（留空跟随 CLI 默认）
                        </label>
                        <input
                          type="text"
                          value={adDefaultModel}
                          onChange={(e) => setAdDefaultModel(e.target.value)}
                          placeholder={
                            selectedAdapter?.detectedDefault
                              ? `跟随 CLI 默认 (${selectedAdapter.detectedDefault})`
                              : '跟随 CLI 自身默认配置'
                          }
                          className="w-full px-2.5 py-1.5 rounded-lg border text-[12.5px] font-mono outline-none"
                          style={{ background: 'var(--bg-canvas)', borderColor: 'var(--border-strong)' }}
                        />
                      </div>
                      <div>
                        <label className="block text-[11.5px] font-medium mb-1" style={{ color: 'var(--text-secondary)' }}>
                          手动补充模型（可选，逗号或换行分隔）
                        </label>
                        <input
                          type="text"
                          value={adModels.replace(/\n+/g, ', ')}
                          onChange={(e) => setAdModels(e.target.value)}
                          placeholder="额外模型 ID，如 deepseek-reasoner"
                          className="w-full px-2.5 py-1.5 rounded-lg border text-[12.5px] font-mono outline-none"
                          style={{ background: 'var(--bg-canvas)', borderColor: 'var(--border-strong)' }}
                        />
                      </div>
                    </div>
                  </div>

                  {/* Card 3: Isolated Env Vars */}
                  <div
                    className="p-4 rounded-xl border space-y-2.5"
                    style={{ background: 'var(--bg-surface)', borderColor: 'var(--border)' }}
                  >
                    <div className="flex items-center justify-between gap-2">
                      <div>
                        <div className="text-[12.5px] font-semibold">会话隔离环境变量</div>
                        <div className="text-[11px]" style={{ color: 'var(--text-muted)' }}>
                          仅注入此预设子进程，不污染系统全局环境
                        </div>
                      </div>
                      <div className="flex items-center gap-2">
                        <button
                          type="button"
                          onClick={() => setShowSecrets((v) => !v)}
                          className="inline-flex items-center gap-1 text-[11.5px] cursor-pointer hover:opacity-80"
                          style={{ color: 'var(--text-secondary)' }}
                        >
                          {showSecrets ? <EyeOff size={12.5} /> : <Eye size={12.5} />}
                          <span>{showSecrets ? '隐藏密钥' : '显示密钥'}</span>
                        </button>
                        <button
                          type="button"
                          onClick={() => setEnvRows((rows) => [...rows, { key: '', value: '' }])}
                          className="inline-flex items-center gap-1 px-2.5 py-1 rounded-lg border text-[11.5px] cursor-pointer hover:bg-[var(--bg-hover)]"
                          style={{ background: 'var(--bg-elevated)', borderColor: 'var(--border-strong)' }}
                        >
                          <Plus size={11.5} />
                          <span>添加变量</span>
                        </button>
                      </div>
                    </div>

                    {envRows.length === 0 ? (
                      <div
                        className="px-3 py-2.5 rounded-lg border border-dashed text-[11.5px]"
                        style={{ borderColor: 'var(--border-strong)', color: 'var(--text-muted)' }}
                      >
                        暂无自定义变量（可配置 ANTHROPIC_BASE_URL、ANTHROPIC_AUTH_TOKEN、HTTP_PROXY 等）
                      </div>
                    ) : (
                      <div className="space-y-1.5">
                        {envRows.map((row, idx) => (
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
                                setEnvRows((prev) =>
                                  prev.map((r, i) => (i === idx ? { ...r, value: e.target.value } : r)),
                                )
                              }
                              placeholder="VALUE"
                              className="flex-1 px-2.5 py-1.5 rounded-lg border text-[12px] font-mono outline-none"
                              style={{ background: 'var(--bg-canvas)', borderColor: 'var(--border-strong)' }}
                            />
                            <button
                              type="button"
                              onClick={() => setEnvRows((prev) => prev.filter((_, i) => i !== idx))}
                              className="p-1.5 rounded-lg hover:text-red-500 cursor-pointer"
                              style={{ color: 'var(--text-muted)' }}
                            >
                              <Trash2 size={13} />
                            </button>
                          </div>
                        ))}
                      </div>
                    )}
                  </div>

                  <div className="flex justify-end pt-1">
                    <button
                      type="submit"
                      disabled={saving}
                      className="inline-flex items-center gap-1.5 px-4 py-2 rounded-lg text-[13px] font-medium text-white cursor-pointer disabled:opacity-60"
                      style={{ background: 'var(--accent)' }}
                    >
                      <Save size={14} />
                      <span>{isCreatingNew ? '创建 CLI 预设' : '保存 CLI 预设'}</span>
                    </button>
                  </div>
                </form>
              </div>
            )}

            {/* 4.5 Skills 与提示词 */}
            {section === 'skills' && (
              <SkillsSettingsPanel
                onFlashNotice={flashNotice}
                onConfigUpdated={() => {
                  onReloadConfig?.();
                }}
              />
            )}

            {/* 5. 通知与系统 */}
            {section === 'notifications' && (
              <div className="space-y-6 max-w-[660px]">
                {/* Notification Toggles */}
                <div>
                  <div className="text-[12.5px] font-semibold mb-2">AI 待确认提醒</div>
                  <div
                    className="rounded-xl border divide-y"
                    style={{ background: 'var(--bg-surface)', borderColor: 'var(--border)' }}
                  >
                    <div className="p-4 flex items-start justify-between gap-4">
                      <div className="space-y-1">
                        <div className="flex items-center gap-2">
                          <span className="text-[13px] font-semibold">浏览器桌面通知</span>
                          {notifPerm !== 'unsupported' && (
                            <span
                              className="text-[10.5px] px-1.5 py-0 rounded-full"
                              style={{
                                background:
                                  notifPerm === 'granted'
                                    ? 'rgba(16,185,129,0.14)'
                                    : notifPerm === 'denied'
                                      ? 'rgba(239,68,68,0.14)'
                                      : 'rgba(148,163,184,0.18)',
                                color:
                                  notifPerm === 'granted'
                                    ? '#059669'
                                    : notifPerm === 'denied'
                                      ? '#dc2626'
                                      : 'var(--text-muted)',
                              }}
                            >
                              {notifPerm === 'granted' ? '已授权' : notifPerm === 'denied' ? '已被浏览器拦截' : '待授权'}
                            </span>
                          )}
                        </div>
                        <div className="text-[12px] leading-relaxed" style={{ color: 'var(--text-muted)' }}>
                          当后台会话需要权限审批、提问确认或出错，且你切到了其他窗口或会话时，弹出系统通知；点击通知直达对应会话。
                        </div>
                      </div>
                      <ToggleSwitch checked={notifyDesktop} onChange={handleToggleDesktopNotify} />
                    </div>

                    <div className="p-4 flex items-start justify-between gap-4" style={{ borderColor: 'var(--border)' }}>
                      <div className="space-y-1">
                        <div className="flex items-center gap-2">
                          <span className="text-[13px] font-semibold">柔和提示音</span>
                          <button
                            type="button"
                            onClick={() => playGentleChime()}
                            className="inline-flex items-center gap-1 px-2 py-0.5 rounded-full border text-[11px] cursor-pointer hover:bg-[var(--bg-hover)]"
                            style={{
                              background: 'var(--bg-elevated)',
                              borderColor: 'var(--border-strong)',
                              color: 'var(--text-secondary)',
                            }}
                          >
                            <Volume2 size={11} />
                            <span>试听</span>
                          </button>
                        </div>
                        <div className="text-[12px]" style={{ color: 'var(--text-muted)' }}>
                          有新的 AI 待确认事项时播放一声轻柔短音提示。
                        </div>
                      </div>
                      <ToggleSwitch
                        checked={notifySound}
                        onChange={(v) => {
                          setNotifySound(v);
                          if (v) playGentleChime();
                          persistPatch({ notifySound: v }, v ? '已开启提示音' : '已关闭提示音');
                        }}
                      />
                    </div>

                    <div className="p-4 flex items-start justify-between gap-4" style={{ borderColor: 'var(--border)' }}>
                      <div className="space-y-1">
                        <div className="text-[13px] font-semibold">子 Worker 完成计入未读红点</div>
                        <div className="text-[12px]" style={{ color: 'var(--text-muted)' }}>
                          默认仅「需审批 / 提问 / 出错」计入顶部铃铛未读红点；开启后，子 Worker 正常完成也会计入。
                        </div>
                      </div>
                      <ToggleSwitch
                        checked={notifyWorkerDone}
                        onChange={(v) => {
                          setNotifyWorkerDone(v);
                          persistPatch({ notifyWorkerDone: v }, v ? '已计入未读红点' : '已设为静默记录');
                        }}
                      />
                    </div>
                  </div>
                </div>

                {/* System Paths & Port */}
                <form onSubmit={handleSaveSystemFields} className="space-y-3">
                  <div className="text-[12.5px] font-semibold">运行环境与启动</div>
                  <div
                    className="p-4 rounded-xl border space-y-3.5"
                    style={{ background: 'var(--bg-surface)', borderColor: 'var(--border)' }}
                  >
                    <div className="grid grid-cols-1 sm:grid-cols-2 gap-3">
                      <div>
                        <label className="block text-[11.5px] font-medium mb-1" style={{ color: 'var(--text-secondary)' }}>
                          自定义 git.exe 路径（可选）
                        </label>
                        <input
                          type="text"
                          value={gitPath}
                          onChange={(e) => setGitPath(e.target.value)}
                          placeholder="留空自动从 PATH 查找"
                          className="w-full px-2.5 py-1.5 rounded-lg border text-[12px] font-mono outline-none"
                          style={{ background: 'var(--bg-canvas)', borderColor: 'var(--border-strong)' }}
                        />
                      </div>
                      <div>
                        <label className="block text-[11.5px] font-medium mb-1" style={{ color: 'var(--text-secondary)' }}>
                          Worktree 存放目录
                        </label>
                        <input
                          type="text"
                          value={workspacesDir}
                          onChange={(e) => setWorkspacesDir(e.target.value)}
                          placeholder="./data/workspaces"
                          className="w-full px-2.5 py-1.5 rounded-lg border text-[12px] font-mono outline-none"
                          style={{ background: 'var(--bg-canvas)', borderColor: 'var(--border-strong)' }}
                        />
                      </div>
                    </div>

                    <div className="grid grid-cols-1 sm:grid-cols-2 gap-3 items-center">
                      <div>
                        <label className="block text-[11.5px] font-medium mb-1" style={{ color: 'var(--text-secondary)' }}>
                          本机监听端口（0 为自动分配，下次启动生效）
                        </label>
                        <input
                          type="number"
                          min={0}
                          max={65535}
                          value={port}
                          onChange={(e) => setPort(e.target.value)}
                          className="w-full px-2.5 py-1.5 rounded-lg border text-[12px] font-mono outline-none"
                          style={{ background: 'var(--bg-canvas)', borderColor: 'var(--border-strong)' }}
                        />
                      </div>
                      <div className="flex items-center justify-between pt-4 px-1">
                        <span className="text-[12.5px] font-medium">启动时自动打开浏览器</span>
                        <ToggleSwitch
                          checked={autoOpen}
                          onChange={(v) => {
                            setAutoOpen(v);
                            persistPatch({ autoOpenBrowser: v }, v ? '已开启自动打开浏览器' : '已关闭自动打开浏览器');
                          }}
                        />
                      </div>
                    </div>

                    <div className="flex justify-end pt-1">
                      <button
                        type="submit"
                        disabled={saving}
                        className="inline-flex items-center gap-1.5 px-3.5 py-1.5 rounded-lg text-[12.5px] font-medium text-white cursor-pointer disabled:opacity-60"
                        style={{ background: 'var(--accent)' }}
                      >
                        <Save size={13} />
                        <span>保存路径与端口</span>
                      </button>
                    </div>
                  </div>
                </form>

                {/* Portable Paths Card with Relocate + Copy + Graceful Shutdown */}
                <div
                  className="p-4 rounded-xl border space-y-2.5"
                  style={{ background: 'var(--bg-surface)', borderColor: 'var(--border)' }}
                >
                  <div className="flex items-center justify-between gap-2">
                    <div className="text-[12.5px] font-semibold">绿色便携目录（零注册表、零 AppData）</div>
                    <button
                      type="button"
                      disabled={relocatingDir}
                      onClick={handlePickAndRelocateDataDir}
                      className="inline-flex items-center gap-1 px-2.5 py-1 rounded-lg border text-[11.5px] font-medium cursor-pointer hover:bg-[var(--bg-hover)] disabled:opacity-50"
                      style={{
                        background: 'var(--bg-elevated)',
                        borderColor: 'var(--border-strong)',
                        color: 'var(--text-primary)',
                      }}
                      title="更改 Cove 所有生成文件与数据的统一存放目录（默认 D:\cove）"
                    >
                      <FolderOpen size={12} />
                      <span>{relocatingDir ? '切换中...' : '更改目录'}</span>
                    </button>
                  </div>
                  {(
                    [
                      { key: 'data', label: '数据目录', val: configRes.dataDir },
                      { key: 'cfg', label: '配置文件', val: configRes.configPath },
                      { key: 'ws', label: 'Worktrees', val: configRes.workspacesDir },
                    ] as const
                  ).map((row) => (
                    <div key={row.key} className="flex items-center justify-between gap-2 text-[11.5px]">
                      <div className="min-w-0 flex items-center gap-2">
                        <span className="shrink-0 w-16" style={{ color: 'var(--text-muted)' }}>
                          {row.label}
                        </span>
                        <span className="font-mono truncate" style={{ color: 'var(--text-secondary)' }} title={row.val}>
                          {row.val}
                        </span>
                      </div>
                      <button
                        type="button"
                        onClick={() => handleCopyPath(row.key, row.val)}
                        className="p-1 rounded hover:bg-[var(--bg-hover)] cursor-pointer shrink-0"
                        style={{ color: copiedPathKey === row.key ? '#059669' : 'var(--text-muted)' }}
                        title="复制路径"
                      >
                        {copiedPathKey === row.key ? <Check size={12.5} /> : <Copy size={12.5} />}
                      </button>
                    </div>
                  ))}

                  <div className="pt-2.5 border-t flex items-center justify-between gap-2" style={{ borderColor: 'var(--border)' }}>
                    <span className="text-[11.5px]" style={{ color: 'var(--text-muted)' }}>
                      若以托盘版或独立桌面版运行，可在此安全停止本地服务进程
                    </span>
                    <button
                      type="button"
                      onClick={async () => {
                        if (!window.confirm('确定要优雅退出 Cove 本地服务并关闭所有运行中的会话吗？')) return;
                        try {
                          await api.shutdownServer();
                          flashNotice('正在安全退出 Cove 服务...');
                        } catch {
                          flashNotice('服务已停止');
                        }
                      }}
                      className="inline-flex items-center gap-1 px-2.5 py-1 rounded-lg border text-[11.5px] font-medium text-red-500 cursor-pointer hover:bg-red-500/10 shrink-0"
                      style={{ borderColor: 'rgba(239,68,68,0.3)' }}
                    >
                      <Power size={12} />
                      <span>退出 Cove 服务</span>
                    </button>
                  </div>
                </div>
              </div>
            )}
          </div>
        </div>
      </div>
    </div>
  );
};
