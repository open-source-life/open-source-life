import { guessMimeFromFilename } from '../drop/ingest';
import type {
	ApiError,
	AuthoredItem,
	BootstrapResponse,
	EventPage,
	OpenAISettings,
	OpenAISettingsUpdate,
	ProxySettings,
	ProxySettingsUpdate,
	ExportJob,
	ExportPage,
	ExportRequest,
	HistoricalUnavailableInfo,
	ImportResult,
	ItemPage,
	WikiEntry,
	WikiSnapshotsResponse,
	WikiTreeResponse,
	XMindWorkbook,
	ConceptsDrawing,
	MediaAttachment,
	MeshPeer,
	MeshStatus,
	MutationOperation,
	OperationResult,
	ProcessingStatus,
	RecordPage,
	SearchScope,
	SSEInvalidation,
	StreamRegistry,
	TimelinePage,
	TimelineRecord,
	TimelineResolution
} from './types';

export class ApiClientError extends Error {
	status: number;
	code: string;
	details?: Record<string, unknown>;

	constructor(status: number, code: string, message: string, details?: Record<string, unknown>) {
		super(message);
		this.name = 'ApiClientError';
		this.status = status;
		this.code = code;
		this.details = details;
	}
}

export function createOperationId(): string {
	if (typeof crypto !== 'undefined' && typeof crypto.randomUUID === 'function') {
		return `op-${crypto.randomUUID()}`;
	}
	return `op-${Date.now().toString(36)}-${Math.random().toString(36).slice(2, 10)}`;
}

export function createStableItemId(prefix = 'item'): string {
	if (typeof crypto !== 'undefined' && typeof crypto.randomUUID === 'function') {
		return `${prefix}-${crypto.randomUUID()}`;
	}
	return `${prefix}-${Date.now().toString(36)}-${Math.random().toString(36).slice(2, 10)}`;
}

interface PendingRead {
	controller: AbortController;
	promise: Promise<unknown>;
	consumers: number;
	settled: boolean;
}

export class OslApiClient {
	private csrfToken = '';
	private basePrefix = '/api/v1';
	private pendingReads = new Map<string, PendingRead>();

	// Only share requests that are still in flight. Completed responses never outlive
	// their data revision, and a refresh after a write/event starts a new request.
	invalidateReads() {
		this.pendingReads.clear();
	}

	// Cancel every in-flight shared read (e.g. on vault switch or sign-out) so responses
	// from the previous vault can never resolve into the new workspace state.
	abortReads() {
		const pending = [...this.pendingReads.values()];
		this.pendingReads.clear();
		for (const read of pending) {
			if (!read.settled) read.controller.abort();
		}
	}

	private read<T>(key: string, send: (signal: AbortSignal) => Promise<T>, signal?: AbortSignal): Promise<T> {
		if (signal?.aborted) return Promise.reject(signal.reason ?? new DOMException('Aborted', 'AbortError'));
		let pending = this.pendingReads.get(key);
		if (!pending) {
			const controller = new AbortController();
			pending = { controller, promise: send(controller.signal), consumers: 0, settled: false };
			this.pendingReads.set(key, pending);
			const current = pending;
			const settled = () => {
				current.settled = true;
				if (this.pendingReads.get(key) === current) this.pendingReads.delete(key);
			};
			void current.promise.then(settled, settled);
		}
		const current = pending;
		current.consumers++;
		return new Promise<T>((resolve, reject) => {
			let done = false;
			const release = () => {
				if (done) return false;
				done = true;
				signal?.removeEventListener('abort', abort);
				current.consumers--;
				return true;
			};
			const abort = () => {
				if (!release()) return;
				reject(signal?.reason ?? new DOMException('Aborted', 'AbortError'));
				// Closing one panel must not cancel the same read used by another panel.
				if (!current.settled && current.consumers === 0) {
					if (this.pendingReads.get(key) === current) this.pendingReads.delete(key);
					current.controller.abort();
				}
			};
			signal?.addEventListener('abort', abort, { once: true });
			void current.promise.then(
				(value) => { if (release()) resolve(value as T); },
				(error) => { if (release()) reject(error); }
			);
		});
	}

