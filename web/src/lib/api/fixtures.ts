import type {
	AuthoredItem,
	BootstrapResponse,
	ExportJob,
	HistoryEvent,
	StreamDefinition,
	TimelineRecord
} from './types';

/**
 * Deterministic fixtures for tests and offline UI verification, including:
 * - Supplied authored collections (notes, hypotheses)
 * - Imported streams (observations metric, location track)
 * - Unfamiliar stream with unknown renderer hint & nested fields (proves generic fallback)
 */
export const FIXTURE_STREAMS: StreamDefinition[] = [
	{
		id: 'notes',
		definition_version: 1,
		label: 'Notes',
		schema_ref: 'document.v1',
		origin: 'authored',
		fields: [
			{ path: 'title', label: 'Title', type: 'string', editable: true, required: true, indexed: true },
		],
		filters: ['text', 'deleted'],
		capabilities: ['list', 'detail', 'history', 'search', 'create', 'update', 'delete', 'export'],
		behaviors: [
			{ kind: 'document', version: 1 },
		],
		display: { renderer: 'markdown', title_field: 'title', color: '#3b82f6' }
	},
	{
		id: 'hypotheses',
		definition_version: 1,
		label: 'Hypotheses',
		schema_ref: 'hypothesis.v1',
		origin: 'authored',
		fields: [
			{ path: 'title', label: 'Title', type: 'string', editable: true, required: true, indexed: true },
			{
				path: 'status',
				label: 'Status',
				type: 'string',
				editable: true,
				enum: ['Draft', 'Active', 'Completed', 'Archived'],
				required: true,
				indexed: true
			}
		],
		filters: ['text', 'deleted'],
		capabilities: ['list', 'detail', 'history', 'search', 'create', 'update', 'delete', 'export'],
		behaviors: [
			{ kind: 'document', version: 1 },
			{
				kind: 'status',
				version: 1,
				field: 'status',
				values: ['Draft', 'Active', 'Completed', 'Archived'],
				transitions: {
					Draft: ['Active', 'Archived'],
					Active: ['Completed', 'Archived'],
					Completed: ['Active', 'Archived'],
					Archived: ['Draft']
				}
			}
		],
		display: { renderer: 'markdown', title_field: 'title', color: '#f59e0b' }
	},
	{
		id: 'observations',
		definition_version: 1,
		label: 'Observations',
		schema_ref: 'measurement.v1',
		origin: 'imported',
		description: 'Typed numeric observations with explicit units and missingness.',
		fields: [
			{ path: 'value', label: 'Value', type: 'number', editable: false, unit: 'bpm', missingness: 'null means unavailable' },
			{ path: 'unit', label: 'Unit', type: 'string', editable: false },
			{ path: 'quality', label: 'Quality', type: 'string', editable: false }
		],
		filters: ['text', 'time', 'undated'],
		capabilities: ['detail', 'history', 'search', 'export'],
		behaviors: [],
		display: { renderer: 'metric', value_field: 'value', title_field: 'title', color: '#ef4444' },
		calculations: [{ id: 'mean', version: 1, field: 'value', unit: 'bpm' }]
	},
	{
		id: 'location.tracks',
		definition_version: 1,
		label: 'Location',
		schema_ref: 'archive.record.v1',
		origin: 'imported',
		fields: [
			{ path: 'location', label: 'Place', type: 'string', editable: false },
			{ path: 'latitude', label: 'Latitude', type: 'number', editable: false, unit: 'deg' },
			{ path: 'longitude', label: 'Longitude', type: 'number', editable: false, unit: 'deg' },
			{ path: 'accuracy', label: 'Accuracy', type: 'number', editable: false, unit: 'm' }
		],
		filters: ['text', 'time'],
		capabilities: ['detail', 'search', 'export'],
		behaviors: [],
		display: { renderer: 'location', title_field: 'location', latitude_field: 'latitude', longitude_field: 'longitude', color: '#14b8a6' }
	},
	{
		id: 'telemetry.unfamiliar',
		definition_version: 2,
		label: 'Ambient Telemetry',
		schema_ref: 'archive.record.v1',
		origin: 'imported',
		description: 'Unfamiliar stream with unknown renderer hint to verify graceful fallback.',
		fields: [
			{ path: 'co2_ppm', label: 'CO2', type: 'number', editable: false, unit: 'ppm' },
			{ path: 'sensor_meta', label: 'Sensor metadata', type: 'object', editable: false }
		],
		filters: ['text', 'time', 'undated'],
		capabilities: ['detail', 'search', 'export'],
		behaviors: [],
		display: { renderer: 'custom_unknown_radar_v9', title_field: 'room', color: '#64748b' }
	}
];

export const FIXTURE_BOOTSTRAP: BootstrapResponse = {
	mode: 'local',
	owner: true,
	device_id: 'mac-fixture-01',
	registry_version: 'fixture-v1',
	capabilities: {
		edit: true,
		media_upload: true,
		offline: true,
		exports: true
	},
	preferences: {
		columnOrder: ['notes', 'hypotheses', 'observations', 'location.tracks', 'telemetry.unfamiliar'],
		pinnedColumns: ['notes']
	},
	coverage: [
		{
			source_id: 'authored',
			checkpoint: '42',
			records: '128',
			complete: true,
			missing: [],
			collected_at: '2026-11-24T08:00:00Z',
			synced_at: '2026-11-24T08:00:00Z'
		},
		{
			source_id: 'media-archive',
			checkpoint: '11',
			records: '320',
			complete: false,
			missing: ['3 videos unavailable offline'],
			collected_at: '2026-11-24T07:45:00Z',
			synced_at: null
		}
	],
	sync: {
		state: 'synced',
		node_id: 'node-main',
		peers: 1,
		connected_peers: 1,
		op_count: 12,
		last_synced_at: '2026-11-24T08:00:00Z'
	},
	version: '0.1.0'
};

