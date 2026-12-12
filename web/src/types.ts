export type ViewMode = 'chat' | 'terminal';
export type ThemeMode = 'light' | 'dark';
export type FontPreset = 'modern' | 'clean' | 'serif' | 'system';
export type TimelineStyle = 'verbs' | 'compact' | 'counts';
export type AccentPreset = 'indigo' | 'teal' | 'clay';
export type PermissionMode = 'plan' | 'default' | 'acceptEdits' | 'bypassPermissions';
export type EffortLevel = 'low' | 'medium' | 'high';
export type EditorId = 'idea' | 'vscode' | 'explorer';

export interface ExternalEditor {
  id: EditorId;
  name: string;
  available: boolean;
  path?: string;
  source?: string;
}

export interface AdapterConfig {
  id: string;
  name: string;
  kind: string;
  command: string;
  defaultArgs: string[];
  models: string[];
  defaultModel?: string;
  env: Record<string, string>;
  builtin?: boolean;
}

export interface ModelInfo {
  id: string;
  name?: string;
  contextWindow?: number;
  source?: string; // api | cli | config | cache | custom | alias
}

export interface AdapterStatus extends AdapterConfig {
  available: boolean;
  resolvedPath?: string;
  discoveredModels?: ModelInfo[];
  detectedDefault?: string;
  modelSources?: string[];
  modelErrors?: string[];
  modelsFetchedAt?: number;
}

export interface ModelCatalog {
  adapterId: string;
  models: ModelInfo[];
  defaultModel?: string;
  sources: string[];
  errors?: string[];
  fetchedAt: number;
  authoritative?: boolean;
}

export interface CoveConfig {
  port: number;
  autoOpenBrowser: boolean;
  gitPath: string;
  workspacesDir: string;
  defaultViewMode: ViewMode;
  defaultPermissionMode: PermissionMode;
  leadStrictOrchestration: boolean;
  leadAutoReport: boolean;
  leadDisplayName?: string;
  leadAvatar?: string;
  userAvatar?: string;
  workerAvatar?: string;
  fontPreset?: FontPreset;
  timelineStyle?: TimelineStyle;
  accentPreset?: AccentPreset;
  notifyDesktop?: boolean;
  notifySound?: boolean;
  notifyWorkerDone?: boolean;
  responseLanguage?: 'zh-CN' | 'auto' | 'en';
  defaultEditor?: EditorId;
  workerModelStrategy?: 'inherit' | 'fixed';
  workerDefaultAdapterId?: string;
  workerDefaultModel?: string;
  workerDefaultEffort?: '' | EffortLevel;
  workerDefaultContextWindow?: number; // 0 = inherit Lead, -1 = CLI auto, >0 = tokens
  workerDefaultPermissionMode?: '' | PermissionMode;
  disabledSkills?: string[];
  onboardingCompleted?: boolean;
  theme: ThemeMode;
  adapters: Record<string, AdapterConfig>;
}

export interface ConfigResponse {
  config: CoveConfig;
  dataDir: string;
  configPath: string;
  workspacesDir: string;
}

export interface HealthInfo {
  status: string;
  version: string;
  dataDir: string;
  workspacesDir: string;
  authenticated: boolean;
  git: {
    available: boolean;
    path?: string;
    version?: string;
  };
}

export interface Repo {
  id: string;
  name: string;
  rootPath: string;
  defaultBranch: string;
  isGit?: boolean;
  color: string;
  leadAdapterId?: string;
  leadModel?: string;
  permissionMode?: PermissionMode;
  createdAt: number;
}

export interface Worktree {
  id: string;
  repoId: string;
  name: string;
  branch: string;
  path: string;
  isLead?: boolean;
  createdAt: number;
}

export interface TodoItem {
  id: string;
  content: string;
  status: 'pending' | 'in_progress' | 'completed' | string;
  activeForm?: string;
}

export interface Session {
  id: string;
  worktreeId: string;
  adapterId: string;
  title: string;
  pid?: number;
  status: 'starting' | 'running' | 'waiting' | 'idle' | 'exited' | string;
  mode: ViewMode;
  model: string;
  permissionMode: PermissionMode;
  effort: EffortLevel;
  todosJson: string;
  cliSession?: string;
  contextWindow?: number;
  contextTokens?: number;
  role?: 'lead' | 'worker' | string;
  parentSessionId?: string;
  exitCode?: number;
  logPath: string;
  createdAt: number;
  updatedAt: number;
}