	setCsrfToken(token: string | undefined) {
		this.csrfToken = token || '';
	}

	getCsrfToken(): string {
		return this.csrfToken;
	}

	async timer(action: 'start' | 'stop', body: import('./schema').components['schemas']['TimerCommand']) {
		return this.request<import('./schema').components['schemas']['TimerResult']>(`/timer/${action}`,{method:'POST',body});
	}

	async getProcessing(signal?: AbortSignal): Promise<ProcessingStatus> {
		return this.request<ProcessingStatus>('/processing', { signal });
	}

	async getCollectors(signal?: AbortSignal): Promise<import('./types').CollectorsResponse> {
		return this.request('/collectors', { signal });
	}

	async reloadCollectors(): Promise<import('./types').CollectorsResponse> {
		return this.request('/collectors/reload', { method: 'POST' });
	}

	async createCollector(value: {
		id: string;
		name: string;
		source?: string;
		interval?: number;
		group?: string;
		node?: string;
		script?: string;
		script_content?: string;
	}): Promise<import('./types').CollectorItem> {
		return this.request('/collectors', { method: 'POST', body: value });
	}

	async updateCollector(
		id: string,
		value: { interval?: number; enabled?: boolean; name?: string; node?: string; script_content?: string }
	): Promise<import('./types').CollectorItem> {
		return this.request(`/collectors/${encodeURIComponent(id)}`, { method: 'PATCH', body: value });
	}

	async deleteCollector(id: string): Promise<{ status: string; id: string }> {
		return this.request(`/collectors/${encodeURIComponent(id)}`, { method: 'DELETE' });
	}

	async saveCollectorSecrets(
		id: string,
		body: { set?: Record<string, string>; remove?: string[] }
	): Promise<{ status: string; id: string; secret_keys: string[] }> {
		return this.request(`/collectors/${encodeURIComponent(id)}/secrets`, { method: 'PUT', body });
	}

	async previewJournal(body: ReturnType<typeof import('../journal/editor').buildPreviewPayload>, signal: AbortSignal) {
		return this.request<{metrics: import('../journal/model').MeasuredMetric[]}>('/journal/preview', {method:'POST', body, signal});
	}

	async getWeekHistory(
		weekId: string,
		at?: string,
		signal?: AbortSignal
	): Promise<import('../journal/model').WeekHistoryResponse> {
		return this.request(`/journal/weeks/${encodeURIComponent(weekId)}/history`, {
			query: at ? { at } : undefined,
			signal
		});
	}

	async evaluateJournalMetrics(
		weekId: string,
		metrics: Record<string, unknown>[],
		signal?: AbortSignal
	): Promise<{
		results: {
			key: string;
			scope: 'daily' | 'weekly';
			value: number | null;
			values?: (number | null)[];
			referencedSources?: string[];
			error?: string;
		}[];
	}> {
		return this.request('/journal/evaluate', {
			method: 'POST',
			body: { week_id: weekId, metrics },
			signal
		});
	}

	async getWikiTree(at?: string, signal?: AbortSignal, meta = false): Promise<WikiTreeResponse> {
		const query: Record<string, string | undefined> = {};
		if (at) query.at = at;
		if (meta) query.meta = '1';
		return this.request<WikiTreeResponse>('/wiki/tree', {
			query: Object.keys(query).length ? query : undefined,
			signal
		});
	}

	wikiFileUrl(path: string, at?: string): string {
		const params = new URLSearchParams({ path });
		if (at) params.set('at', at);
		return `${this.basePrefix}/wiki/file?${params.toString()}`;
	}

	wikiFileResourceUrl(path: string, resource: string, at?: string): string {
		const params = new URLSearchParams({ path, resource });
		if (at) params.set('at', at);
		return `${this.basePrefix}/wiki/file?${params.toString()}`;
	}

