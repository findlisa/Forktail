import type {
  AdapterConfig,
  AdapterStatus,
  AttachmentItem,
  ChatMessage,
  ConfigResponse,
  CoveConfig,
  DiffResult,
  EditorId,
  EffortLevel,
  ExternalEditor,
  FileChange,
  FSListResult,
  HealthInfo,
  LiveTurnSnapshot,
  MergeReadiness,
  ModelCatalog,
  ModelInfo,
  NotificationItem,
  PermissionMode,
  PromptTemplateItem,
  Repo,
  Session,
  SkillItem,
  ViewMode,
  WorkerSummary,
  WorkspaceCleanupItem,
  WorkspaceFileContent,
  WorkspaceFileEntry,
  Worktree,
} from './types';

async function request<T>(path: string, init?: RequestInit): Promise<T> {
  const isFormData = typeof FormData !== 'undefined' && init?.body instanceof FormData;
  const headers: Record<string, string> = isFormData
    ? { ...(init?.headers as Record<string, string> | undefined) }
    : {
        'Content-Type': 'application/json',
        ...(init?.headers as Record<string, string> | undefined),
      };

  const res = await fetch(path, {
    credentials: 'same-origin',
    ...init,
    headers,
  });

  const text = await res.text();
  let data: any = null;
  if (text) {
    try {
      data = JSON.parse(text);
    } catch {
      data = { error: text };
    }
  }
  if (!res.ok) {
    const msg = data?.error || `HTTP ${res.status}`;
    throw new Error(msg);
  }
  return data as T;
}

/**
 * Extracts `#token=<authToken>` from URL hash if present, exchanges it for an HttpOnly
 * SameSite=Strict session cookie via POST /api/auth/session, and strips the hash.
 */
export async function bootstrapAuth(): Promise<HealthInfo> {
  const hash = window.location.hash || '';
  const match = hash.match(/token=([a-fA-F0-9]+)/);
  if (match && match[1]) {
    const token = match[1];
    try {
      await request('/api/auth/session', {
        method: 'POST',
        body: JSON.stringify({ token }),
      });
    } finally {
      window.history.replaceState(null, '', window.location.pathname + window.location.search);
    }
  }
  return api.health();
}

export function wsURL(path: string): string {
  const proto = window.location.protocol === 'https:' ? 'wss:' : 'ws:';
  return `${proto}//${window.location.host}${path}`;
}

export function getAdapterModelInfos(ad?: AdapterStatus | null): ModelInfo[] {
  if (!ad) return [];
  const seen = new Set<string>();
  const out: ModelInfo[] = [];
  for (const m of ad.discoveredModels || []) {
    const id = (m.id || '').trim();
    if (!id || seen.has(id)) continue;
    seen.add(id);
    out.push(m);
  }
  for (const raw of ad.models || []) {
    const id = (raw || '').trim();
    if (!id || seen.has(id)) continue;
    seen.add(id);
    out.push({ id, source: 'custom' });
  }
  return out;
}

export function getAdapterDisplayDefault(ad?: AdapterStatus | null): string {
  if (!ad) return '';
  return ad.defaultModel || ad.detectedDefault || '';
}

