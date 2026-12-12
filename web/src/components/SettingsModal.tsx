import React, { useEffect, useMemo, useRef, useState } from 'react';
import {
  Check,
  ChevronDown,
  ChevronRight,
  Code,
  Copy,
  Eye,
  EyeOff,
  Folder,
  FolderOpen,
  Plus,
  Power,
  RefreshCw,
  Settings as SettingsIcon,
  Shield,
  Sparkles,
  Terminal,
  Trash2,
  X,
} from 'lucide-react';
import { api, getAdapterDisplayDefault, getAdapterModelInfos } from '../api';
import type {
  AccentPreset,
  AdapterConfig,
  AdapterStatus,
  ConfigResponse,
  CoveConfig,
  EditorId,
  EffortLevel,
  ExternalEditor,
  FontPreset,
  PermissionMode,
  ThemeMode,
} from '../types';
import { SkillsSettingsPanel } from './SkillsSettingsPanel';
import { EditorLogo } from './OpenInEditorButton';

interface SettingsModalProps {
  configRes: ConfigResponse;
  adapters: AdapterStatus[];
  editors: ExternalEditor[];
  onRefreshEditors: () => Promise<unknown>;
  initialSection?: SettingsSection;
  onSaveConfig: (next: CoveConfig) => Promise<void>;
  onRelocateDataDir?: (nextDir: string) => Promise<void>;
  onReloadConfig?: () => Promise<void>;
  onSaveAdapter: (ad: AdapterConfig) => Promise<void>;
  onCreateAdapter: (ad: AdapterConfig) => Promise<void>;
  onDeleteAdapter: (id: string) => Promise<void>;
  onRefreshAdapterModels?: (id: string) => Promise<unknown>;
  onUploadAvatar?: (role: 'lead' | 'user' | 'worker', file: File) => Promise<string>;
  onClose: () => void;
}

export type SettingsSection = 'general' | 'orchestration' | 'adapters' | 'skills' | 'editors' | 'system';
type SectionId = SettingsSection;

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
    className="relative inline-flex h-[20px] w-[34px] shrink-0 items-center rounded-full transition-colors cursor-pointer disabled:opacity-50"
    style={{
      background: checked ? 'var(--accent)' : 'var(--border-strong)',
    }}
  >
    <span
      className="inline-block h-[15px] w-[15px] rounded-full bg-white shadow-sm transition-transform"
      style={{
        transform: checked ? 'translateX(16.5px)' : 'translateX(2.5px)',
      }}
    />
  </button>
);

interface SelectOption {
  value: string;
  label: string;
}

const CustomSelect: React.FC<{
  value: string;
  options: SelectOption[];
  onChange: (val: string) => void;
  mono?: boolean;
  openUp?: boolean;
  minWidth?: number;
}> = ({ value, options, onChange, mono, openUp, minWidth = 156 }) => {
  const [open, setOpen] = useState(false);
  const wrapRef = useRef<HTMLDivElement>(null);

  useEffect(() => {
    if (!open) return;
    const onDown = (e: MouseEvent) => {
      if (wrapRef.current && !wrapRef.current.contains(e.target as Node)) {
        setOpen(false);
      }
    };
    document.addEventListener('mousedown', onDown);
    return () => document.removeEventListener('mousedown', onDown);
  }, [open]);

  const current = options.find((o) => o.value === value) || options[0];

  return (
    <div ref={wrapRef} className="relative shrink-0">
      <button
        type="button"
        onClick={() => setOpen((v) => !v)}
        className={`h-[30px] px-2.5 rounded-[8px] inline-flex items-center justify-between gap-2 cursor-pointer transition-colors hover:bg-[var(--bg-hover)] ${
          mono ? 'font-mono text-[11.5px]' : 'text-[12px]'
        }`}
        style={{
          minWidth: `${minWidth}px`,
          maxWidth: '240px',
          background: 'var(--bg-elevated)',
          boxShadow: 'var(--shadow-card)',
          color: 'var(--text-primary)',
        }}
      >
        <span className="truncate">{current?.label || value || '请选择'}</span>
        <ChevronDown size={12} className="shrink-0" style={{ color: 'var(--text-muted)' }} />
      </button>

      {open && (
        <div
          className={`cove-pop absolute right-0 z-50 min-w-[200px] max-w-[280px] max-h-[220px] overflow-y-auto p-1 rounded-[10px] ${
            openUp ? 'bottom-[calc(100%+5px)]' : 'top-[calc(100%+5px)]'
          }`}
          style={{ background: 'var(--bg-elevated)', boxShadow: 'var(--shadow-popover)' }}
        >
          {options.map((opt) => {
            const active = opt.value === value;
            return (
              <button
                key={opt.value}
                type="button"
                onClick={() => {
                  onChange(opt.value);
                  setOpen(false);
                }}
                className={`w-full px-2.5 py-1.5 rounded-[6px] flex items-center justify-between gap-2 text-left cursor-pointer transition-colors hover:bg-[var(--bg-hover)] ${
                  mono ? 'font-mono text-[11.5px]' : 'text-[12px]'
                }`}
                style={{
                  background: active ? 'var(--accent-soft)' : undefined,
                  color: active ? 'var(--accent)' : 'var(--text-secondary)',
                  fontWeight: active ? 500 : 400,
                }}
              >
                <span className="truncate">{opt.label}</span>
                {active && <Check size={12} className="shrink-0" />}
              </button>
            );
          })}
        </div>
      )}
    </div>
  );
};

const FONT_OPTIONS: {
  id: FontPreset;
  shortLabel: string;
  meta: string;
  previewFamily: string;
}[] = [
  {
    id: 'modern',
    shortLabel: '思源黑体',
    meta: 'Inter + 思源黑体',
    previewFamily: '"Inter Variable", "Noto Sans SC", "Source Han Sans SC", "PingFang SC", sans-serif',
  },
  {
    id: 'clean',
    shortLabel: '等线清爽',
    meta: 'Inter + 等线清爽',
    previewFamily: '"Inter Variable", "DengXian", "Noto Sans SC", sans-serif',
  },
  {
    id: 'serif',
    shortLabel: '思源宋体',
    meta: 'Inter + 思源宋体',
    previewFamily: '"Inter Variable", "Noto Serif SC", "Source Han Serif SC", Georgia, serif',
  },
  {
    id: 'system',
    shortLabel: '系统原生',
    meta: 'Windows 原生字体',
    previewFamily: '"Segoe UI Variable Text", "Segoe UI", "Microsoft YaHei UI", sans-serif',
  },
];

const PROTOCOL_OPTIONS: SelectOption[] = [
  { value: 'claude', label: 'Claude Code' },
  { value: 'claude-deepseek', label: 'Claude Code (兼容网关)' },
  { value: 'codebuddy', label: 'CodeBuddy Code' },
  { value: 'codex', label: 'Codex CLI' },
  { value: 'gemini', label: 'Gemini CLI' },
  { value: 'trae', label: 'Trae 2.0 CLI' },
  { value: 'opencode', label: 'OpenCode 2 CLI' },
  { value: 'shell', label: 'PowerShell' },
  { value: 'custom', label: '自定义命令' },
];

const NAV_ITEMS: {
  id: SectionId;
  label: string;
  title: string;
  subtitle: string;
  noPad?: boolean;
  Icon: React.FC<{ size?: number; strokeWidth?: number }>;
}[] = [
  {
    id: 'general',
    label: '通用',
    title: '通用',
    subtitle: '外观、语言与消息提醒',
    Icon: SettingsIcon,
  },
  {
    id: 'orchestration',
    label: '编排与权限',
    title: '编排与权限',
    subtitle: '默认权限策略与多 Agent 协同规则',
    Icon: Shield,
  },
  {
    id: 'adapters',
    label: 'CLI 与模型',
    title: 'CLI 与模型',
    subtitle: '本地 AI 引擎状态、模型选择与自定义网关',
    noPad: true,
    Icon: Terminal,
  },
  {
    id: 'skills',
    label: 'Skills',
    title: 'Skills',
    subtitle: '管理渐进式加载的内置与自定义能力规范',
    Icon: Sparkles,
  },
  {
    id: 'editors',
    label: '外部编辑器',
    title: '外部编辑器',
    subtitle: '默认 IDE 与本地启动器检测',
    Icon: Code,
  },
  {
    id: 'system',
    label: '存储与系统',
    title: '存储与系统',
    subtitle: '绿色便携数据目录与本地服务控制',
    Icon: Folder,
  },
];