export const FIXTURE_ITEMS: AuthoredItem[] = [
	{
		id: 'note-1',
		stream_id: 'notes',
		definition_version: 1,
		revision: 'rev-note-1',
		fields: { title: 'Morning architecture thoughts' },
		body: 'Keep one persistent **Timeline** and one shared sidebar.\n\nRelated: [[principle-1|Simplicity first]] and [[issue-1#Root cause]].',
		created_at: '2026-11-24T06:30:00Z',
		updated_at: '2026-11-24T07:15:00Z',
		deleted: false,
		sync_status: 'synced',
		source_owned: false,
		protected: false
	},
	{
		id: 'hypothesis-1',
		stream_id: 'hypotheses',
		definition_version: 1,
		revision: 'rev-hyp-1',
		fields: { title: 'Weekly focus experiment', status: 'Active' },
		body: '## Hypothesis\nSingle-tasking raises daily focus time.',
		created_at: '2026-11-23T18:00:00Z',
		updated_at: '2026-11-24T08:10:00Z',
		deleted: false,
		sync_status: 'synced',
		source_owned: false,
		protected: false
	}
];

export const FIXTURE_RECORDS: TimelineRecord[] = [
	{
		id: 'rec-hr-1',
		stream_id: 'observations',
		definition_version: 1,
		schema_version: 1,
		origin: 'imported',
		event_time: '2026-11-24T07:30:00Z',
		end_time: null,
		collected_at: '2026-11-24T07:35:00Z',
		revision: 'rev-hr-1',
		payload: { value: 64.5, unit: 'bpm', quality: 'measured', device: 'Mi Band' },
		provenance: { source: 'wearable_import', precision: 'second', original_offset: '+03:00' },
		media: []
	},
	{
		id: 'rec-hr-missing',
		stream_id: 'observations',
		definition_version: 1,
		schema_version: 1,
		origin: 'imported',
		event_time: '2026-11-24T08:00:00Z',
		end_time: null,
		collected_at: '2026-11-24T08:05:00Z',
		revision: 'rev-hr-2',
		payload: { value: null, unit: 'bpm', quality: 'missing' },
		provenance: { source: 'wearable_import', reason: 'sensor_off_wrist' },
		media: []
	},
	{
		id: 'rec-loc-1',
		stream_id: 'location.tracks',
		definition_version: 1,
		schema_version: 1,
		origin: 'imported',
		event_time: '2026-11-24T08:15:00Z',
		end_time: '2026-11-24T08:45:00Z',
		collected_at: '2026-11-24T08:50:00Z',
		revision: 'rev-loc-1',
		payload: { location: 'Gorky Park', latitude: 55.7298, longitude: 37.6012, accuracy: 12 },
		provenance: { source: 'owntracks' },
		media: []
	},
	{
		id: 'rec-unfamiliar-1',
		stream_id: 'telemetry.unfamiliar',
		definition_version: 2,
		schema_version: 1,
		origin: 'imported',
		event_time: '2026-11-24T09:00:00Z',
		end_time: null,
		collected_at: '2026-11-24T09:01:00Z',
		revision: 'rev-unf-1',
		payload: {
			room: 'Study',
			co2_ppm: 612,
			sensor_meta: { firmware: '2.4.1', calibrated: true },
			unexpected_nested: { voc_index: 88, trend: 'steady' }
		},
		provenance: { source: 'local_sensor' },
		media: [
			{
				id: 'media-offline-1',
				mime: 'audio/mp4',
				name: 'ambient-sample.m4a',
				size: '412000',
				local: false,
				remote: true
			}
		]
	},
	{
		id: 'rec-undated-1',
		stream_id: 'notes',
		definition_version: 1,
		schema_version: 1,
		origin: 'authored',
		event_time: null,
		end_time: null,
		collected_at: null,
		revision: 'rev-undated-1',
		payload: { title: 'Undated reading list', body: 'Books without a known event timestamp.' },
		provenance: { event_time_status: 'unknown' },
		media: [],
		item_id: 'note-1'
	}
];

export const FIXTURE_HISTORY: HistoryEvent[] = [
	{
		id: 'ev-1',
		sequence: '10',
		item_id: 'note-1',
		stream_id: 'notes',
		revision: 'rev-note-0',
		kind: 'item.create',
		event_time: '2026-11-24T06:30:00Z',
		accepted_at: '2026-11-24T06:30:02Z',
		operation_id: 'op-hist-0',
		snapshot: {
			title: 'Initial draft',
			body: 'Earlier recorded version of this note.'
		}
	}
];

export const FIXTURE_EXPORT: ExportJob = {
	id: 'exp-20261124-01',
	status: 'ready',
	created_at: '2026-11-24T08:30:00Z',
	download_url: '/api/v1/exports/exp-20261124-01/download',
	manifest: {
		export_id: 'exp-20261124-01',
		created_at: '2026-11-24T08:30:00Z',
		row_count: 142,
		pending_local_changes: 1,
		incomplete_coverage: ['media-archive: 3 videos unavailable offline'],
		checksums: {
			'records.jsonl': 'e3b0c44298fc1c149afbf4c8996fb924',
			'dictionary.json': '9f86d081884c7d659a2feaa0c55ad015'
		}
	}
};