	wikiXMindResourceUrl(path: string, resource: string, at?: string): string {
		return this.wikiFileResourceUrl(path, resource, at);
	}

	async getWikiXMind(path: string, at?: string, signal?: AbortSignal): Promise<XMindWorkbook> {
		const query: Record<string, string | undefined> = { path, format: 'json' };
		if (at) query.at = at;
		return this.request<XMindWorkbook>('/wiki/file', { query, signal });
	}

	async getWikiConcepts(path: string, at?: string, signal?: AbortSignal): Promise<ConceptsDrawing> {
		const query: Record<string, string | undefined> = { path, format: 'json' };
		if (at) query.at = at;
		return this.request<ConceptsDrawing>('/wiki/file', { query, signal });
	}

	wikiZipUrl(at?: string): string {
		if (!at) return `${this.basePrefix}/wiki/snapshot.zip`;
		return `${this.basePrefix}/wiki/snapshot.zip?at=${encodeURIComponent(at)}`;
	}

	async getWikiFileText(path: string, at?: string, signal?: AbortSignal): Promise<string> {
		const res = await fetch(this.wikiFileUrl(path, at), {
			credentials: 'same-origin',
			cache: 'no-store',
			signal
		});
		if (!res.ok) {
			throw new ApiClientError(res.status, `http_${res.status}`, res.statusText || 'Failed to read file');
		}
		return res.text();
	}

	async putWikiFile(
		path: string,
		body: Blob | File | string,
		contentType?: string,
		options?: { onProgress?: (loaded: number, total: number) => void; signal?: AbortSignal; unique?: boolean }
	): Promise<{ file: WikiEntry }> {
		const headers: Record<string, string> = {};
		const mime = contentType || (body instanceof File ? body.type || guessMimeFromFilename(path) : 'text/markdown; charset=utf-8');
		if (mime) headers['Content-Type'] = mime;
		if (this.csrfToken) headers['X-CSRF-Token'] = this.csrfToken;
		const total = typeof body === 'string' ? body.length : body.size;
		options?.onProgress?.(0, total);
		this.invalidateReads();
		try {
			const params = new URLSearchParams({ path });
			if (options?.unique) params.set('unique', '1');
			const res = await this.fetchJSON<{ file: WikiEntry }>(`${this.basePrefix}/wiki/file?${params.toString()}`, {
				method: 'PUT',
				headers,
				body,
				signal: options?.signal,
				credentials: 'same-origin'
			});
			options?.onProgress?.(total, total);
			return res;
		} finally {
			this.invalidateReads();
		}
	}

	async createWikiFolder(path: string): Promise<{ status: string; path: string }> {
		return this.request('/wiki/mkdir', { method: 'POST', body: { path } });
	}

	async renameWikiPath(from: string, to: string): Promise<{ status: string; path: string }> {
		return this.request('/wiki/rename', { method: 'POST', body: { from, to } });
	}

	async deleteWikiPath(path: string): Promise<{ status: string; path: string }> {
		return this.request('/wiki/file', { method: 'DELETE', query: { path } });
	}

	async getWikiSnapshots(
		path?: string,
		limit = 200,
		signal?: AbortSignal
	): Promise<WikiSnapshotsResponse> {
		return this.request<WikiSnapshotsResponse>('/wiki/snapshots', {
			query: { path: path || undefined, limit },
			signal
		});
	}

	async restoreWikiFile(path: string, at: string): Promise<{ file: WikiEntry }> {
		return this.request('/wiki/restore', { method: 'POST', body: { path, at } });
	}

	async getWikiConfig(signal?: AbortSignal): Promise<{ directory: string }> {
		return this.request('/wiki/config', { signal });
	}

	async setWikiConfig(directory: string): Promise<{ directory: string }> {
		return this.request('/wiki/config', { method: 'PUT', body: { directory } });
	}