export const SettingsModal: React.FC<SettingsModalProps> = ({
  configRes,
  adapters,
  editors,
  onRefreshEditors,
  initialSection,
  onSaveConfig,
  onRelocateDataDir,
  onReloadConfig,
  onSaveAdapter,
  onCreateAdapter,
  onDeleteAdapter,
  onRefreshAdapterModels,
  onClose,
}) => {
  const [section, setSection] = useState<SectionId>(initialSection || 'general');
  const [saving, setSaving] = useState(false);
  const [notice, setNotice] = useState<string | null>(null);
  const [copiedPathKey, setCopiedPathKey] = useState<string | null>(null);
  const [skillCount, setSkillCount] = useState<{ enabled: number; total: number } | null>(null);

  // Synced config state
  const cfg = configRes.config;
  const [theme, setTheme] = useState<ThemeMode>(cfg.theme || 'light');
  const [fontPreset, setFontPreset] = useState<FontPreset>(cfg.fontPreset || 'modern');
  const [accentPreset, setAccentPreset] = useState<AccentPreset>(cfg.accentPreset || 'indigo');
  const [defaultPermissionMode, setDefaultPermissionMode] = useState<PermissionMode>(
    cfg.defaultPermissionMode || 'default',
  );
  const [leadStrictOrchestration, setLeadStrictOrchestration] = useState<boolean>(
    cfg.leadStrictOrchestration ?? true,
  );
  const [leadAutoReport, setLeadAutoReport] = useState<boolean>(cfg.leadAutoReport ?? true);
  const [responseLanguage, setResponseLanguage] = useState<'zh-CN' | 'auto' | 'en'>(
    cfg.responseLanguage || 'zh-CN',
  );
  const [defaultEditor, setDefaultEditor] = useState<EditorId>((cfg.defaultEditor as EditorId) || 'idea');
  const [workerModelStrategy, setWorkerModelStrategy] = useState<'inherit' | 'fixed'>(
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
  const [notifyDesktop, setNotifyDesktop] = useState<boolean>(cfg.notifyDesktop ?? true);
  const [notifyWorkerDone, setNotifyWorkerDone] = useState<boolean>(cfg.notifyWorkerDone ?? false);
  const [gitPath, setGitPath] = useState(cfg.gitPath || '');
  const [port, setPort] = useState(String(cfg.port ?? 0));

  const [refreshingWorkerModels, setRefreshingWorkerModels] = useState(false);
  const [refreshingEditors, setRefreshingEditors] = useState(false);
  const [relocatingDir, setRelocatingDir] = useState(false);
  const [sysAdvOpen, setSysAdvOpen] = useState(false);
  const [notifPerm, setNotifPerm] = useState<string>(() =>
    typeof Notification !== 'undefined' ? Notification.permission : 'unsupported',
  );

  // CLI Master-Detail state
  const sortedAdapters = useMemo(() => {
    return [...adapters].sort((a, b) => {
      if (a.available !== b.available) return a.available ? -1 : 1;
      return a.name.localeCompare(b.name);
    });
  }, [adapters]);

  const readyAdapters = useMemo(() => sortedAdapters.filter((a) => a.available), [sortedAdapters]);
  const inactiveAdapters = useMemo(() => sortedAdapters.filter((a) => !a.available), [sortedAdapters]);
  const readyEditorCount = useMemo(
    () => editors.filter((ed) => ed.id !== 'explorer' && ed.available).length,
    [editors],
  );
  const [showInactiveCLIs, setShowInactiveCLIs] = useState(false);
  const [addCliMenuOpen, setAddCliMenuOpen] = useState(false);
  const addCliMenuRef = useRef<HTMLDivElement>(null);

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

  const [selectedId, setSelectedId] = useState<string>(() => sortedAdapters[0]?.id ?? 'claude');
  const [isCreatingNew, setIsCreatingNew] = useState(false);
  const [cliAdvOpen, setCliAdvOpen] = useState(false);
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
    noticeTimerRef.current = window.setTimeout(() => setNotice(null), 2200);
  };

  const handleRefreshEditors = async () => {
    setRefreshingEditors(true);
    try {
      await onRefreshEditors();
      flashNotice('编辑器检测已刷新');
    } catch (err: any) {
      flashNotice(`检测失败: ${err?.message || '未知错误'}`);
    } finally {
      setRefreshingEditors(false);
    }
  };

  useEffect(() => {
    const onKey = (e: KeyboardEvent) => {
      if (e.key === 'Escape') onClose();
    };
    window.addEventListener('keydown', onKey);
    return () => window.removeEventListener('keydown', onKey);
  }, [onClose]);

  useEffect(() => {
    api
      .listSkills()
      .then((res) => {
        const list = res.skills || [];
        setSkillCount({ enabled: list.filter((s) => s.enabled).length, total: list.length });
      })
      .catch(() => {
        // ignore
      });
  }, []);

  useEffect(() => {
    if (!addCliMenuOpen) return;
    const onDown = (e: MouseEvent) => {
      if (addCliMenuRef.current && !addCliMenuRef.current.contains(e.target as Node)) {
        setAddCliMenuOpen(false);
      }
    };
    document.addEventListener('mousedown', onDown);
    return () => document.removeEventListener('mousedown', onDown);
  }, [addCliMenuOpen]);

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
    setCliAdvOpen(!ad.available || !ad.builtin);
  }, [selectedId, adapters, sortedAdapters, isCreatingNew]);

  const buildCurrentConfig = (overrides?: Partial<CoveConfig>): CoveConfig => {
    const parsedPort = Math.max(0, Math.min(65535, Number.parseInt(port, 10) || 0));
    return {
      ...configRes.config,
      theme,
      fontPreset,
      accentPreset,
      defaultViewMode: 'chat',
      defaultPermissionMode,
      leadStrictOrchestration,
      leadAutoReport,
      responseLanguage,
      defaultEditor,
      workerModelStrategy,
      workerDefaultAdapterId: workerDefaultAdapterId.trim(),
      workerDefaultModel: workerDefaultModel.trim(),
      workerDefaultEffort,
      workerDefaultContextWindow,
      workerDefaultPermissionMode,
      notifyDesktop,
      notifyWorkerDone,
      gitPath: gitPath.trim(),
      port: parsedPort,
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
    await persistPatch({}, '高级环境配置已保存，下次启动生效');
  };

  const handleStartNew = (cloneFrom?: AdapterStatus) => {
    setAddCliMenuOpen(false);
    setIsCreatingNew(true);
    setCliAdvOpen(true);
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

  const handleStartGatewayTemplate = (kind: 'deepseek' | 'glm') => {
    setAddCliMenuOpen(false);
    setIsCreatingNew(true);
    setCliAdvOpen(true);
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
      flashNotice('已载入 DeepSeek 网关模板');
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
      flashNotice('已载入智谱 GLM 网关模板');
    }
  };

  const handleQuickPickDefaultModel = async (modelId: string) => {
    const nextModel = adDefaultModel === modelId ? '' : modelId;
    setAdDefaultModel(nextModel);
    if (isCreatingNew || !selectedAdapter) return;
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
      await onSaveAdapter({
        id: selectedAdapter.id,
        name: adName.trim() || selectedAdapter.name,
        kind: adKind,
        command: adCommand.trim() || selectedAdapter.command,
        defaultArgs: argsList,
        models: modelsList,
        defaultModel: nextModel,
        env: envObj,
        builtin: !!selectedAdapter.builtin,
      });
      flashNotice(nextModel ? `默认模型：${nextModel}` : '已恢复跟随 CLI 默认模型');
    } catch (err: any) {
      flashNotice(`保存失败: ${err.message}`);
    } finally {
      setSaving(false);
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
      flashNotice('路径已复制');
      window.setTimeout(() => setCopiedPathKey((k) => (k === key ? null : k)), 1600);
    } catch {
      flashNotice('复制失败');
    }
  };

  const isSecretKey = (k: string) => /token|key|secret|password/i.test(k);
  const activeNav = NAV_ITEMS.find((n) => n.id === section)!;
  const activeFontOpt = FONT_OPTIONS.find((f) => f.id === fontPreset) || FONT_OPTIONS[0];

  const workerStrategyDesc =
    workerModelStrategy === 'fixed'
      ? '主控专注强模型规划，子 Worker 按下方独立参数运行'
      : '完整继承主控当前的 CLI、模型、上下文窗口与权限';

  const workerEngineOptions: SelectOption[] = [
    { value: '', label: '跟随主控引擎' },
    ...activeWorkerAdapters.map((a) => ({ value: a.id, label: a.name })),
  ];

  const workerModelSelectOptions: SelectOption[] = [
    {
      value: '',
      label: getAdapterDisplayDefault(selectedWorkerAdapter)
        ? `跟随 CLI 默认 (${getAdapterDisplayDefault(selectedWorkerAdapter)})`
        : '跟随主控模型',
    },
    ...workerModelOptions.map((m) => ({
      value: m.id,
      label: m.contextWindow ? `${m.id} (${Math.round(m.contextWindow / 1000)}K)` : m.id,
    })),
  ];

  const workerPermOptions: SelectOption[] = [
    { value: '', label: '跟随主控' },
    { value: 'bypassPermissions', label: '全部放行含 Bash' },
    { value: 'acceptEdits', label: '允许改文件' },
    { value: 'default', label: '默认询问' },
    { value: 'plan', label: '只读规划' },
  ];

  const discoveredModelsList = useMemo(
    () => (selectedAdapter?.discoveredModels || []).filter((m) => m.source !== 'custom'),
    [selectedAdapter],
  );

  return (
    <div
      className="fixed inset-0 z-50 flex items-center justify-center p-4 backdrop-blur-[2px]"
      style={{ background: 'var(--backdrop)' }}
      onMouseDown={onClose}
    >
      <div
        className="cove-pop w-full max-w-[860px] h-[82vh] max-h-[640px] rounded-2xl flex overflow-hidden"
        style={{
          background: 'var(--bg-canvas)',
          boxShadow: 'var(--shadow-modal)',
        }}
        onMouseDown={(e) => e.stopPropagation()}
      >
        {/* Left Navigation Rail (184px · 5 Sharp Sections) */}
        <nav
          className="w-[184px] shrink-0 border-r flex flex-col justify-between py-3.5 px-2.5 select-none"
          style={{ background: 'var(--bg-sidebar)', borderColor: 'var(--border)' }}
        >
          <div>
            <div
              className="px-2.5 pb-2 pt-0.5 text-[11px] font-semibold uppercase tracking-[0.04em]"
              style={{ color: 'var(--text-muted)' }}
            >
              设置
            </div>

            <div className="space-y-0.5">
              {NAV_ITEMS.map(({ id, label, Icon }) => {
                const active = section === id;
                const badge =
                  id === 'adapters'
                    ? String(readyAdapters.length)
                    : id === 'skills' && skillCount
                      ? `${skillCount.enabled}/${skillCount.total}`
                      : null;
                return (
                  <button
                    key={id}
                    type="button"
                    onClick={() => setSection(id)}
                    className={`cove-row w-full h-8 flex items-center gap-2.5 px-2.5 rounded-[8px] text-[12.5px] cursor-pointer ${
                      active ? 'is-active font-medium' : 'font-normal'
                    }`}
                    style={{
                      color: active ? 'var(--text-primary)' : 'var(--text-secondary)',
                    }}
                  >
                    <span
                      className="shrink-0 inline-flex"
                      style={{ color: active ? 'var(--accent)' : 'var(--text-muted)' }}
                    >
                      <Icon size={15} strokeWidth={1.8} />
                    </span>
                    <span className="truncate flex-1 text-left">{label}</span>
                    {badge && (
                      <span className="text-[10.5px] font-mono shrink-0" style={{ color: 'var(--text-muted)' }}>
                        {badge}
                      </span>
                    )}
                  </button>
                );
              })}
            </div>
          </div>

          <div
            className="px-2.5 pt-2.5 border-t flex items-center justify-between text-[11px] font-mono"
            style={{ borderColor: 'var(--border-subtle)', color: 'var(--text-muted)' }}
          >
            <span>MArc v0.7</span>
            <span className="cove-kbd">ESC</span>
          </div>
        </nav>

        {/* Right Content Column */}
        <div className="flex-1 min-w-0 flex flex-col overflow-hidden">
          {/* Header */}
          <div
            className="h-12 px-6 border-b flex items-center justify-between gap-3 shrink-0"
            style={{ borderColor: 'var(--border-subtle)' }}
          >
            <div className="min-w-0 flex items-baseline gap-2">
              <h2 className="text-[14px] font-semibold tracking-[-0.015em] shrink-0">{activeNav.title}</h2>
              <span className="hidden sm:inline text-[12px] truncate" style={{ color: 'var(--text-muted)' }}>
                {activeNav.subtitle}
              </span>
            </div>

            <div className="flex items-center gap-2 shrink-0">
              {notice && (
                <span
                  className="cove-pop inline-flex items-center gap-1 text-[11.5px] font-medium px-2.5 py-0.5 rounded-full"
                  style={{ background: 'var(--accent-soft)', color: 'var(--accent)' }}
                >
                  <Check size={11.5} />
                  <span>{notice}</span>
                </span>
              )}
              <button
                type="button"
                onClick={onClose}
                className="cove-btn-ghost w-7 h-7 rounded-[7px] inline-flex items-center justify-center cursor-pointer"
                style={{ color: 'var(--text-muted)' }}
                title="关闭设置 (ESC)"
              >
                <X size={15} />
              </button>
            </div>
          </div>

          {/* Body */}
          <div
            className={
              activeNav.noPad
                ? 'flex-1 min-h-0 flex overflow-hidden'
                : 'flex-1 min-h-0 overflow-y-auto px-6 py-5'
            }
          >
            {/* ==================== TAB 1: 通用 ==================== */}
            {section === 'general' && (
              <div className="space-y-5 max-w-[620px]">
                {/* Group 1: 外观 */}
                <div>
                  <div className="text-[11.5px] font-semibold mb-2" style={{ color: 'var(--text-muted)' }}>
                    外观
                  </div>
                  <div
                    className="rounded-[12px]"
                    style={{ background: 'var(--bg-surface)', boxShadow: 'inset 0 0 0 1px var(--border)' }}
                  >
                    {/* Compact Codex-style theme cards */}
                    <div className="grid grid-cols-2 gap-2.5 p-3">
                      {(['light', 'dark'] as ThemeMode[]).map((t) => {
                        const active = theme === t;
                        const isLight = t === 'light';
                        return (
                          <button
                            key={t}
                            type="button"
                            onClick={() => {
                              setTheme(t);
                              persistPatch(
                                { theme: t },
                                isLight ? '已切换浅色 · Codex' : '已切换深色 · Codex',
                              );
                            }}
                            className="p-2 rounded-[10px] text-left cursor-pointer transition-all hover:opacity-95"
                            style={{
                              background: 'var(--bg-canvas)',
                              boxShadow: active
                                ? 'inset 0 0 0 1.5px var(--accent)'
                                : 'inset 0 0 0 1px var(--border)',
                            }}
                          >
                            <div
                              className="h-[50px] rounded-[6px] border mb-2 flex overflow-hidden"
                              style={{
                                background: isLight ? '#FFFFFF' : '#212121',
                                borderColor: isLight ? 'rgba(0,0,0,0.08)' : 'rgba(255,255,255,0.1)',
                              }}
                            >
                              <div
                                className="w-[32%] p-1.5 space-y-1 border-r"
                                style={{
                                  background: isLight ? '#F7F7F8' : '#171717',
                                  borderColor: isLight ? 'rgba(0,0,0,0.06)' : 'rgba(255,255,255,0.08)',
                                }}
                              >
                                <div
                                  className="h-1 w-2/3 rounded-full"
                                  style={{ background: isLight ? '#D4D4D8' : '#3F3F3F' }}
                                />
                                <div
                                  className="h-2.5 w-full rounded-[3px]"
                                  style={{
                                    background: isLight ? '#FFFFFF' : '#303030',
                                    boxShadow: isLight ? '0 1px 2px rgba(0,0,0,0.06)' : 'none',
                                  }}
                                />
                                <div
                                  className="h-1 w-1/2 rounded-full"
                                  style={{ background: isLight ? '#E4E4E7' : '#333333' }}
                                />
                              </div>
                              <div className="flex-1 p-1.5 flex flex-col justify-between">
                                <div className="space-y-1">
                                  <div
                                    className="h-1 w-3/5 rounded-full"
                                    style={{ background: isLight ? '#E4E4E7' : '#3F3F3F' }}
                                  />
                                  <div
                                    className="h-1 w-2/5 rounded-full"
                                    style={{ background: isLight ? '#F4F4F5' : '#333333' }}
                                  />
                                </div>
                                <div
                                  className="h-3 rounded-[4px] border"
                                  style={{
                                    background: isLight ? '#FFFFFF' : '#2A2A2A',
                                    borderColor: isLight ? 'rgba(0,0,0,0.08)' : 'rgba(255,255,255,0.1)',
                                  }}
                                />
                              </div>
                            </div>

                            <div className="flex items-center justify-between px-0.5">
                              <div>
                                <div className="text-[12px] font-medium" style={{ color: 'var(--text-primary)' }}>
                                  {isLight ? '浅色 · Codex' : '深色 · Codex'}
                                </div>
                                <div className="text-[10.5px]" style={{ color: 'var(--text-muted)' }}>
                                  {isLight ? '干净白色画布与浅灰侧栏' : '深灰画布与中性对比度'}
                                </div>
                              </div>
                              {active && (
                                <span
                                  className="w-4 h-4 rounded-full inline-flex items-center justify-center text-white shrink-0"
                                  style={{ background: 'var(--accent)' }}
                                >
                                  <Check size={10} strokeWidth={3} />
                                </span>
                              )}
                            </div>
                          </button>
                        );
                      })}
                    </div>

                    <div className="border-t px-3.5 py-3" style={{ borderColor: 'var(--border-subtle)' }}>
                      <div className="text-[13px] font-medium mb-2">对话中的操作摘要</div>
                      <div role="group" aria-label="操作摘要样式" className="grid grid-cols-3 gap-2">
                        {([
                          ['verbs', '自然', '已读取文件 · 运行了命令'],
                          ['compact', '简洁', '读取 · 运行'],
                          ['counts', '计数', '读取 2 次 · 运行 1 次'],
                        ] as const).map(([id, label, example]) => {
                          const active = (cfg.timelineStyle ?? 'verbs') === id;
                          return (
                            <button
                              key={id}
                              type="button"
                              aria-pressed={active}
                              disabled={saving}
                              onClick={() => void persistPatch({ timelineStyle: id }, '已更新操作摘要样式')}
                              className="rounded-lg px-2.5 py-2 text-left cursor-pointer hover:bg-[var(--bg-hover)]"
                              style={{
                                background: active ? 'var(--accent-soft)' : undefined,
                                boxShadow: active ? 'inset 0 0 0 1px var(--accent)' : 'inset 0 0 0 1px var(--border)',
                              }}
                            >
                              <span className="block text-[12.5px] font-medium">{label}</span>
                              <span className="block mt-1 text-[11px]" style={{ color: 'var(--text-secondary)' }}>{example}</span>
                            </button>
                          );
                        })}
                      </div>
                    </div>

                    <details className="group border-t" style={{ borderColor: 'var(--border-subtle)' }}>
                      <summary
                        className="px-3.5 py-3 flex items-center justify-between gap-3 cursor-pointer list-none text-[12.5px] font-medium"
                        style={{ color: 'var(--text-secondary)' }}
                      >
                        <span>更多外观选项</span>
                        <span className="inline-flex items-center gap-1.5 text-[11px] font-normal" style={{ color: 'var(--text-muted)' }}>
                          字体与点缀色
                          <ChevronRight size={13} className="transition-transform group-open:rotate-90" />
                        </span>
                      </summary>
                      <div>
                    {/* Inline Accent Preset Row */}
                    <div
                      className="flex items-center justify-between gap-4 px-3.5 py-3 border-t"
                      style={{ borderColor: 'var(--border-subtle)' }}
                    >
                      <div className="min-w-0">
                        <div className="text-[13px] font-medium">点缀色</div>
                        <div className="text-[11.5px] mt-0.5" style={{ color: 'var(--text-muted)' }}>
                          仅用于焦点态与活跃标识
                        </div>
                      </div>
                      <div className="flex items-center gap-1.5 shrink-0">
                        {(
                          [
                            { id: 'indigo' as AccentPreset, label: '石墨灰', swatch: '#454545' },
                            { id: 'teal' as AccentPreset, label: '沉静青瓷', swatch: '#0D7A71' },
                            { id: 'clay' as AccentPreset, label: '温润陶釉', swatch: '#C05633' },
                          ] as const
                        ).map((acc) => {
                          const active = accentPreset === acc.id;
                          return (
                            <button
                              key={acc.id}
                              type="button"
                              onClick={() => {
                                setAccentPreset(acc.id);
                                persistPatch({ accentPreset: acc.id }, `点缀色：${acc.label}`);
                              }}
                              className="h-7 pl-2 pr-2.5 rounded-full inline-flex items-center gap-1.5 text-[11.5px] font-medium cursor-pointer transition-all"
                              style={{
                                background: 'var(--bg-elevated)',
                                color: active ? 'var(--text-primary)' : 'var(--text-secondary)',
                                boxShadow: active
                                  ? 'inset 0 0 0 1.5px var(--accent)'
                                  : 'inset 0 0 0 1px var(--border)',
                              }}
                            >
                              <span
                                className="w-2.5 h-2.5 rounded-full shrink-0"
                                style={{ background: acc.swatch }}
                              />
                              <span>{acc.label}</span>
                            </button>
                          );
                        })}
                      </div>
                    </div>

                    {/* Inline Font Segmented Row */}
                    <div
                      className="flex items-center justify-between gap-4 px-3.5 py-3 border-t"
                      style={{ borderColor: 'var(--border-subtle)' }}
                    >
                      <div className="min-w-0">
                        <div className="text-[13px] font-medium">界面字体</div>
                        <div className="text-[11.5px] mt-0.5" style={{ color: 'var(--text-muted)' }}>
                          英文与代码内置 Inter + JetBrains Mono
                        </div>
                      </div>
                      <div
                        className="inline-flex items-center p-[2.5px] rounded-[8px] gap-0.5 shrink-0"
                        style={{ background: 'var(--bg-hover)' }}
                      >
                        {FONT_OPTIONS.map((opt) => {
                          const active = fontPreset === opt.id;
                          return (
                            <button
                              key={opt.id}
                              type="button"
                              onClick={() => {
                                setFontPreset(opt.id);
                                persistPatch({ fontPreset: opt.id }, `字体：${opt.meta}`);
                              }}
                              className="h-[26px] px-2.5 rounded-[6px] text-[12px] cursor-pointer transition-all whitespace-nowrap"
                              style={{
                                background: active ? 'var(--bg-elevated)' : 'transparent',
                                color: active ? 'var(--text-primary)' : 'var(--text-secondary)',
                                fontWeight: active ? 550 : 450,
                                boxShadow: active ? 'var(--shadow-row)' : 'none',
                              }}
                            >
                              {opt.shortLabel}
                            </button>
                          );
                        })}
                      </div>
                    </div>

                    {/* Live Single-Line Font Preview Strip */}
                    <div
                      className="px-3.5 py-2 border-t rounded-b-[12px] flex items-center justify-between gap-3"
                      style={{ background: 'var(--bg-canvas)', borderColor: 'var(--border-subtle)' }}
                    >
                      <span
                        className="text-[13px] truncate"
                        style={{ fontFamily: activeFontOpt.previewFamily, color: 'var(--text-primary)' }}
                      >
                        简洁中性的工作台体验 · MArc 0.7
                      </span>
                      <span className="text-[10.5px] font-mono shrink-0" style={{ color: 'var(--text-muted)' }}>
                        {activeFontOpt.meta}
                      </span>
                    </div>
                      </div>
                    </details>
                  </div>
                </div>

                {/* Group 2: 语言与提醒 */}
                <div>
                  <div className="text-[11.5px] font-semibold mb-2" style={{ color: 'var(--text-muted)' }}>
                    语言与提醒
                  </div>
                  <div
                    className="rounded-[12px]"
                    style={{ background: 'var(--bg-surface)', boxShadow: 'inset 0 0 0 1px var(--border)' }}
                  >
                    {/* AI Reply Language */}
                    <div className="flex items-center justify-between gap-4 px-3.5 py-3">
                      <div className="min-w-0">
                        <div className="text-[13px] font-medium">AI 回复语言</div>
                        <div className="text-[11.5px] mt-0.5" style={{ color: 'var(--text-muted)' }}>
                          统一主控回复与子 Worker 派发指令的语言
                        </div>
                      </div>
                      <div
                        className="inline-flex items-center p-[2.5px] rounded-[8px] gap-0.5 shrink-0"
                        style={{ background: 'var(--bg-hover)' }}
                      >
                        {(
                          [
                            { value: 'zh-CN', label: '简体中文' },
                            { value: 'auto', label: '跟随输入' },
                            { value: 'en', label: 'English' },
                          ] as const
                        ).map((opt) => {
                          const active = responseLanguage === opt.value;
                          return (
                            <button
                              key={opt.value}
                              type="button"
                              onClick={() => {
                                setResponseLanguage(opt.value);
                                persistPatch({ responseLanguage: opt.value }, `语言已设为 ${opt.label}`);
                              }}
                              className="h-[26px] px-2.5 rounded-[6px] text-[12px] cursor-pointer transition-all whitespace-nowrap"
                              style={{
                                background: active ? 'var(--bg-elevated)' : 'transparent',
                                color: active ? 'var(--text-primary)' : 'var(--text-secondary)',
                                fontWeight: active ? 550 : 450,
                                boxShadow: active ? 'var(--shadow-row)' : 'none',
                              }}
                            >
                              {opt.label}
                            </button>
                          );
                        })}
                      </div>
                    </div>

                    {/* Desktop Notifications */}
                    <div
                      className="flex items-center justify-between gap-4 px-3.5 py-3 border-t"
                      style={{ borderColor: 'var(--border-subtle)' }}
                    >
                      <div className="min-w-0">
                        <div className="text-[13px] font-medium flex items-center gap-2">
                          <span>桌面通知</span>
                          {notifPerm !== 'unsupported' && (
                            <span
                              className="text-[10.5px] font-medium px-1.5 py-[1px] rounded-full"
                              style={{
                                background:
                                  notifPerm === 'granted'
                                    ? 'var(--status-ok-bg)'
                                    : notifPerm === 'denied'
                                      ? 'var(--status-err-bg)'
                                      : 'var(--bg-hover)',
                                color:
                                  notifPerm === 'granted'
                                    ? 'var(--status-ok)'
                                    : notifPerm === 'denied'
                                      ? 'var(--status-err)'
                                      : 'var(--text-muted)',
                              }}
                            >
                              {notifPerm === 'granted' ? '已授权' : notifPerm === 'denied' ? '已拦截' : '待授权'}
                            </span>
                          )}
                        </div>
                        <div className="text-[11.5px] mt-0.5" style={{ color: 'var(--text-muted)' }}>
                          后台会话需要审批、提问确认或出错时弹出系统提醒
                        </div>
                      </div>
                      <ToggleSwitch checked={notifyDesktop} onChange={handleToggleDesktopNotify} />
                    </div>

                    {/* Worker Done Badge */}
                    <div
                      className="flex items-center justify-between gap-4 px-3.5 py-3 border-t"
                      style={{ borderColor: 'var(--border-subtle)' }}
                    >
                      <div className="min-w-0">
                        <div className="text-[13px] font-medium">子 Worker 完成计入未读</div>
                        <div className="text-[11.5px] mt-0.5" style={{ color: 'var(--text-muted)' }}>
                          开启后，子 Worker 正常完成也会点亮顶部铃铛未读红点
                        </div>
                      </div>
                      <ToggleSwitch
                        checked={notifyWorkerDone}
                        onChange={(v) => {
                          setNotifyWorkerDone(v);
                          persistPatch({ notifyWorkerDone: v }, v ? '已开启完成计入未读' : '已设为静默记录');
                        }}
                      />
                    </div>
                  </div>
                </div>
              </div>
            )}

            {/* ==================== TAB 2: 编排与权限 ==================== */}
            {section === 'orchestration' && (
              <div className="space-y-5 max-w-[620px]">
                {/* Group 1: 新会话默认权限 */}
                <div>
                  <div className="flex items-center justify-between mb-2">
                    <span className="text-[11.5px] font-semibold" style={{ color: 'var(--text-muted)' }}>
                      新会话默认权限
                    </span>
                    <span className="text-[11px]" style={{ color: 'var(--text-muted)' }}>
                      每个会话仍可在输入框底部临时覆盖
                    </span>
                  </div>
                  <div
                    className="rounded-[12px] overflow-hidden grid grid-cols-1 sm:grid-cols-2 gap-[1px]"
                    style={{
                      background: 'var(--border-subtle)',
                      boxShadow: '0 0 0 1px var(--border)',
                    }}
                  >
                    {(
                      [
                        {
                          value: 'default' as PermissionMode,
                          label: '默认询问',
                          badge: '推荐',
                          desc: '遵循 CLI 的确认策略，敏感操作前先询问',
                        },
                        {
                          value: 'acceptEdits' as PermissionMode,
                          label: '允许改文件',
                          desc: '自动放行代码编辑，执行 Shell 命令时拦截确认',
                        },
                        {
                          value: 'plan' as PermissionMode,
                          label: '只读规划',
                          desc: '仅阅读与分析代码，禁止写文件或执行命令',
                        },
                        {
                          value: 'bypassPermissions' as PermissionMode,
                          label: '全部放行含 Bash',
                          desc: '允许代码编辑与命令执行，请仅在可信项目中主动选择',
                        },
                      ] as const
                    ).map((opt) => {
                      const active = defaultPermissionMode === opt.value;
                      return (
                        <button
                          key={opt.value}
                          type="button"
                          onClick={() => {
                            setDefaultPermissionMode(opt.value);
                            persistPatch({ defaultPermissionMode: opt.value }, `默认权限：${opt.label}`);
                          }}
                          className="p-3 text-left cursor-pointer transition-colors flex items-start gap-2.5 hover:bg-[var(--bg-hover)]"
                          style={{ background: active ? 'var(--bg-canvas)' : 'var(--bg-surface)' }}
                        >
                          <span
                            className="w-[15px] h-[15px] rounded-full mt-0.5 shrink-0 transition-shadow"
                            style={{
                              boxShadow: active
                                ? 'inset 0 0 0 4.5px var(--accent)'
                                : 'inset 0 0 0 1.5px var(--border-strong)',
                            }}
                          />
                          <div className="min-w-0">
                            <div className="text-[12.5px] font-medium flex items-center gap-1.5">
                              <span>{opt.label}</span>
                              {'badge' in opt && opt.badge && (
                                <span
                                  className="text-[10px] font-medium px-1.5 py-[0.5px] rounded-full"
                                  style={{ background: 'var(--accent-soft)', color: 'var(--accent)' }}
                                >
                                  {opt.badge}
                                </span>
                              )}
                            </div>
                            <div className="text-[11.5px] mt-0.5 leading-snug" style={{ color: 'var(--text-muted)' }}>
                              {opt.desc}
                            </div>
                          </div>
                        </button>
                      );
                    })}
                  </div>
                </div>

                {/* Group 2: Lead 主控编排 */}
                <div>
                  <div className="text-[11.5px] font-semibold mb-2" style={{ color: 'var(--text-muted)' }}>
                    Lead 主控编排
                  </div>
                  <div
                    className="rounded-[12px]"
                    style={{ background: 'var(--bg-surface)', boxShadow: 'inset 0 0 0 1px var(--border)' }}
                  >
                    <div className="flex items-center justify-between gap-4 px-3.5 py-3">
                      <div className="min-w-0">
                        <div className="text-[13px] font-medium">严格编排模式</div>
                        <div className="text-[11.5px] mt-0.5" style={{ color: 'var(--text-muted)' }}>
                          主控仅负责规划与派发，代码修改强制交由隔离 Git Worktree 子 Worker 执行
                        </div>
                      </div>
                      <ToggleSwitch
                        checked={leadStrictOrchestration}
                        onChange={(v) => {
                          setLeadStrictOrchestration(v);
                          persistPatch(
                            { leadStrictOrchestration: v },
                            v ? '已开启严格编排模式' : '已关闭严格编排模式',
                          );
                        }}
                      />
                    </div>

                    <div
                      className="flex items-center justify-between gap-4 px-3.5 py-3 border-t"
                      style={{ borderColor: 'var(--border-subtle)' }}
                    >
                      <div className="min-w-0">
                        <div className="text-[13px] font-medium">子 Worker 完成后自动汇报</div>
                        <div className="text-[11.5px] mt-0.5" style={{ color: 'var(--text-muted)' }}>
                          任务结束自动排队唤醒 Lead 汇总验收，不中断你的当前输入
                        </div>
                      </div>
                      <ToggleSwitch
                        checked={leadAutoReport}
                        onChange={(v) => {
                          setLeadAutoReport(v);
                          persistPatch({ leadAutoReport: v }, v ? '已开启自动汇报' : '已关闭自动汇报');
                        }}
                      />
                    </div>
                  </div>
                </div>

                {/* Group 3: 子 Worker 调度策略 */}
                <div>
                  <div className="text-[11.5px] font-semibold mb-2" style={{ color: 'var(--text-muted)' }}>
                    子 Worker 调度策略
                  </div>
                  <div
                    className="rounded-[12px]"
                    style={{ background: 'var(--bg-surface)', boxShadow: 'inset 0 0 0 1px var(--border)' }}
                  >
                    <div className="flex items-center justify-between gap-4 px-3.5 py-3">
                      <div className="min-w-0">
                        <div className="text-[13px] font-medium">模型分派方式</div>
                        <div className="text-[11.5px] mt-0.5" style={{ color: 'var(--text-muted)' }}>
                          {workerStrategyDesc}
                        </div>
                      </div>
                      <div
                        className="inline-flex items-center p-[2.5px] rounded-[8px] gap-0.5 shrink-0"
                        style={{ background: 'var(--bg-hover)' }}
                      >
                        {(
                          [
                            { value: 'inherit', label: '跟随主控' },
                            { value: 'fixed', label: '独立指定' },
                          ] as const
                        ).map((opt) => {
                          const active = workerModelStrategy === opt.value;
                          return (
                            <button
                              key={opt.value}
                              type="button"
                              onClick={() => {
                                setWorkerModelStrategy(opt.value);
                                persistPatch({ workerModelStrategy: opt.value }, `分派策略：${opt.label}`);
                              }}
                              className="h-[26px] px-2.5 rounded-[6px] text-[12px] cursor-pointer transition-all whitespace-nowrap"
                              style={{
                                background: active ? 'var(--bg-elevated)' : 'transparent',
                                color: active ? 'var(--text-primary)' : 'var(--text-secondary)',
                                fontWeight: active ? 550 : 450,
                                boxShadow: active ? 'var(--shadow-row)' : 'none',
                              }}
                            >
                              {opt.label}
                            </button>
                          );
                        })}
                      </div>
                    </div>

                    {/* Clean 5-Row Inline Drawer for 'fixed' Strategy (Zero native <select>) */}
                    {workerModelStrategy === 'fixed' && (
                      <div
                        className="border-t rounded-b-[12px]"
                        style={{ background: 'var(--bg-canvas)', borderColor: 'var(--border-subtle)' }}
                      >
                        <div className="flex items-center justify-between gap-3 px-3.5 py-2.5 text-[12px]">
                          <span className="font-medium" style={{ color: 'var(--text-secondary)' }}>
                            默认 CLI 引擎
                          </span>
                          <CustomSelect
                            value={workerDefaultAdapterId}
                            options={workerEngineOptions}
                            onChange={(val) => {
                              setWorkerDefaultAdapterId(val);
                              const targetAd = adapters.find((a) => a.id === val);
                              const nextModel = targetAd?.defaultModel || '';
                              setWorkerDefaultModel(nextModel);
                              persistPatch(
                                {
                                  workerModelStrategy: 'fixed',
                                  workerDefaultAdapterId: val,
                                  workerDefaultModel: nextModel,
                                },
                                val ? `Worker 引擎：${targetAd?.name || val}` : 'Worker 引擎已设为跟随主控',
                              );
                            }}
                          />
                        </div>

                        <div
                          className="flex items-center justify-between gap-3 px-3.5 py-2.5 border-t text-[12px]"
                          style={{ borderColor: 'var(--border-subtle)' }}
                        >
                          <span className="font-medium" style={{ color: 'var(--text-secondary)' }}>
                            默认模型
                          </span>
                          <div className="flex items-center gap-1.5">
                            {onRefreshAdapterModels &&
                              selectedWorkerAdapter &&
                              selectedWorkerAdapter.kind !== 'shell' && (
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
                                  className="cove-btn-ghost w-7 h-7 rounded-[7px] inline-flex items-center justify-center cursor-pointer disabled:opacity-50"
                                  style={{ color: 'var(--text-muted)' }}
                                  title="刷新可选模型"
                                >
                                  <RefreshCw
                                    size={12.5}
                                    className={refreshingWorkerModels ? 'animate-spin' : ''}
                                  />
                                </button>
                              )}
                            <CustomSelect
                              mono
                              minWidth={184}
                              value={workerDefaultModel}
                              options={workerModelSelectOptions}
                              onChange={(val) => {
                                setWorkerDefaultModel(val);
                                persistPatch(
                                  { workerModelStrategy: 'fixed', workerDefaultModel: val },
                                  val ? `Worker 模型：${val}` : 'Worker 模型跟随 CLI 默认',
                                );
                              }}
                            />
                          </div>
                        </div>

                        <div
                          className="flex items-center justify-between gap-3 px-3.5 py-2.5 border-t text-[12px]"
                          style={{ borderColor: 'var(--border-subtle)' }}
                        >
                          <span className="font-medium" style={{ color: 'var(--text-secondary)' }}>
                            上下文窗口
                          </span>
                          <div
                            className="inline-flex items-center p-[2px] rounded-[7px] gap-0.5"
                            style={{ background: 'var(--bg-hover)' }}
                          >
                            {(
                              [
                                { value: 0, label: '跟随' },
                                { value: 128_000, label: '128K' },
                                { value: 200_000, label: '200K' },
                                { value: 1_000_000, label: '1M' },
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
                                      `上下文：${cw.label}`,
                                    );
                                  }}
                                  className="h-[24px] px-2 rounded-[5px] text-[11.5px] font-mono cursor-pointer transition-all"
                                  style={{
                                    background: active ? 'var(--bg-elevated)' : 'transparent',
                                    color: active ? 'var(--text-primary)' : 'var(--text-secondary)',
                                    fontWeight: active ? 550 : 450,
                                    boxShadow: active ? 'var(--shadow-row)' : 'none',
                                  }}
                                >
                                  {cw.label}
                                </button>
                              );
                            })}
                          </div>
                        </div>

                        <div
                          className="flex items-center justify-between gap-3 px-3.5 py-2.5 border-t text-[12px]"
                          style={{ borderColor: 'var(--border-subtle)' }}
                        >
                          <span className="font-medium" style={{ color: 'var(--text-secondary)' }}>
                            推理强度
                          </span>
                          <div
                            className="inline-flex items-center p-[2px] rounded-[7px] gap-0.5"
                            style={{ background: 'var(--bg-hover)' }}
                          >
                            {(
                              [
                                { value: '' as const, label: '跟随' },
                                { value: 'low' as const, label: '低' },
                                { value: 'medium' as const, label: '中' },
                                { value: 'high' as const, label: '高' },
                              ] as const
                            ).map((ef) => {
                              const active = workerDefaultEffort === ef.value;
                              return (
                                <button
                                  key={ef.value || 'inherit'}
                                  type="button"
                                  onClick={() => {
                                    setWorkerDefaultEffort(ef.value);
                                    persistPatch({ workerDefaultEffort: ef.value }, `推理强度：${ef.label}`);
                                  }}
                                  className="h-[24px] px-2.5 rounded-[5px] text-[11.5px] cursor-pointer transition-all"
                                  style={{
                                    background: active ? 'var(--bg-elevated)' : 'transparent',
                                    color: active ? 'var(--text-primary)' : 'var(--text-secondary)',
                                    fontWeight: active ? 550 : 450,
                                    boxShadow: active ? 'var(--shadow-row)' : 'none',
                                  }}
                                >
                                  {ef.label}
                                </button>
                              );
                            })}
                          </div>
                        </div>

                        <div
                          className="flex items-center justify-between gap-3 px-3.5 py-2.5 border-t text-[12px]"
                          style={{ borderColor: 'var(--border-subtle)' }}
                        >
                          <span className="font-medium" style={{ color: 'var(--text-secondary)' }}>
                            Worker 权限
                          </span>
                          <CustomSelect
                            openUp
                            value={workerDefaultPermissionMode}
                            options={workerPermOptions}
                            onChange={(val) => {
                              const pm = val as '' | PermissionMode;
                              setWorkerDefaultPermissionMode(pm);
                              const lbl = workerPermOptions.find((o) => o.value === val)?.label || val;
                              persistPatch({ workerDefaultPermissionMode: pm }, `Worker 权限：${lbl}`);
                            }}
                          />
                        </div>
                      </div>
                    )}
                  </div>
                </div>
              </div>
            )}

            {/* ==================== TAB 3: CLI 与模型 (Master-Detail) ==================== */}
            {section === 'adapters' && (
              <div className="flex flex-1 min-h-0 w-full">
                {/* Left Master List */}
                <aside
                  className="w-[204px] shrink-0 border-r flex flex-col"
                  style={{ background: 'var(--bg-surface)', borderColor: 'var(--border-subtle)' }}
                >
                  <div className="flex-1 min-h-0 overflow-y-auto px-2 py-2.5">
                    <div
                      className="px-2 pb-1.5 text-[10.5px] font-semibold"
                      style={{ color: 'var(--text-muted)' }}
                    >
                      已就绪 · {readyAdapters.length}
                    </div>
                    <div className="space-y-0.5">
                      {readyAdapters.map((ad) => {
                        const active = !isCreatingNew && ad.id === selectedId;
                        const subModel = getAdapterDisplayDefault(ad) || ad.command;
                        return (
                          <button
                            key={ad.id}
                            type="button"
                            onClick={() => {
                              setIsCreatingNew(false);
                              setSelectedId(ad.id);
                            }}
                            className={`cove-row w-full px-2.5 py-1.5 rounded-[8px] flex items-center gap-2 text-left cursor-pointer ${
                              active ? 'is-active' : ''
                            }`}
                          >
                            <span
                              className="w-[7px] h-[7px] rounded-full shrink-0"
                              style={{ background: 'var(--status-ok-dot)' }}
                            />
                            <div className="min-w-0 flex-1">
                              <div
                                className="text-[12.5px] font-medium truncate"
                                style={{ color: 'var(--text-primary)' }}
                              >
                                {ad.name}
                              </div>
                              <div
                                className="text-[10.5px] font-mono truncate"
                                style={{ color: 'var(--text-muted)' }}
                              >
                                {subModel}
                              </div>
                            </div>
                          </button>
                        );
                      })}
                    </div>

                    {inactiveAdapters.length > 0 && (
                      <div className="mt-3">
                        <button
                          type="button"
                          onClick={() => setShowInactiveCLIs((v) => !v)}
                          className="w-full px-2 py-1 text-[10.5px] font-semibold flex items-center justify-between cursor-pointer hover:text-[var(--text-secondary)]"
                          style={{ color: 'var(--text-muted)' }}
                        >
                          <span>未检出 · {inactiveAdapters.length}</span>
                          <span>{showInactiveCLIs ? '▾' : '▸'}</span>
                        </button>
                        {showInactiveCLIs && (
                          <div className="space-y-0.5 mt-0.5">
                            {inactiveAdapters.map((ad) => {
                              const active = !isCreatingNew && ad.id === selectedId;
                              return (
                                <button
                                  key={ad.id}
                                  type="button"
                                  onClick={() => {
                                    setIsCreatingNew(false);
                                    setSelectedId(ad.id);
                                  }}
                                  className={`cove-row w-full px-2.5 py-1.5 rounded-[8px] flex items-center gap-2 text-left cursor-pointer ${
                                    active ? 'is-active' : ''
                                  }`}
                                >
                                  <span
                                    className="w-[7px] h-[7px] rounded-full shrink-0 opacity-45"
                                    style={{ background: 'var(--text-muted)' }}
                                  />
                                  <div className="min-w-0 flex-1">
                                    <div
                                      className="text-[12.5px] font-medium truncate"
                                      style={{ color: 'var(--text-secondary)' }}
                                    >
                                      {ad.name}
                                    </div>
                                    <div
                                      className="text-[10.5px] truncate"
                                      style={{ color: 'var(--text-muted)' }}
                                    >
                                      未在 PATH 中检出
                                    </div>
                                  </div>
                                </button>
                              );
                            })}
                          </div>
                        )}
                      </div>
                    )}
                  </div>

                  {/* Unified Single Add CLI / Gateway Popover */}
                  <div
                    ref={addCliMenuRef}
                    className="p-2 border-t relative shrink-0"
                    style={{ borderColor: 'var(--border-subtle)' }}
                  >
                    {addCliMenuOpen && (
                      <div
                        className="cove-pop absolute bottom-[calc(100%+4px)] left-2 right-2 p-1 rounded-[10px] z-30 space-y-0.5"
                        style={{ background: 'var(--bg-elevated)', boxShadow: 'var(--shadow-popover)' }}
                      >
                        <button
                          type="button"
                          onClick={() => handleStartNew()}
                          className="w-full px-2.5 py-1.5 rounded-[6px] text-left text-[12px] cursor-pointer hover:bg-[var(--bg-hover)]"
                          style={{ color: 'var(--text-primary)' }}
                        >
                          空白自定义 CLI
                        </button>
                        <button
                          type="button"
                          onClick={() => handleStartGatewayTemplate('deepseek')}
                          className="w-full px-2.5 py-1.5 rounded-[6px] text-left text-[12px] cursor-pointer hover:bg-[var(--bg-hover)]"
                          style={{ color: 'var(--text-primary)' }}
                        >
                          DeepSeek 网关模板
                        </button>
                        <button
                          type="button"
                          onClick={() => handleStartGatewayTemplate('glm')}
                          className="w-full px-2.5 py-1.5 rounded-[6px] text-left text-[12px] cursor-pointer hover:bg-[var(--bg-hover)]"
                          style={{ color: 'var(--text-primary)' }}
                        >
                          智谱 GLM 网关模板
                        </button>
                      </div>
                    )}
                    <button
                      type="button"
                      onClick={() => setAddCliMenuOpen((v) => !v)}
                      className="w-full h-[30px] rounded-[7px] border border-dashed inline-flex items-center justify-center gap-1.5 text-[11.5px] font-medium cursor-pointer transition-colors hover:border-[var(--accent)] hover:text-[var(--accent)]"
                      style={{
                        borderColor: isCreatingNew ? 'var(--accent)' : 'var(--border-strong)',
                        color: isCreatingNew ? 'var(--accent)' : 'var(--text-secondary)',
                      }}
                    >
                      <Plus size={13} />
                      <span>添加 CLI 或网关</span>
                    </button>
                  </div>
                </aside>

                {/* Right Focused Detail */}
                <div className="flex-1 min-w-0 overflow-y-auto px-5 py-4 space-y-4">
                  {/* Top Status Header */}
                  <div
                    className="pb-3.5 border-b flex items-start justify-between gap-3"
                    style={{ borderColor: 'var(--border-subtle)' }}
                  >
                    <div className="min-w-0">
                      <div className="flex items-center gap-2">
                        <span className="text-[14px] font-semibold truncate">
                          {isCreatingNew ? adName || '新建 CLI 预设' : selectedAdapter?.name || adName}
                        </span>
                        <span
                          className="text-[10.5px] font-medium px-2 py-[1px] rounded-full shrink-0"
                          style={{
                            background: isCreatingNew
                              ? 'var(--accent-soft)'
                              : selectedAdapter?.available
                                ? 'var(--status-ok-bg)'
                                : 'var(--bg-hover)',
                            color: isCreatingNew
                              ? 'var(--accent)'
                              : selectedAdapter?.available
                                ? 'var(--status-ok)'
                                : 'var(--text-muted)',
                          }}
                        >
                          {isCreatingNew ? '新建' : selectedAdapter?.available ? '已就绪' : '未检出'}
                        </span>
                      </div>
                      <div
                        className="text-[11px] font-mono mt-1 truncate"
                        style={{ color: 'var(--text-muted)' }}
                        title={selectedAdapter?.resolvedPath || adCommand}
                      >
                        {isCreatingNew
                          ? '填写下方命令或网关环境变量后保存生效'
                          : selectedAdapter?.resolvedPath || selectedAdapter?.command || '尚未配置命令路径'}
                      </div>
                    </div>

                    {!isCreatingNew && selectedAdapter && (
                      <div className="flex items-center gap-1.5 shrink-0">
                        <button
                          type="button"
                          onClick={() => handleStartNew(selectedAdapter)}
                          className="h-7 px-2.5 rounded-[7px] inline-flex items-center gap-1 text-[11.5px] font-medium cursor-pointer hover:bg-[var(--bg-hover)]"
                          style={{
                            background: 'var(--bg-elevated)',
                            boxShadow: 'var(--shadow-card)',
                            color: 'var(--text-secondary)',
                          }}
                        >
                          <Copy size={11.5} />
                          <span>克隆</span>
                        </button>
                        {!selectedAdapter.builtin && (
                          <button
                            type="button"
                            onClick={handleDeleteCurrentAdapter}
                            className="h-7 px-2.5 rounded-[7px] inline-flex items-center gap-1 text-[11.5px] font-medium cursor-pointer hover:opacity-85"
                            style={{
                              background: 'var(--status-err-bg)',
                              color: 'var(--status-err)',
                            }}
                          >
                            <Trash2 size={11.5} />
                            <span>删除</span>
                          </button>
                        )}
                      </div>
                    )}
                  </div>

                  {/* Available Models Quick Picker */}
                  {!isCreatingNew && selectedAdapter && selectedAdapter.kind !== 'shell' && (
                    <div>
                      <div className="flex items-center justify-between gap-2 mb-2">
                        <span className="text-[11.5px] font-semibold" style={{ color: 'var(--text-muted)' }}>
                          可用模型（点击设为默认覆盖）
                        </span>
                        {onRefreshAdapterModels && (
                          <button
                            type="button"
                            onClick={handleRefreshSelectedModels}
                            disabled={refreshingModels}
                            className="h-6 px-2 rounded-[6px] inline-flex items-center gap-1 text-[11px] font-medium cursor-pointer hover:text-[var(--text-primary)] disabled:opacity-50"
                            style={{ background: 'var(--bg-hover)', color: 'var(--text-secondary)' }}
                          >
                            <RefreshCw size={11} className={refreshingModels ? 'animate-spin' : ''} />
                            <span>重新探测</span>
                          </button>
                        )}
                      </div>
                      <div
                        className="rounded-[12px] p-3"
                        style={{ background: 'var(--bg-surface)', boxShadow: 'inset 0 0 0 1px var(--border)' }}
                      >
                        {discoveredModelsList.length > 0 ? (
                          <div className="flex flex-wrap gap-1.5">
                            {discoveredModelsList.map((m) => {
                              const picked = adDefaultModel === m.id;
                              return (
                                <button
                                  key={m.id}
                                  type="button"
                                  disabled={saving}
                                  onClick={() => handleQuickPickDefaultModel(m.id)}
                                  className="h-[26px] px-2.5 rounded-[7px] font-mono text-[11.5px] inline-flex items-center gap-1 cursor-pointer transition-all"
                                  style={{
                                    background: picked ? 'var(--accent-soft)' : 'var(--bg-elevated)',
                                    color: picked ? 'var(--accent)' : 'var(--text-secondary)',
                                    boxShadow: picked
                                      ? 'inset 0 0 0 1px var(--accent-border)'
                                      : 'var(--shadow-card)',
                                    fontWeight: picked ? 550 : 400,
                                  }}
                                  title="点击设为默认覆盖模型（再点取消）"
                                >
                                  <span>{m.id}</span>
                                </button>
                              );
                            })}
                          </div>
                        ) : (
                          <div className="text-[12px]" style={{ color: 'var(--text-muted)' }}>
                            {selectedAdapter.available
                              ? '暂未探测到模型，可点击「重新探测」或在下方高级参数中手动补充。'
                              : '未在 PATH 中检出该 CLI，可在下方高级参数填写绝对路径后保存。'}
                          </div>
                        )}
                      </div>
                    </div>
                  )}

                  {/* Collapsible Disclosure: Command Parameters & Isolated Env Vars */}
                  <div
                    className="rounded-[12px]"
                    style={{ background: 'var(--bg-surface)', boxShadow: 'inset 0 0 0 1px var(--border)' }}
                  >
                    <button
                      type="button"
                      onClick={() => setCliAdvOpen((v) => !v)}
                      className={`w-full px-3.5 py-2.5 flex items-center justify-between text-[12.5px] font-medium cursor-pointer transition-colors hover:bg-[var(--bg-hover)] ${
                        cliAdvOpen ? 'rounded-t-[12px]' : 'rounded-[12px]'
                      }`}
                      style={{ color: 'var(--text-secondary)' }}
                    >
                      <span>高级命令参数与隔离环境变量</span>
                      <ChevronRight
                        size={14}
                        className="transition-transform"
                        style={{
                          color: 'var(--text-muted)',
                          transform: cliAdvOpen ? 'rotate(90deg)' : 'none',
                        }}
                      />
                    </button>

                    {cliAdvOpen && (
                      <form
                        onSubmit={handleSaveAdapterForm}
                        className="p-3.5 border-t rounded-b-[12px] space-y-3"
                        style={{ background: 'var(--bg-canvas)', borderColor: 'var(--border-subtle)' }}
                      >
                        <div className="grid grid-cols-1 sm:grid-cols-2 gap-2.5">
                          <div>
                            <label className="block text-[11px] font-medium mb-1" style={{ color: 'var(--text-muted)' }}>
                              显示名称
                            </label>
                            <input
                              type="text"
                              required
                              value={adName}
                              onChange={(e) => setAdName(e.target.value)}
                              className="w-full h-[30px] px-2.5 rounded-[8px] border text-[12px] outline-none"
                              style={{ background: 'var(--bg-surface)', borderColor: 'var(--border-strong)' }}
                            />
                          </div>
                          <div>
                            <label className="block text-[11px] font-medium mb-1" style={{ color: 'var(--text-muted)' }}>
                              可执行命令 / 绝对路径
                            </label>
                            <input
                              type="text"
                              required
                              value={adCommand}
                              onChange={(e) => setAdCommand(e.target.value)}
                              placeholder="如 claude 或 D:\tools\agent.exe"
                              className="w-full h-[30px] px-2.5 rounded-[8px] border text-[11.5px] font-mono outline-none"
                              style={{ background: 'var(--bg-surface)', borderColor: 'var(--border-strong)' }}
                            />
                          </div>
                          <div>
                            <label className="block text-[11px] font-medium mb-1" style={{ color: 'var(--text-muted)' }}>
                              协议类型
                            </label>
                            <CustomSelect
                              value={adKind}
                              options={PROTOCOL_OPTIONS}
                              minWidth={170}
                              onChange={setAdKind}
                            />
                          </div>
                          <div>
                            <label className="block text-[11px] font-medium mb-1" style={{ color: 'var(--text-muted)' }}>
                              默认附加参数（空格分隔）
                            </label>
                            <input
                              type="text"
                              value={adArgs}
                              onChange={(e) => setAdArgs(e.target.value)}
                              placeholder="可选"
                              className="w-full h-[30px] px-2.5 rounded-[8px] border text-[11.5px] font-mono outline-none"
                              style={{ background: 'var(--bg-surface)', borderColor: 'var(--border-strong)' }}
                            />
                          </div>
                          <div>
                            <label className="block text-[11px] font-medium mb-1" style={{ color: 'var(--text-muted)' }}>
                              默认模型覆盖
                            </label>
                            <input
                              type="text"
                              value={adDefaultModel}
                              onChange={(e) => setAdDefaultModel(e.target.value)}
                              placeholder="留空跟随 CLI 默认"
                              className="w-full h-[30px] px-2.5 rounded-[8px] border text-[11.5px] font-mono outline-none"
                              style={{ background: 'var(--bg-surface)', borderColor: 'var(--border-strong)' }}
                            />
                          </div>
                          <div>
                            <label className="block text-[11px] font-medium mb-1" style={{ color: 'var(--text-muted)' }}>
                              手动补充模型（逗号分隔）
                            </label>
                            <input
                              type="text"
                              value={adModels.replace(/\n+/g, ', ')}
                              onChange={(e) => setAdModels(e.target.value)}
                              placeholder="如 deepseek-reasoner"
                              className="w-full h-[30px] px-2.5 rounded-[8px] border text-[11.5px] font-mono outline-none"
                              style={{ background: 'var(--bg-surface)', borderColor: 'var(--border-strong)' }}
                            />
                          </div>
                        </div>

                        {isCreatingNew && (
                          <div>
                            <label className="block text-[11px] font-medium mb-1" style={{ color: 'var(--text-muted)' }}>
                              预设唯一 ID
                            </label>
                            <input
                              type="text"
                              required
                              value={adId}
                              onChange={(e) => setAdId(e.target.value)}
                              className="w-full h-[30px] px-2.5 rounded-[8px] border text-[11.5px] font-mono outline-none"
                              style={{ background: 'var(--bg-surface)', borderColor: 'var(--border-strong)' }}
                            />
                          </div>
                        )}

                        {/* Isolated Env Vars */}
                        <div className="pt-3 border-t space-y-2" style={{ borderColor: 'var(--border-subtle)' }}>
                          <div className="flex items-center justify-between gap-2">
                            <span className="text-[11.5px] font-semibold" style={{ color: 'var(--text-muted)' }}>
                              会话隔离环境变量（不污染系统环境）
                            </span>
                            <div className="flex items-center gap-2">
                              {envRows.length > 0 && (
                                <button
                                  type="button"
                                  onClick={() => setShowSecrets((v) => !v)}
                                  className="inline-flex items-center gap-1 text-[11px] cursor-pointer hover:text-[var(--text-primary)]"
                                  style={{ color: 'var(--text-muted)' }}
                                >
                                  {showSecrets ? <EyeOff size={12} /> : <Eye size={12} />}
                                  <span>{showSecrets ? '隐藏密钥' : '显示密钥'}</span>
                                </button>
                              )}
                              <button
                                type="button"
                                onClick={() => setEnvRows((rows) => [...rows, { key: '', value: '' }])}
                                className="h-6 px-2 rounded-[6px] text-[11px] font-medium cursor-pointer hover:text-[var(--text-primary)]"
                                style={{ background: 'var(--bg-hover)', color: 'var(--text-secondary)' }}
                              >
                                + 添加变量
                              </button>
                            </div>
                          </div>

                          {envRows.length === 0 ? (
                            <div
                              className="px-3 py-2 rounded-[8px] border border-dashed text-[11.5px]"
                              style={{ borderColor: 'var(--border)', color: 'var(--text-muted)' }}
                            >
                              暂无自定义变量（可配置 ANTHROPIC_BASE_URL、ANTHROPIC_AUTH_TOKEN、HTTP_PROXY 等）
                            </div>
                          ) : (
                            <div className="space-y-1.5">
                              {envRows.map((row, idx) => (
                                <div key={idx} className="flex items-center gap-1.5">
                                  <input
                                    type="text"
                                    value={row.key}
                                    onChange={(e) =>
                                      setEnvRows((prev) =>
                                        prev.map((r, i) => (i === idx ? { ...r, key: e.target.value } : r)),
                                      )
                                    }
                                    placeholder="KEY"
                                    className="w-[44%] h-[28px] px-2 rounded-[7px] border text-[11.5px] font-mono outline-none"
                                    style={{ background: 'var(--bg-surface)', borderColor: 'var(--border-strong)' }}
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
                                    className="flex-1 h-[28px] px-2 rounded-[7px] border text-[11.5px] font-mono outline-none"
                                    style={{ background: 'var(--bg-surface)', borderColor: 'var(--border-strong)' }}
                                  />
                                  <button
                                    type="button"
                                    onClick={() => setEnvRows((prev) => prev.filter((_, i) => i !== idx))}
                                    className="w-7 h-7 rounded-[7px] inline-flex items-center justify-center hover:text-red-500 cursor-pointer shrink-0"
                                    style={{ color: 'var(--text-muted)' }}
                                  >
                                    <Trash2 size={12.5} />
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
                            className="h-[30px] px-3.5 rounded-[8px] text-[12px] font-medium cursor-pointer hover:opacity-90 disabled:opacity-55 transition-opacity"
                            style={{ background: 'var(--ink-bg)', color: 'var(--ink-fg)' }}
                          >
                            {isCreatingNew ? '创建预设' : '保存更改'}
                          </button>
                        </div>
                      </form>
                    )}
                  </div>
                </div>
              </div>
            )}

            {/* ==================== TAB 4: SKILLS ==================== */}
            {section === 'skills' && (
              <SkillsSettingsPanel
                onFlashNotice={flashNotice}
                onConfigUpdated={() => onReloadConfig?.()}
                onCountChange={(enabled, total) => setSkillCount({ enabled, total })}
              />
            )}

            {/* ==================== TAB 5: 外部编辑器 ==================== */}
            {section === 'editors' && (
              <div className="space-y-5 max-w-[620px]">
                <div>
                  <div className="text-[11.5px] font-semibold mb-2" style={{ color: 'var(--text-muted)' }}>
                    默认编辑器
                  </div>
                  <div
                    className="rounded-[12px] overflow-hidden"
                    style={{ background: 'var(--bg-surface)', boxShadow: 'inset 0 0 0 1px var(--border)' }}
                  >
                    {editors.map((ed, idx) => {
                      const active = defaultEditor === ed.id;
                      return (
                        <button
                          key={ed.id}
                          type="button"
                          onClick={() => {
                            setDefaultEditor(ed.id);
                            void persistPatch({ defaultEditor: ed.id }, `默认编辑器：${ed.name}`);
                          }}
                          className="w-full min-h-[50px] px-3 py-2 flex items-center gap-2.5 cursor-pointer transition-colors hover:bg-[var(--bg-hover)]"
                          style={{
                            borderTop: idx > 0 ? '1px solid var(--border-subtle)' : 'none',
                          }}
                        >
                          <EditorLogo id={ed.id} size={20} />
                          <div className="flex-1 min-w-0 text-left">
                            <div
                              className="flex items-center gap-1.5 text-[12.5px] font-semibold"
                              style={{ color: 'var(--text-primary)' }}
                            >
                              <span className="truncate">{ed.name}</span>
                              {ed.id === 'explorer' ? (
                                <span
                                  className="text-[9px] font-semibold leading-none px-1 py-0.5 rounded shrink-0"
                                  style={{ background: 'var(--bg-hover)', color: 'var(--text-muted)' }}
                                >
                                  系统内置
                                </span>
                              ) : ed.available ? (
                                <span
                                  className="text-[9px] font-semibold leading-none px-1 py-0.5 rounded shrink-0"
                                  style={{ background: 'var(--status-ok-bg)', color: 'var(--status-ok)' }}
                                >
                                  已检测
                                </span>
                              ) : (
                                <span
                                  className="text-[9px] font-semibold leading-none px-1 py-0.5 rounded shrink-0"
                                  style={{ background: 'var(--status-warn-bg)', color: 'var(--status-warn)' }}
                                >
                                  未检测
                                </span>
                              )}
                            </div>
                            <div
                              className="mt-0.5 font-mono text-[10.5px] truncate"
                              style={{ color: 'var(--text-muted)' }}
                              title={ed.path || ed.name}
                            >
                              {ed.id === 'explorer'
                                ? '打开系统文件管理器'
                                : ed.path || '未找到启动器，请安装后重新检测'}
                            </div>
                          </div>
                          <span
                            className="w-4 h-4 rounded-full shrink-0 grid place-items-center"
                            style={{
                              background: active ? 'var(--accent)' : 'transparent',
                              boxShadow: active ? 'none' : 'inset 0 0 0 1.5px var(--border-strong)',
                              color: '#fff',
                            }}
                          >
                            {active && <Check size={9.5} strokeWidth={2.6} />}
                          </span>
                        </button>
                      );
                    })}
                  </div>
                  {defaultEditor !== 'explorer' &&
                    !editors.find((ed) => ed.id === defaultEditor)?.available && (
                      <div className="mt-1.5 text-[10.5px] leading-relaxed" style={{ color: 'var(--status-warn)' }}>
                        当前默认编辑器未检测到启动器，顶部按钮会暂时回退到可用的编辑器。
                      </div>
                    )}
                </div>

                <div>
                  <div className="text-[11.5px] font-semibold mb-2" style={{ color: 'var(--text-muted)' }}>
                    启动器检测
                  </div>
                  <div
                    className="rounded-[12px] px-3 py-2.5 flex items-center gap-2.5"
                    style={{ background: 'var(--bg-surface)', boxShadow: 'inset 0 0 0 1px var(--border)' }}
                  >
                    <span
                      className="w-[7px] h-[7px] rounded-full shrink-0"
                      style={{
                        background:
                          readyEditorCount > 0 ? 'var(--status-ok-dot)' : 'var(--status-warn-dot)',
                        boxShadow:
                          readyEditorCount > 0
                            ? '0 0 0 3px var(--status-ok-bg)'
                            : '0 0 0 3px var(--status-warn-bg)',
                      }}
                    />
                    <div className="flex-1 min-w-0">
                      <div className="text-[12px] font-medium" style={{ color: 'var(--text-primary)' }}>
                        {readyEditorCount > 0
                          ? `已检测到 ${readyEditorCount} 个可用编辑器`
                          : '尚未检测到可用 IDE'}
                      </div>
                      <div className="text-[10.5px] mt-0.5" style={{ color: 'var(--text-muted)' }}>
                        PATH · JetBrains Toolbox · Program Files
                      </div>
                    </div>
                    <button
                      type="button"
                      disabled={refreshingEditors}
                      onClick={handleRefreshEditors}
                      className="h-6 px-2 rounded-[6px] inline-flex items-center gap-1 text-[11px] font-medium cursor-pointer hover:bg-[var(--bg-hover)] disabled:opacity-50 shrink-0"
                      style={{
                        background: 'var(--bg-elevated)',
                        boxShadow: 'inset 0 0 0 1px var(--border)',
                        color: 'var(--text-secondary)',
                      }}
                    >
                      <RefreshCw size={11.5} className={refreshingEditors ? 'animate-spin' : ''} />
                      <span>重新检测</span>
                    </button>
                  </div>
                </div>

                <div className="flex items-center gap-1.5 text-[10.5px]" style={{ color: 'var(--text-muted)' }}>
                  <Shield size={12} />
                  <span>默认编辑器仅保存在本机 config.json，不会上传。</span>
                </div>
              </div>
            )}

            {/* ==================== TAB 6: 存储与系统 ==================== */}
            {section === 'system' && (
              <div className="space-y-5 max-w-[620px]">
                {/* Group 1: 便携存储 */}
                <div>
                  <div className="text-[11.5px] font-semibold mb-2" style={{ color: 'var(--text-muted)' }}>
                    便携存储（零注册表 · 零 AppData）
                  </div>
                  <div
                    className="rounded-[12px]"
                    style={{ background: 'var(--bg-surface)', boxShadow: 'inset 0 0 0 1px var(--border)' }}
                  >
                    <div className="px-3.5 py-3.5 flex items-center justify-between gap-3">
                      <div className="min-w-0">
                        <div className="text-[13px] font-medium">统一数据目录</div>
                        <div
                          className="text-[12.5px] font-mono font-medium mt-0.5 truncate"
                          style={{ color: 'var(--text-primary)' }}
                          title={configRes.dataDir}
                        >
                          {configRes.dataDir}
                        </div>
                      </div>
                      <div className="flex items-center gap-1.5 shrink-0">
                        <button
                          type="button"
                          onClick={() => handleCopyPath('data', configRes.dataDir)}
                          className="cove-btn-ghost w-7 h-7 rounded-[7px] inline-flex items-center justify-center cursor-pointer"
                          style={{
                            color: copiedPathKey === 'data' ? 'var(--status-ok)' : 'var(--text-muted)',
                          }}
                          title="复制路径"
                        >
                          {copiedPathKey === 'data' ? <Check size={13.5} /> : <Copy size={13.5} />}
                        </button>
                        <button
                          type="button"
                          disabled={relocatingDir}
                          onClick={handlePickAndRelocateDataDir}
                          className="h-7 px-2.5 rounded-[7px] inline-flex items-center gap-1.5 text-[12px] font-medium cursor-pointer hover:bg-[var(--bg-hover)] disabled:opacity-50"
                          style={{
                            background: 'var(--bg-elevated)',
                            boxShadow: 'var(--shadow-card)',
                            color: 'var(--text-primary)',
                          }}
                        >
                          <FolderOpen size={12.5} />
                          <span>{relocatingDir ? '切换中...' : '更改目录'}</span>
                        </button>
                      </div>
                    </div>

                    <div
                      className="px-3.5 py-1.5 border-t rounded-b-[12px]"
                      style={{ background: 'var(--bg-canvas)', borderColor: 'var(--border-subtle)' }}
                    >
                      {(
                        [
                          { key: 'cfg', label: '配置文件', val: configRes.configPath },
                          { key: 'ws', label: 'Worktrees', val: configRes.workspacesDir },
                        ] as const
                      ).map((row) => (
                        <div key={row.key} className="py-1.5 flex items-center justify-between gap-2 text-[11.5px]">
                          <span className="w-[74px] shrink-0" style={{ color: 'var(--text-muted)' }}>
                            {row.label}
                          </span>
                          <span
                            className="font-mono truncate flex-1"
                            style={{ color: 'var(--text-secondary)' }}
                            title={row.val}
                          >
                            {row.val}
                          </span>
                          <button
                            type="button"
                            onClick={() => handleCopyPath(row.key, row.val)}
                            className="h-6 px-2 rounded-[6px] text-[11px] font-medium cursor-pointer shrink-0 hover:text-[var(--text-primary)]"
                            style={{ background: 'var(--bg-hover)', color: 'var(--text-secondary)' }}
                          >
                            {copiedPathKey === row.key ? '已复制' : '复制'}
                          </button>
                        </div>
                      ))}
                    </div>
                  </div>
                </div>

                {/* Group 2: Collapsible Advanced Runtime */}
                <div
                  className="rounded-[12px]"
                  style={{ background: 'var(--bg-surface)', boxShadow: 'inset 0 0 0 1px var(--border)' }}
                >
                  <button
                    type="button"
                    onClick={() => setSysAdvOpen((v) => !v)}
                    className={`w-full px-3.5 py-2.5 flex items-center justify-between text-[12.5px] font-medium cursor-pointer transition-colors hover:bg-[var(--bg-hover)] ${
                      sysAdvOpen ? 'rounded-t-[12px]' : 'rounded-[12px]'
                    }`}
                    style={{ color: 'var(--text-secondary)' }}
                  >
                    <span>高级运行环境（Git 路径与本地端口）</span>
                    <ChevronRight
                      size={14}
                      className="transition-transform"
                      style={{
                        color: 'var(--text-muted)',
                        transform: sysAdvOpen ? 'rotate(90deg)' : 'none',
                      }}
                    />
                  </button>

                  {sysAdvOpen && (
                    <form
                      onSubmit={handleSaveSystemFields}
                      className="p-3.5 border-t rounded-b-[12px] space-y-3"
                      style={{ background: 'var(--bg-canvas)', borderColor: 'var(--border-subtle)' }}
                    >
                      <div className="grid grid-cols-1 sm:grid-cols-2 gap-3">
                        <div>
                          <label className="block text-[11px] font-medium mb-1" style={{ color: 'var(--text-muted)' }}>
                            自定义 git.exe 路径（可选）
                          </label>
                          <input
                            type="text"
                            value={gitPath}
                            onChange={(e) => setGitPath(e.target.value)}
                            placeholder="留空自动从 PATH 查找"
                            className="w-full h-[30px] px-2.5 rounded-[8px] border text-[11.5px] font-mono outline-none"
                            style={{ background: 'var(--bg-surface)', borderColor: 'var(--border-strong)' }}
                          />
                        </div>
                        <div>
                          <label className="block text-[11px] font-medium mb-1" style={{ color: 'var(--text-muted)' }}>
                            本机监听端口（0 = 自动分配）
                          </label>
                          <input
                            type="number"
                            min={0}
                            max={65535}
                            value={port}
                            onChange={(e) => setPort(e.target.value)}
                            className="w-full h-[30px] px-2.5 rounded-[8px] border text-[11.5px] font-mono outline-none"
                            style={{ background: 'var(--bg-surface)', borderColor: 'var(--border-strong)' }}
                          />
                        </div>
                      </div>

                      <div className="flex justify-end">
                        <button
                          type="submit"
                          disabled={saving}
                          className="h-[30px] px-3.5 rounded-[8px] text-[12px] font-medium cursor-pointer hover:opacity-90 disabled:opacity-55 transition-opacity"
                          style={{ background: 'var(--ink-bg)', color: 'var(--ink-fg)' }}
                        >
                          保存
                        </button>
                      </div>
                    </form>
                  )}
                </div>

                {/* Group 3: 服务控制 */}
                <div>
                  <div className="text-[11.5px] font-semibold mb-2" style={{ color: 'var(--text-muted)' }}>
                    服务控制
                  </div>
                  <div
                    className="rounded-[12px]"
                    style={{ background: 'var(--bg-surface)', boxShadow: 'inset 0 0 0 1px var(--border)' }}
                  >
                    <div className="px-3.5 py-3 flex items-center justify-between gap-4">
                      <div className="min-w-0">
                        <div className="text-[13px] font-medium">停止 MArc 本地服务</div>
                        <div className="text-[11.5px] mt-0.5" style={{ color: 'var(--text-muted)' }}>
                          优雅关闭所有运行中的会话并退出托盘进程
                        </div>
                      </div>
                      <button
                        type="button"
                        onClick={async () => {
                          if (!window.confirm('确定要优雅退出 MArc 本地服务并关闭所有运行中的会话吗？')) return;
                          try {
                            await api.shutdownServer();
                            flashNotice('正在安全退出 MArc 服务...');
                          } catch {
                            flashNotice('服务已停止');
                          }
                        }}
                        className="h-7 px-3 rounded-[7px] inline-flex items-center gap-1.5 text-[12px] font-medium cursor-pointer hover:opacity-85 shrink-0"
                        style={{
                          background: 'var(--status-err-bg)',
                          color: 'var(--status-err)',
                          boxShadow: 'inset 0 0 0 1px rgba(200,40,41,0.22)',
                        }}
                      >
                        <Power size={12.5} />
                        <span>退出服务</span>
                      </button>
                    </div>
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
