import type { SearchScope, WorkspaceView } from '../api/types';
import { WORKSPACES } from '../registry/workspaces';

export type SidebarRoute =
	| { kind: 'closed' }
	| { kind: 'collection'; streamId: string; status?: string; q?: string; showDeleted?: boolean; focus?: 'title'; tab?: 'timer' | 'interval' | 'summary' }
	| { kind: 'search'; q?: string; scope?: SearchScope; streamId?: string }
	| { kind: 'item'; itemId: string; revision?: string; edit?: boolean }
	| { kind: 'record'; recordId: string; revision?: string; streamId?: string; itemId?: string }
	| { kind: 'streams' }
	| { kind: 'sync' };

export function isMainSidebarRoute(route: SidebarRoute): boolean {
	switch (route.kind) {
		case 'collection':
		case 'search':
		case 'streams':
		case 'sync':
			return true;
		case 'closed':
		case 'item':
		case 'record':
			return false;
	}
}

export interface UrlState {
	workspace?: WorkspaceView;
	/** Center timestamp in ms UTC */
	at?: number;
	/** Pixels per minute */
	zoom?: number;
	sidebar: SidebarRoute;
}

export function parseUrlState(search: string, pathname?: string): UrlState {
	const params = new URLSearchParams(search);
	const state: UrlState = {
		sidebar: { kind: 'closed' }
	};

	const atRaw = params.get('at') || params.get('date');
	if (atRaw) {
		const parsed = /^\d{4}-\d{2}-\d{2}$/.test(atRaw) ? Date.parse(`${atRaw}T12:00:00Z`) : Date.parse(atRaw);
		if (!Number.isNaN(parsed)) state.at = parsed;
	}

	const zoomRaw = params.get('zoom');
	if (zoomRaw) {
		const z = Number(zoomRaw);
		if (Number.isFinite(z) && z > 0) state.zoom = z;
	}

	const workspace = params.get('workspace');
	const destination = WORKSPACES.find(({ value }) => value === workspace);
	if (destination) state.workspace = destination.value;
	else if (pathname && /^\/\d{4}-w(?:0[1-9]|[1-4]\d|5[0-3])\/?$/.test(pathname)) {
		state.workspace = 'main';
	}

	const view = params.get('view');
	if (view === 'collection') {
		const streamId = params.get('stream');
		if (streamId) {
			const focus = params.get('focus') === 'title' ? 'title' : undefined;
			const tabRaw = params.get('tab');
			const tab = tabRaw === 'timer' || tabRaw === 'interval' || tabRaw === 'summary' ? tabRaw : undefined;
			state.sidebar = {
				kind: 'collection',
				streamId,
				status: params.get('status') || undefined,
				q: params.get('q') || undefined,
				showDeleted: params.get('deleted') === 'true',
				...(focus ? { focus } : {}),
				...(tab ? { tab } : {})
			};
		}
	} else if (view === 'search') {
		const scopeRaw = params.get('scope');
		const scope: SearchScope | undefined =
			scopeRaw === 'all' || scopeRaw === 'dated' || scopeRaw === 'undated' ? scopeRaw : undefined;
		state.sidebar = {
			kind: 'search',
			q: params.get('q') || undefined,
			scope,
			streamId: params.get('stream') || undefined
		};
	} else if (view === 'item') {
		const itemId = params.get('item');
		if (itemId) {
			state.sidebar = {
				kind: 'item',
				itemId,
				revision: params.get('rev') || undefined,
				edit: params.get('edit') === '1'
			};
		}
	} else if (view === 'record') {
		const recordId = params.get('record');
		if (recordId) {
			state.sidebar = {
				kind: 'record',
				recordId,
				revision: params.get('rev') || undefined,
				streamId: params.get('stream') || undefined,
				itemId: params.get('item') || undefined
			};
		}
	} else if (view === 'streams') {
		state.sidebar = { kind: 'streams' };
	} else if (view === 'sync') {
		state.sidebar = { kind: 'sync' };
	}

	return state;
}

export function serializeUrlState(state: UrlState): string {
	const params = new URLSearchParams();
	if (state.workspace) params.set('workspace', state.workspace);
	if (state.at !== undefined && Number.isFinite(state.at)) {
		params.set('at', new Date(state.at).toISOString());
	}
	if (state.zoom !== undefined && Number.isFinite(state.zoom)) {
		params.set('zoom', Number(state.zoom.toPrecision(4)).toString());
	}

	const s = state.sidebar;
	if (s.kind !== 'closed') {
		params.set('view', s.kind);
		switch (s.kind) {
			case 'collection':
				params.set('stream', s.streamId);
				if (s.status) params.set('status', s.status);
				if (s.q) params.set('q', s.q);
				if (s.showDeleted) params.set('deleted', 'true');
				if (s.tab) params.set('tab', s.tab);
				break;
			case 'search':
				if (s.q) params.set('q', s.q);
				if (s.scope && s.scope !== 'all') params.set('scope', s.scope);
				if (s.streamId) params.set('stream', s.streamId);
				break;
			case 'item':
				params.set('item', s.itemId);
				if (s.revision) params.set('rev', s.revision);
				if (s.edit) params.set('edit', '1');
				break;
			case 'record':
				params.set('record', s.recordId);
				if (s.revision) params.set('rev', s.revision);
				if (s.streamId) params.set('stream', s.streamId);
				if (s.itemId) params.set('item', s.itemId);
				break;
		}
	}

	const qs = params.toString();
	return qs ? `?${qs}` : '';
}