	async getOpenAISettings(signal?: AbortSignal): Promise<OpenAISettings> {
		return this.request<OpenAISettings>('/settings/openai', { signal });
	}

	async updateOpenAISettings(body: OpenAISettingsUpdate): Promise<OpenAISettings> {
		return this.request<OpenAISettings>('/settings/openai', { method: 'PUT', body });
	}

	async reindexOpenAIEmbeddings(force = false): Promise<OpenAISettings> {
		return this.request<OpenAISettings>('/settings/openai/reindex', {
			method: 'POST',
			body: { force }
		});
	}

	async getProxySettings(signal?: AbortSignal): Promise<ProxySettings> {
		return this.request<ProxySettings>('/settings/proxy', { signal });
	}

	async updateProxySettings(body: ProxySettingsUpdate): Promise<ProxySettings> {
		return this.request<ProxySettings>('/settings/proxy', { method: 'PUT', body });
	}

	async getPreferences(signal?: AbortSignal): Promise<Record<string, unknown>> {
		return this.request<Record<string, unknown>>('/preferences', { signal });
	}

	async getActivePings(signal?: AbortSignal): Promise<import('./types').DevicePingsResponse> {
		return this.request<import('./types').DevicePingsResponse>('/pings', {
			signal,
			query: { active: true, limit: 20 }
		});
	}

	async respondDevicePing(
		id: string,
		body: {
			status: 'acknowledged' | 'dismissed' | 'cancelled';
			device?: string;
			selected_option?: string;
			note?: string;
		}
	): Promise<import('./types').DevicePing> {
		return this.request<import('./types').DevicePing>(`/pings/${encodeURIComponent(id)}/respond`, {
			method: 'POST',
			body
		});
	}

	async getSources():Promise<{items:{id:string;name:string;kind:string;interval:number;freshness:string}[]}>{return this.request('/sources')}
	async getAgents():Promise<{items:{id:string;name:string;sources:string[];streams:string[];actions:string[];created_at?:string;last_used_at?:string;tool_calls?:number;client_name?:string}[]}>{return this.request('/agents')}
	async createAgent(value:{name:string;sources:string[];streams:string[];actions:string[]}):Promise<{token:string}>{return this.request('/agents',{method:'POST',body:value})}
	async revokeAgent(id:string){return this.request(`/agents/${encodeURIComponent(id)}`,{method:'DELETE'})}
	async configureSource(id:string,value:{interval?:number;enabled?:boolean}){return this.request(`/sources/${encodeURIComponent(id)}`,{method:'PATCH',body:value})}

	async controlProcessing(
		id: string,
		action: string,
		settings: { host?: string; daily_limit?: number } = {}
	) {
		return this.request(`/processing/${encodeURIComponent(id)}/actions`, {
			method: 'POST',
			body: { action, ...settings }
		});
	}

	private async request<T>(
		path: string,
		options: {
			method?: string;
			body?: unknown;
			signal?: AbortSignal;
			query?: Record<string, string | number | boolean | undefined | null>;
		} = {}
	): Promise<T> {
		const url = new URL(`${this.basePrefix}${path}`, typeof window !== 'undefined' ? window.location.origin : 'http://127.0.0.1');
		if (options.query) {
			for (const [k, v] of Object.entries(options.query)) {
				if (v !== undefined && v !== null && v !== '') {
					url.searchParams.set(k, String(v));
				}
			}
		}

		const headers: Record<string, string> = {
			Accept: 'application/json'
		};
		const method = options.method || 'GET';
		let bodyStr: string | undefined;

		if (options.body !== undefined) {
			headers['Content-Type'] = 'application/json';
			bodyStr = JSON.stringify(options.body);
		}
		if (method !== 'GET' && method !== 'HEAD' && this.csrfToken) {
			headers['X-CSRF-Token'] = this.csrfToken;
		}

		const send = (signal?: AbortSignal) => this.fetchJSON<T>(url.pathname + url.search, {
			method,
			headers,
			body: bodyStr,
			signal,
			credentials: 'same-origin'
		});
		if (method === 'GET') {
			return this.read(url.pathname + url.search, async signal => {
				try {
					return await send(signal);
				} catch (error) {
					// Collectors can advance the archive while the first page is read.
					// Retry that snapshot once. Only the caller can reset later pages.
					if (signal.aborted || url.searchParams.has('cursor') ||
						!(error instanceof ApiClientError) || error.code !== 'cursor_expired') throw error;
					return send(signal);
				}
			}, options.signal);
		}
		this.invalidateReads();
		try {
			return await send(options.signal);
		} finally {
			// Reads started during a write may still describe its previous revision.
			this.invalidateReads();
		}
	}

