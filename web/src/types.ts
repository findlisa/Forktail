export type ViewMode = 'chat' | 'terminal';
export type ThemeMode = 'light' | 'dark';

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
  createdAt: number;
}

export interface Worktree {
  id: string;
  repoId: string;
  name: string;
  branch: string;
  path: string;
  createdAt: number;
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
  cliSession?: string;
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
}

export interface ChatMessage {
  id: string;
  sessionId: string;
  role: 'user' | 'assistant';
  content: string;
  stepsJson: string;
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
