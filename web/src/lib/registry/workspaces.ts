import type { ComponentProps } from 'svelte';
import type { WorkspaceView } from '../api/types';
import type Icon from '../components/Icon.svelte';

// Keep swipe order, desktop tabs and compact navigation in sync.
export const WORKSPACES = [
	{ value: 'main', label: 'Main', id: 'view-tab-main', mobileIcon: 'file-text' },
	{ value: 'wiki', label: 'Wiki', id: 'view-tab-wiki', mobileIcon: 'book-open' },
	{ value: 'columns', label: 'Columns', id: 'view-tab-columns', mobileIcon: 'columns' },
	{ value: 'timeline', label: 'Timeline', id: 'view-tab-timeline', mobileIcon: 'clock' }
] satisfies { value: WorkspaceView; label: string; id: string; mobileIcon: ComponentProps<typeof Icon>['name'] }[];