	private async fetchJSON<T>(url: string, options: RequestInit): Promise<T> {
		const response = await fetch(url, { cache: 'no-store', ...options });

		if (response.status === 204) {
			return undefined as T;
		}

		const text = await response.text();
		let parsed: unknown = null;
		if (text) {
			try {
				parsed = JSON.parse(text);
			} catch {
				parsed = null;
			}
		}

		if (!response.ok) {
			const errObj = (parsed as { error?: ApiError } | null)?.error;
			throw new ApiClientError(
				response.status,
				errObj?.code || `http_${response.status}`,
				errObj?.message || response.statusText || 'Request failed',
				errObj?.details
			);
		}

		return parsed as T;
	}

	async getBootstrap(signal?: AbortSignal): Promise<BootstrapResponse> {
		const data = await this.request<BootstrapResponse>('/bootstrap', { signal });
		if (!signal?.aborted) this.setCsrfToken(data.csrf_token);
		return data;
	}

	async getStreams(versions: 'current' | 'all' = 'current', signal?: AbortSignal): Promise<StreamRegistry> {
		return this.request<StreamRegistry>('/streams', {
			query: { versions },
			signal
		});
	}

	async getStreamDefinition(
		streamId: string,
		revision: string,
		signal?: AbortSignal
	): Promise<StreamRegistry['streams'][number]> {
		return this.request<StreamRegistry['streams'][number]>(
			`/streams/${encodeURIComponent(streamId)}/definitions/${encodeURIComponent(revision)}`,
			{ signal }
		);
	}

	async getTimeline(
		params: {
			start: string;
			end: string;
			streams?: string[];
			resolution?: TimelineResolution;
			timezone?: string;
			limit?: number;
			cursor?: string;
		},
		signal?: AbortSignal
	): Promise<TimelinePage> {
		return this.request<TimelinePage>('/timeline', {
			query: {
				start: params.start,
				end: params.end,
				streams: params.streams?.length ? params.streams.join(',') : undefined,
				resolution: params.resolution || 'records',
				timezone: params.timezone || Intl.DateTimeFormat().resolvedOptions().timeZone || 'UTC',
				limit: params.limit ?? 200,
				cursor: params.cursor
			},
			signal
		});
	}

	async getTimelineSlots(
		params: {
			start: string;
			end: string;
			streams?: string[];
		},
		signal?: AbortSignal
	): Promise<TimelinePage> {
		return this.request<TimelinePage>('/timeline', {
			query: {
				start: params.start,
				end: params.end,
				streams: params.streams?.length ? params.streams.join(',') : undefined,
				resolution: 'record',
				timezone: Intl.DateTimeFormat().resolvedOptions().timeZone || 'UTC'
			},
			signal
		});
	}

	async search(
		params: {
			q?: string;
			streams?: string[];
			scope?: SearchScope;
			start?: string;
			end?: string;
			limit?: number;
			cursor?: string;
		},
		signal?: AbortSignal
	): Promise<RecordPage> {
		return this.request<RecordPage>('/search', {
			query: {
				q: params.q,
				streams: params.streams?.length ? params.streams.join(',') : undefined,
				scope: params.scope || 'all',
				start: params.start,
				end: params.end,
				limit: params.limit ?? 50,
				cursor: params.cursor
			},
			signal
		});
	}

