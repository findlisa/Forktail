export type ViewMode = 'chat' | 'terminal';
export type ThemeMode = 'light' | 'dark';
export type PermissionMode = 'plan' | 'default' | 'acceptEdits' | 'bypassPermissions';
export type EffortLevel = 'low' | 'medium' | 'high';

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

export interface AdapterStatus extends AdapterConfig {
  available: boolean;
  resolvedPath?: string;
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
  color: string;
  leadAdapterId?: string;
  leadModel?: string;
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
  id: string;
  kind: 'tool' | 'thought' | 'command' | 'info' | 'error' | string;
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
  kind: 'set_permission_and_reply' | 'reply' | 'switch_terminal' | 'open_worker' | string;
  permissionMode?: PermissionMode;
  replyText?: string;
  workerSessionId?: string;
  worktreeId?: string;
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
}

export interface WorkerSummary {
  session: Session;
  worktree: Worktree;
  status: string;
  branch: string;
  changedFiles: number;
  additions: number;
  deletions: number;
  latestSummary: string;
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