export interface Step {
  /** Position in the assistant text, counted in Unicode code points. */
  textOffset?: number;
  id: string;
  kind: 'tool' | 'thought' | 'command' | 'info' | 'error' | 'compact' | string;
  name: string;
  input?: string;
  output?: string;
  status: 'running' | 'done' | 'error' | string;
  elapsedSeconds?: number;
  heartbeat?: boolean;
}

export interface MessageAction {
  id: string;
  label: string;
  description?: string;
  style: 'primary' | 'secondary' | 'ghost' | string;
	kind: 'set_permission_and_reply' | 'reply' | 'open_worker' | string;
  permissionMode?: PermissionMode;
  replyText?: string;
  workerSessionId?: string;
  worktreeId?: string;
  nonBlocking?: boolean;
}

export interface AttachmentItem {
  id: string;
  type?: 'image' | 'file' | 'file_ref' | string;
  sessionId?: string;
  name: string;
  filename?: string;
  path?: string;
  mimeType?: string;
  size?: number;
  url?: string;
}

export interface MessageUsage {
  inputTokens?: number;
  outputTokens?: number;
  cacheReadTokens?: number;
  cacheCreationTokens?: number;
  contextWindow?: number;
  estimated?: boolean;
}

export interface WorkspaceFileEntry {
  path: string;
  name: string;
  size: number;
  ext: string;
}

export interface WorkspaceFileContent {
  path: string;
  name: string;
  ext: string;
  size: number;
  content: string;
  truncated: boolean;
  binary: boolean;
  sourceWorktree?: string;
  sourceBranch?: string;
}

export interface WorkerSummary {
  session: Session;
  worktree: Worktree;
  status: string;
  branch: string;
  changedFiles: number;
  additions: number;
  deletions: number;
  changedPaths: string[];
  gitStatusAvailable: boolean;
  latestSummary: string;
}

export interface MergeReadiness {
  canMerge: boolean;
  sourceBranch: string;
  targetBranch: string;
  reason?: string;
}

export interface ChatMessage {
  id: string;
  sessionId: string;
  role: 'user' | 'assistant' | 'system';
  content: string;
  stepsJson: string;
  actionsJson?: string;
  attachmentsJson?: string;
  usageJson?: string;
  model: string;
  durationMs?: number;
  createdAt: number;
}

export interface FileChange {
  path: string;
  status: string;
  additions: number;
  deletions: number;
  hunks?: number;
  untracked: boolean;
}

export interface DiffResult {
  path: string;
  diff: string;
  truncated: boolean;
  untracked: boolean;
}

export interface ServerEvent {
  type: string;
  payload: any;
}

export interface LiveTurnSnapshot {
  sessionId: string;
  messageId: string;
  content: string;
  stepsJson: string;
  progress?: {
    toolUseId?: string;
    parentToolUseId?: string;
    toolName?: string;
    elapsedSeconds?: number;
    heartbeat?: boolean;
  };
  startedAt: number;
  updatedAt: number;
}

export interface LiveProgress {
  messageId?: string;
  toolUseId?: string;
  parentToolUseId?: string;
  toolName?: string;
  elapsedSeconds?: number;
  heartbeat?: boolean;
  startedAt: number;
  updatedAt: number;
}

export interface NotificationItem {
  id: string;
  kind: 'permission' | 'question' | 'error' | 'worker_done' | string;
  sessionId: string;
  worktreeId: string;
  repoId?: string;
  repoName?: string;
  branch?: string;
  sessionTitle?: string;
  sessionRole?: string;
  messageId?: string;
  summary: string;
  changedPaths?: string[];
  changedFiles?: number;
  gitStatusAvailable?: boolean;
  actions?: MessageAction[];
  read: boolean;
  createdAt: number;
}

export interface DirEntry {
  name: string;
  path: string;
  isGit: boolean;
}

export interface FSListResult {
  path: string;
  parent: string;
  isGit?: boolean;
  entries: DirEntry[];
}

export interface WorkspaceCleanupItem {
  worktree: Worktree;
  status: 'running' | 'waiting' | 'idle' | string;
  changedFiles: number;
  additions: number;
  deletions: number;
  existsOnDisk: boolean;
  sessionCount: number;
}

export interface SkillItem {
  id: string;
  name: string;
  description: string;
  source: string;
  category: string;
  roles: string[];
  builtin: boolean;
  customized?: boolean;
  enabled: boolean;
  filePath: string;
  content: string;
}

export interface PromptTemplateItem {
  id: string;
  name: string;
  source: string;
  category?: string;
  description: string;
  content: string;
}