	async getCollectionItems(
		streamId: string,
		params: {
			q?: string;
			status?: string;
			deleted?: boolean;
			limit?: number;
			cursor?: string;
		} = {},
		signal?: AbortSignal
	): Promise<ItemPage> {
		return this.request<ItemPage>(`/collections/${encodeURIComponent(streamId)}/items`, {
			query: {
				q: params.q,
				status: params.status,
				deleted: params.deleted ? 'true' : undefined,
				limit: params.limit ?? 100,
				cursor: params.cursor
			},
			signal
		});
	}

	async getItem(id: string, revision?: string, signal?: AbortSignal): Promise<AuthoredItem> {
		const path = revision
			? `/items/${encodeURIComponent(id)}/revisions/${encodeURIComponent(revision)}`
			: `/items/${encodeURIComponent(id)}`;
		return this.request<AuthoredItem>(path, { signal });
	}

	async getItemHistory(id: string, cursor?: string, limit = 50, signal?: AbortSignal): Promise<EventPage> {
		return this.request<EventPage>(`/items/${encodeURIComponent(id)}/history`, {
			query: { cursor, limit },
			signal
		});
	}

	async getRecord(id: string, revision?: string, signal?: AbortSignal): Promise<TimelineRecord> {
		const path = revision
			? `/records/${encodeURIComponent(id)}/revisions/${encodeURIComponent(revision)}`
			: `/records/${encodeURIComponent(id)}`;
		return this.request<TimelineRecord>(path, { signal });
	}

	async getRecordHistory(id: string, cursor?: string, limit = 50, signal?: AbortSignal): Promise<RecordPage> {
		return this.request<RecordPage>(`/records/${encodeURIComponent(id)}/history`, {
			query: { cursor, limit },
			signal
		});
	}

	/**
	 * Submits an idempotent operation to POST /api/v1/operations.
	 * Retries transient network errors ONCE with the exact same operation ID.
	 */
	async applyOperation(op: MutationOperation, retries = 1): Promise<OperationResult> {
		try {
			return await this.request<OperationResult>('/operations', {
				method: 'POST',
				body: op
			});
		} catch (err) {
			if (retries > 0 && !(err instanceof ApiClientError)) {
				await new Promise((r) => setTimeout(r, 350));
				return this.applyOperation(op, retries - 1);
			}
			throw err;
		}
	}

	async getMeshStatus(signal?: AbortSignal): Promise<MeshStatus> {
		return this.request<MeshStatus>('/mesh/status', { signal });
	}

	async updateMeshNode(req: { public?: boolean; node_name?: string; sync_exclude?: string[] }): Promise<MeshStatus> {
		return this.request<MeshStatus>('/mesh/node', { method: 'PATCH', body: req });
	}

	async addMeshPeer(req: { url: string; name?: string; cluster_key?: string }): Promise<MeshPeer> {
		return this.request<MeshPeer>('/mesh/peers', { method: 'POST', body: req });
	}

	async removeMeshPeer(id: string): Promise<{ status: string }> {
		return this.request<{ status: string }>(`/mesh/peers/${encodeURIComponent(id)}`, { method: 'DELETE' });
	}

	async syncMesh(): Promise<{ status?: MeshStatus; warning?: string }> {
		return this.request<{ status?: MeshStatus; warning?: string }>('/mesh/sync', { method: 'POST', body: {} });
	}

	async getMediaMetadata(id: string, signal?: AbortSignal): Promise<MediaAttachment> {
		return this.request<MediaAttachment>(`/media/${encodeURIComponent(id)}/metadata`, { signal });
	}

	mediaUrl(id: string): string {
		return `${this.basePrefix}/media/${encodeURIComponent(id)}`;
	}