export const api = {
  health: () => request<HealthInfo>('/api/health'),

  listNotifications: async () =>
    (await request<{ notifications?: NotificationItem[] }>('/api/notifications')).notifications ?? [],
  readNotification: (id: string) =>
    request<{ notification?: NotificationItem; ok?: boolean }>(`/api/notifications/${encodeURIComponent(id)}/read`, {
      method: 'POST',
    }),
  readAllNotifications: () =>
    request<{ ok: boolean }>('/api/notifications/read-all', {
      method: 'POST',
    }),

  getConfig: () => request<ConfigResponse>('/api/config'),
  updateConfig: (cfg: CoveConfig) =>
    request<ConfigResponse>('/api/config', {
      method: 'PUT',
      body: JSON.stringify(cfg),
    }),
  listEditors: async () =>
    (await request<{ editors?: ExternalEditor[] }>('/api/editors')).editors ?? [],
  openInEditor: (payload: { editorId: EditorId; repoId?: string; worktreeId?: string }) =>
    request<{ ok?: boolean; editorId?: EditorId; path?: string; target?: string }>('/api/editors/open', {
      method: 'POST',
      body: JSON.stringify(payload),
    }),
  setDataDir: (dataDir: string, markOnboarded = true) =>
    request<ConfigResponse & { relocated: boolean }>('/api/system/data-dir', {
      method: 'POST',
      body: JSON.stringify({ dataDir, markOnboarded }),
    }),
  shutdownServer: () =>
    request<{ shuttingDown: boolean }>('/api/system/shutdown', {
      method: 'POST',
    }),
  listSkills: () =>
    request<{ skills: SkillItem[]; templates: PromptTemplateItem[]; skillsDir: string }>('/api/skills'),
  createSkill: (id: string, content: string) =>
    request<{ skill: SkillItem }>('/api/skills', {
      method: 'POST',
      body: JSON.stringify({ id, content }),
    }),
  updateSkill: (id: string, patch: { enabled?: boolean; content?: string }) =>
    request<{ skill?: SkillItem; config?: CoveConfig }>(`/api/skills/${encodeURIComponent(id)}`, {
      method: 'PUT',
      body: JSON.stringify(patch),
    }),
  deleteSkill: (id: string) =>
    request<{ reset?: boolean; deleted?: boolean }>(`/api/skills/${encodeURIComponent(id)}`, {
      method: 'DELETE',
    }),
  getLeadMemory: (repoId: string) =>
    request<{ repoId: string; memory: string; path: string }>(
      `/api/repos/${encodeURIComponent(repoId)}/lead/memory`,
    ),
  putLeadMemory: (repoId: string, memory: string) =>
    request<{ repoId: string; memory: string }>(
      `/api/repos/${encodeURIComponent(repoId)}/lead/memory`,
      {
        method: 'PUT',
        body: JSON.stringify({ memory }),
      },
    ),
  uploadAvatar: async (role: 'lead' | 'user' | 'worker', file: File) => {
    const form = new FormData();
    form.append('file', file, file.name || `${role}-avatar.png`);
    return request<{ role: string; url: string; config: CoveConfig }>(
      `/api/avatars/${encodeURIComponent(role)}`,
      {
        method: 'POST',
        body: form,
      },
    );
  },

  listRepos: async () => (await request<{ repos?: Repo[] }>('/api/repos')).repos ?? [],
  addRepo: async (rootPath: string, name?: string) =>
    (
      await request<{ repo: Repo }>('/api/repos', {
        method: 'POST',
        body: JSON.stringify({ rootPath, name }),
      })
    ).repo,
  deleteRepo: (id: string) => request<{ deleted: boolean }>(`/api/repos/${encodeURIComponent(id)}`, { method: 'DELETE' }),
  patchRepo: async (
    id: string,
    patch: { leadAdapterId?: string; leadModel?: string; permissionMode?: PermissionMode },
  ) =>
    (
      await request<{ repo: Repo }>(`/api/repos/${encodeURIComponent(id)}`, {
        method: 'PATCH',
        body: JSON.stringify(patch),
      })
    ).repo,
  ensureRepoLead: async (
    repoId: string,
    opts?: { adapterId?: string; model?: string; permissionMode?: PermissionMode },
  ) =>
    request<{ session: Session; worktree: Worktree; repo: Repo }>(
      `/api/repos/${encodeURIComponent(repoId)}/lead`,
      {
        method: 'POST',
        body: JSON.stringify(opts || {}),
      },
    ),
  listBranches: async (repoId: string) => {
    const res = await request<{ branches?: string[]; defaultBranch?: string }>(
      `/api/repos/${encodeURIComponent(repoId)}/branches`,
    );
    return { branches: res.branches ?? [], defaultBranch: res.defaultBranch ?? '' };
  },
  searchRepoFiles: async (repoId: string, q = '') =>
    (
      await request<{ files?: WorkspaceFileEntry[] }>(
        `/api/repos/${encodeURIComponent(repoId)}/files?q=${encodeURIComponent(q)}`,
      )
    ).files ?? [],
  readRepoFile: (repoId: string, path: string, worktreeId?: string) => {
    const qs = new URLSearchParams({ path });
    if (worktreeId) qs.set('worktreeId', worktreeId);
    return request<WorkspaceFileContent>(`/api/repos/${encodeURIComponent(repoId)}/file?${qs.toString()}`);
  },
  listRepoWorkspaces: async (repoId: string) =>
    (await request<{ worktrees?: WorkspaceCleanupItem[] }>(`/api/repos/${encodeURIComponent(repoId)}/workspaces`))
      .worktrees ?? [],
  cleanupRepoWorkspaces: (repoId: string, payload: { worktreeIds?: string[]; force?: boolean; pruneOnly?: boolean }) =>
    request<{ deletedIds: string[]; failed: { id: string; name: string; error: string }[]; pruned: boolean }>(
      `/api/repos/${encodeURIComponent(repoId)}/cleanup`,
      {
        method: 'POST',
        body: JSON.stringify(payload),
      },
    ),

  listFS: (path = '') =>
    request<FSListResult>(`/api/fs/list${path ? `?path=${encodeURIComponent(path)}` : ''}`),
  pickFolder: (initialPath?: string) =>
    request<{ path: string; cancelled: boolean }>('/api/fs/pick-folder', {
      method: 'POST',
      body: JSON.stringify({ initialPath: initialPath || '' }),
    }),

  listWorktrees: async (repoId?: string) => {
    const q = repoId ? `?repoId=${encodeURIComponent(repoId)}` : '';
    return (await request<{ worktrees?: Worktree[] }>(`/api/worktrees${q}`)).worktrees ?? [];
  },
  createWorktree: async (payload: { repoId: string; name: string; branch?: string; baseBranch?: string }) =>
    (
      await request<{ worktree: Worktree }>('/api/worktrees', {
        method: 'POST',
        body: JSON.stringify(payload),
      })
    ).worktree,
  deleteWorktree: (id: string, force = false) =>
    request<{ deleted: boolean }>(`/api/worktrees/${encodeURIComponent(id)}?force=${force ? 'true' : 'false'}`, {
      method: 'DELETE',
    }),
  listChanges: async (worktreeId: string, scope: 'working' | 'branch' = 'working') =>
    (
      await request<{ files?: FileChange[] }>(
        `/api/worktrees/${encodeURIComponent(worktreeId)}/diff${scope === 'branch' ? '?scope=branch' : ''}`,
      )
    ).files ?? [],
  restoreWorktreeFile: (worktreeId: string, file: string) =>
    request<{ restored: boolean; file: string }>(`/api/worktrees/${encodeURIComponent(worktreeId)}/restore`, {
      method: 'POST',
      body: JSON.stringify({ file }),
    }),
  getMergeStatus: (worktreeId: string) =>
    request<MergeReadiness>(`/api/worktrees/${encodeURIComponent(worktreeId)}/merge-status`),
  mergeWorktree: (worktreeId: string) =>
    request<{ merged: boolean; merge: MergeReadiness }>(
      `/api/worktrees/${encodeURIComponent(worktreeId)}/merge`,
      { method: 'POST', body: '{}' },
    ),
  getFileDiff: (worktreeId: string, file: string, scope: 'working' | 'branch' = 'working') => {
    const qs = new URLSearchParams({ file });
    if (scope === 'branch') qs.set('scope', 'branch');
    return request<DiffResult>(`/api/worktrees/${encodeURIComponent(worktreeId)}/diff?${qs.toString()}`);
  },
  searchWorktreeFiles: async (worktreeId: string, q = '') =>
    (
      await request<{ files?: WorkspaceFileEntry[] }>(
        `/api/worktrees/${encodeURIComponent(worktreeId)}/files?q=${encodeURIComponent(q)}`,
      )
    ).files ?? [],
  readWorktreeFile: (worktreeId: string, path: string) =>
    request<WorkspaceFileContent>(
      `/api/worktrees/${encodeURIComponent(worktreeId)}/file?path=${encodeURIComponent(path)}`,
    ),

  listWorkers: async (opts?: { repoId?: string; parentSessionId?: string }) => {
    const params = new URLSearchParams();
    if (opts?.repoId) params.set('repoId', opts.repoId);
    if (opts?.parentSessionId) params.set('parentSessionId', opts.parentSessionId);
    const qs = params.toString();
    return (await request<{ workers?: WorkerSummary[] }>(`/api/orchestration/workers${qs ? '?' + qs : ''}`)).workers ?? [];
  },
  createWorker: (payload: {
    repoId?: string;
    parentSessionId?: string;
    name: string;
    adapterId?: string;
    model?: string;
    baseBranch?: string;
    permissionMode?: PermissionMode;
    prompt?: string;
  }) =>
    request<{ session: Session; worktree: Worktree; warning?: string }>('/api/orchestration/workers', {
      method: 'POST',
      body: JSON.stringify(payload),
    }),
  sendWorker: (sessionId: string, prompt: string) =>
    request<{ session: Session }>(`/api/orchestration/workers/${encodeURIComponent(sessionId)}/send`, {
      method: 'POST',
      body: JSON.stringify({ prompt }),
    }),

  listAdapters: async (refresh = false) =>
    (await request<{ adapters?: AdapterStatus[] }>(`/api/adapters${refresh ? '?refresh=1' : ''}`)).adapters ?? [],
  refreshAdapterModels: async (id: string) =>
    request<{ catalog: ModelCatalog; adapters: AdapterStatus[] }>(
      `/api/adapters/${encodeURIComponent(id)}/models/refresh`,
      { method: 'POST' },
    ),
  saveAdapter: async (adapter: AdapterConfig) =>
    (
      await request<{ adapter: AdapterConfig; adapters: AdapterStatus[] }>(
        `/api/adapters/${encodeURIComponent(adapter.id)}`,
        {
          method: 'PUT',
          body: JSON.stringify(adapter),
        },
      )
    ).adapters,
  createAdapter: async (adapter: AdapterConfig) =>
    (
      await request<{ adapter: AdapterConfig; adapters: AdapterStatus[] }>('/api/adapters', {
        method: 'POST',
        body: JSON.stringify(adapter),
      })
    ).adapters,
  deleteAdapter: async (id: string) =>
    (
      await request<{ deleted: boolean; adapters: AdapterStatus[] }>(`/api/adapters/${encodeURIComponent(id)}`, {
        method: 'DELETE',
      })
    ).adapters,

  listSessions: async (worktreeId?: string) => {
    const q = worktreeId ? `?worktreeId=${encodeURIComponent(worktreeId)}` : '';
    return (await request<{ sessions?: Session[] }>(`/api/sessions${q}`)).sessions ?? [];
  },
  createSession: async (payload: {
    worktreeId: string;
    adapterId: string;
    title?: string;
    mode?: ViewMode;
    model?: string;
    permissionMode?: PermissionMode;
    effort?: EffortLevel;
    contextWindow?: number;
    cols?: number;
    rows?: number;
  }) =>
    (
      await request<{ session: Session }>('/api/sessions', {
        method: 'POST',
        body: JSON.stringify(payload),
      })
    ).session,
  patchSession: async (
    id: string,
    patch: {
      adapterId?: string;
      title?: string;
      mode?: ViewMode;
      model?: string;
      permissionMode?: PermissionMode;
      effort?: EffortLevel;
      contextWindow?: number;
    },
  ) =>
    (
      await request<{ session: Session }>(`/api/sessions/${encodeURIComponent(id)}`, {
        method: 'PATCH',
        body: JSON.stringify(patch),
      })
    ).session,
  stopSession: (id: string) =>
    request<{ stopped: boolean; session: Session }>(`/api/sessions/${encodeURIComponent(id)}/stop`, {
      method: 'POST',
    }),
  recallMessage: (sessionId: string, messageId?: string) =>
    request<{ recalled: ChatMessage; messages: ChatMessage[]; session: Session; deletedCount: number }>(
      `/api/sessions/${encodeURIComponent(sessionId)}/recall`,
      {
        method: 'POST',
        body: JSON.stringify(messageId ? { messageId } : {}),
      },
    ),
  compactSession: (id: string) =>
    request<{ session: Session; memory: string; message: ChatMessage }>(
      `/api/sessions/${encodeURIComponent(id)}/compact`,
      { method: 'POST' },
    ),
  deleteSession: (id: string) =>
    request<{ deleted: boolean }>(`/api/sessions/${encodeURIComponent(id)}`, {
      method: 'DELETE',
    }),
  summarizeSessionTitle: (id: string, prompt: string, updateWorktree = false) =>
    request<{ scheduled: boolean }>(`/api/sessions/${encodeURIComponent(id)}/summarize-title`, {
      method: 'POST',
      body: JSON.stringify({ prompt, updateWorktree }),
    }),

  uploadAttachment: async (sessionId: string, file: File): Promise<AttachmentItem> => {
    const form = new FormData();
    form.append('file', file, file.name || 'attachment.png');
    const res = await request<{ attachment: AttachmentItem }>(
      `/api/sessions/${encodeURIComponent(sessionId)}/attachments`,
      {
        method: 'POST',
        body: form,
      },
    );
    return res.attachment;
  },

  listMessages: async (sessionId: string) =>
    (await request<{ messages?: ChatMessage[] }>(`/api/sessions/${encodeURIComponent(sessionId)}/messages`)).messages ?? [],
  listMessagesWithState: async (sessionId: string) => {
    const res = await request<{ messages?: ChatMessage[]; activeTurn?: LiveTurnSnapshot }>(
      `/api/sessions/${encodeURIComponent(sessionId)}/messages`,
    );
    return {
      messages: res.messages ?? [],
      activeTurn: res.activeTurn ?? null,
    };
  },
  sendMessage: (
    sessionId: string,
    prompt: string,
    opts?: {
      model?: string;
      permissionMode?: PermissionMode;
      effort?: EffortLevel;
      attachments?: AttachmentItem[];
    },
  ) =>
    request<{ userMessage: ChatMessage; assistantMessage: ChatMessage }>(
      `/api/sessions/${encodeURIComponent(sessionId)}/messages`,
      {
        method: 'POST',
        body: JSON.stringify({
          prompt,
          model: opts?.model,
          permissionMode: opts?.permissionMode,
          effort: opts?.effort,
          attachments: opts?.attachments,
        }),
      },
    ),
};
