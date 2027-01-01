import type { components } from './schema';

export type ApiError = components['schemas']['Error'];
export type FieldDefinition = components['schemas']['Field'];
export type BehaviorDefinition = components['schemas']['Behavior'];
export type StreamDefinition = components['schemas']['Definition'];
export type StreamRegistry = components['schemas']['Registry'];
export type AuthoredItem = components['schemas']['Item'];
export type MediaAttachment = components['schemas']['Media'];
export type TimelineRecord = components['schemas']['Record'];
export type HistoryEvent = components['schemas']['Event'];
export type MutationOperation = components['schemas']['Operation'];
export type OperationResult = components['schemas']['OperationResult'];
export type BootstrapResponse = components['schemas']['Bootstrap'];
export type OverviewBucket = components['schemas']['OverviewBucket'];
export type ItemPage = components['schemas']['ItemPage'];
export type RecordPage = components['schemas']['RecordPage'];
export type EventPage = components['schemas']['EventPage'];
export type TimelinePage = components['schemas']['TimelinePage'];
export type ExportRequest = components['schemas']['ExportRequest'];
export type ExportJob = components['schemas']['Export'];
export type ExportPage = components['schemas']['ExportPage'];
export type ImportResult = components['schemas']['ImportResult'];

export type MeshPeer = components['schemas']['MeshPeer'];

export type MeshNodeOption = components['schemas']['MeshNodeOption'];

export type MeshStatus = components['schemas']['MeshStatus'];

export type TimelineResolution =
	| 'record'
	| 'records'
	| 'hour'
	| '3h'
	| 'period'
	| '12h'
	| 'day'
	| 'week'
	| 'month'
	| 'year'
	| 'decade';

export type SearchScope = 'all' | 'dated' | 'undated';
export type WorkspaceView = 'main' | 'timeline' | 'columns' | 'wiki';

export interface TimelinePreferences {
	columnOrder: string[];
	pinnedColumns: string[];
	hiddenColumns: string[];
	columnWidthScale?: number;
	columnWidths?: Record<string, number>;
	sidebarWidth?: number;
	theme?: 'system' | 'light' | 'dark';
	view?: WorkspaceView;
}

export interface SSEInvalidation {
	item_id?: string;
	stream_id?: string;
	revision?: string;
	kind?: string;
}

export interface HistoricalUnavailableInfo {
	id: string;
	requestedRevision: string;
	message: string;
	currentItemId?: string;
	eventMetadata?: Record<string, unknown>;
}

export type ProcessingJob = components['schemas']['ProcessingJob'];

export type ProcessingStatus = components['schemas']['ProcessingStatus'];

export type CollectorItem = components['schemas']['CollectorItem'];

export type CollectorsResponse = components['schemas']['CollectorsResponse'];

export type WikiEntry = components['schemas']['WikiEntry'];

export type WikiTreeResponse = components['schemas']['WikiTreeResponse'];

export type WikiSnapshot = components['schemas']['WikiSnapshot'];

export type WikiSnapshotsResponse = components['schemas']['WikiSnapshotsResponse'];

export type XMindWorkbook = components['schemas']['XMindWorkbook'];

export type XMindSheet = components['schemas']['XMindSheet'];

export type XMindTopic = components['schemas']['XMindTopic'];

export type XMindRelationship = components['schemas']['XMindRelationship'];

export type ConceptsDrawing = components['schemas']['ConceptsDrawing'];

export type ConceptsStroke = components['schemas']['ConceptsStroke'];

export type ConceptsImage = components['schemas']['ConceptsImage'];

export type ConceptsText = components['schemas']['ConceptsText'];

export type OpenAISettings = components['schemas']['OpenAISettings'];

export type OpenAISettingsUpdate = components['schemas']['OpenAISettingsUpdate'];

export type ProxySettings = components['schemas']['ProxySettings'];

export type ProxySettingsUpdate = components['schemas']['ProxySettingsUpdate'];

export interface DevicePing {
	id: string;
	title?: string;
	message?: string;
	options?: string[];
	selected_option?: string;
	caller?: string;
	mode?: 'ring' | 'ping';
	sound?: 'alarm' | 'ringtone' | 'notification';
	loud?: boolean;
	duration_seconds?: number;
	target_devices?: string[];
	action_path?: string;
	timer_id?: string;
	status: 'ringing' | 'acknowledged' | 'dismissed' | 'cancelled';
	active: boolean;
	created_at: string;
	updated_at: string;
	expires_at?: string;
	handled_by?: string;
	handled_at?: string;
	note?: string;
}

export interface DevicePingsResponse {
	items: DevicePing[];
	node_id?: string;
	node_name?: string;
}