	async getExports(cursor?: string, limit = 50, signal?: AbortSignal): Promise<ExportPage> {
		return this.request<ExportPage>('/exports', {
			query: { cursor, limit },
			signal
		});
	}

	async createExport(req: ExportRequest): Promise<ExportJob> {
		return this.request<ExportJob>('/exports', {
			method: 'POST',
			body: req
		});
	}

	async importBundle(body: Blob | File, signal?: AbortSignal): Promise<ImportResult> {
		const headers: Record<string, string> = { 'Content-Type': 'application/zip' };
		if (this.csrfToken) headers['X-CSRF-Token'] = this.csrfToken;
		this.invalidateReads();
		try {
			return await this.fetchJSON<ImportResult>(`${this.basePrefix}/exports/import`, {
				method: 'POST',
				headers,
				body,
				signal,
				credentials: 'same-origin'
			});
		} finally {
			this.invalidateReads();
		}
	}

	exportDownloadUrl(id: string): string {
		return `${this.basePrefix}/exports/${encodeURIComponent(id)}/download`;
	}

	async establishLocalSession(capability: string): Promise<void> {
		this.invalidateReads();
		const res = await fetch(`/auth/local?capability=${encodeURIComponent(capability)}`, {
			method: 'GET',
			credentials: 'same-origin'
		});
		if (!res.ok) {
			throw new ApiClientError(res.status, 'invalid_capability', 'Invalid local capability');
		}
		this.invalidateReads();
	}

	async loginWithKey(key: string): Promise<void> {
		this.invalidateReads();
		const res = await fetch('/auth/key', {
			method: 'POST',
			headers: {
				Accept: 'application/json',
				'Content-Type': 'application/json'
			},
			credentials: 'same-origin',
			body: JSON.stringify({ key })
		});
		if (!res.ok) {
			let code = `http_${res.status}`;
			let message = 'Invalid cluster key';
			try {
				const parsed = (await res.json()) as { error?: ApiError };
				if (parsed?.error?.code) code = parsed.error.code;
				if (parsed?.error?.message) message = parsed.error.message;
			} catch {
				// ignore
			}
			throw new ApiClientError(res.status, code, message);
		}
		this.invalidateReads();
	}

	isDesktopApp(): boolean {
		return (
			typeof navigator !== 'undefined' &&
			navigator.userAgent.includes('open-source-life-Desktop')
		);
	}

	async openExternal(url: string): Promise<boolean> {
		const absolute =
			typeof window !== 'undefined' ? new URL(url, window.location.origin).toString() : url;
		if (typeof window !== 'undefined') {
			window.open(absolute, '_blank', 'noopener,noreferrer');
		}
		return true;
	}

	async logout(): Promise<void> {
		this.invalidateReads();
		const headers: Record<string, string> = {};
		if (this.csrfToken) headers['X-CSRF-Token'] = this.csrfToken;
		const res = await fetch('/auth/logout', {
			method: 'POST',
			headers,
			credentials: 'same-origin'
		});
		if (!res.ok && res.status !== 204) {
			throw new ApiClientError(res.status, 'logout_failed', 'Unable to sign out');
		}
		this.setCsrfToken('');
		this.invalidateReads();
	}

	/**
	 * Connects to GET /api/v1/events with resumable cursor, heartbeat watchdog,
	 * and automatic reconnect on network or sleep/wake transitions.
	 */
	connectEvents(callbacks: {
		cursor?: string;
		idleTimeoutMs?: number;
		onInvalidate: (event: SSEInvalidation, eventId: string) => void;
		onReset?: () => void;
		onStatusChange?: (connected: boolean) => void;
	}): () => void {
		if (typeof EventSource === 'undefined') {
			return () => {};
		}

		const idleTimeoutMs = callbacks.idleTimeoutMs ?? 40_000;
		let closed = false;
		let es: EventSource | null = null;
		let retryTimer: ReturnType<typeof setTimeout> | null = null;
		let watchdogTimer: ReturnType<typeof setTimeout> | null = null;
		let backoffMs = 1000;
		let lastCursor = callbacks.cursor || '';
		let lastActivityAt = Date.now();

		const clearWatchdog = () => {
			if (watchdogTimer) {
				clearTimeout(watchdogTimer);
				watchdogTimer = null;
			}
		};

		const forceReconnect = () => {
			if (closed) return;
			clearWatchdog();
			if (retryTimer) {
				clearTimeout(retryTimer);
				retryTimer = null;
			}
			es?.close();
			es = null;
			callbacks.onStatusChange?.(false);
			backoffMs = 1000;
			connect();
		};

		const touchActivity = () => {
			lastActivityAt = Date.now();
			clearWatchdog();
			if (!closed && idleTimeoutMs > 0) {
				watchdogTimer = setTimeout(() => {
					if (!closed && es) {
						forceReconnect();
					}
				}, idleTimeoutMs);
			}
		};

		const connect = () => {
			if (closed) return;
			clearWatchdog();
			const query = lastCursor ? `?cursor=${encodeURIComponent(lastCursor)}` : '';
			es = new EventSource(`${this.basePrefix}/events${query}`);

			es.onopen = () => {
				backoffMs = 1000;
				touchActivity();
				callbacks.onStatusChange?.(true);
			};

			es.addEventListener('ping', () => {
				touchActivity();
			});

			es.addEventListener('invalidate', (ev: MessageEvent) => {
				touchActivity();
				this.invalidateReads();
				if (ev.lastEventId) lastCursor = ev.lastEventId;
				try {
					const payload = JSON.parse(ev.data) as SSEInvalidation;
					callbacks.onInvalidate(payload, ev.lastEventId || '');
				} catch {
					callbacks.onInvalidate({}, ev.lastEventId || '');
				}
			});

			es.addEventListener('reset', () => {
				touchActivity();
				this.invalidateReads();
				lastCursor = '';
				callbacks.onReset?.();
			});

			es.onerror = () => {
				clearWatchdog();
				callbacks.onStatusChange?.(false);
				es?.close();
				es = null;
				if (!closed) {
					retryTimer = setTimeout(() => {
						backoffMs = Math.min(backoffMs * 1.8, 15000);
						connect();
					}, backoffMs);
				}
			};
		};

		const onOnline = () => {
			if (closed) return;
			if (!es || Date.now() - lastActivityAt > 5_000) {
				forceReconnect();
			}
		};
		const onVisible = () => {
			if (closed || (typeof document !== 'undefined' && document.hidden)) return;
			if (!es || Date.now() - lastActivityAt > Math.min(20_000, idleTimeoutMs)) {
				forceReconnect();
			}
		};
		if (typeof window !== 'undefined') {
			window.addEventListener('online', onOnline);
		}
		if (typeof document !== 'undefined') {
			document.addEventListener('visibilitychange', onVisible);
		}

		connect();

		return () => {
			closed = true;
			clearWatchdog();
			if (retryTimer) clearTimeout(retryTimer);
			if (typeof window !== 'undefined') {
				window.removeEventListener('online', onOnline);
			}
			if (typeof document !== 'undefined') {
				document.removeEventListener('visibilitychange', onVisible);
			}
			es?.close();
		};
	}
}

export function extractHistoricalUnavailable(
	err: unknown,
	id: string,
	requestedRevision: string
): HistoricalUnavailableInfo | null {
	if (!(err instanceof ApiClientError)) return null;
	if (err.code === 'historical_unavailable' || (err.status === 404 && requestedRevision)) {
		const details = err.details || {};
		return {
			id,
			requestedRevision,
			message: err.message || 'Historical content unavailable',
			currentItemId:
				typeof details.current_item_id === 'string'
					? details.current_item_id
					: typeof details.item_id === 'string'
						? details.item_id
						: undefined,
			eventMetadata: details
		};
	}
	return null;
}

export const apiClient = new OslApiClient();
