import { describe, expect, it } from 'vitest';
import { FIXTURE_RECORDS, FIXTURE_STREAMS } from '../api/fixtures';
import {
	allowedStatusTransitions,
	definitionForReference,
	editableFields,
	extractCoordinates,
	extractRecordNumericValue,
	extractRecordTitle,
	partitionPayloadFields,
	resolveRenderer
} from './stream';
import { resolveOrderedStreams } from '../timeline/layout';

describe('registry-driven streams', () => {
	it('does not reinterpret a hashed record through a current or mismatched definition', () => {
		const current = { ...FIXTURE_STREAMS[0], revision: 'current-hash' };
		const historical = { ...current, revision: 'historical-hash', unit: 'historical-unit' };
		expect(definitionForReference(current, 'historical-hash', undefined)).toBeUndefined();
		expect(definitionForReference(current, 'historical-hash', current)).toBeUndefined();
		expect(definitionForReference(current, 'historical-hash', historical)).toBe(historical);
		expect(definitionForReference(current, undefined, undefined)).toBe(current);
	});
	it('falls back to generic structured renderer for unknown renderer hints', () => {
		const unfamiliar = FIXTURE_STREAMS.find((s) => s.id === 'telemetry.unfamiliar')!;
		expect(resolveRenderer(unfamiliar)).toBe('structured');

		const rec = FIXTURE_RECORDS.find((r) => r.stream_id === 'telemetry.unfamiliar')!;
		const { declared, extra } = partitionPayloadFields(rec.payload, unfamiliar.fields);
		expect(declared.find((d) => d.field.path === 'co2_ppm')?.value).toBe(612);
		expect(extra.find((e) => e.key === 'unexpected_nested')?.value).toEqual({
			voc_index: 88,
			trend: 'steady'
		});
	});

	it('preserves column order and pinned preferences by immutable stream ID after renaming', () => {
		const renamed = FIXTURE_STREAMS.map((s) =>
			s.id === 'observations' ? { ...s, label: 'Biometric Telemetry (Renamed)' } : s
		);
		const ordered = resolveOrderedStreams(
			renamed,
			['observations', 'notes', 'hypotheses'],
			['observations'],
			['location.tracks']
		);
		expect(ordered[0].stream.id).toBe('observations');
		expect(ordered[0].stream.label).toBe('Biometric Telemetry (Renamed)');
		expect(ordered[0].pinned).toBe(true);
		expect(ordered.some((o) => o.stream.id === 'location.tracks')).toBe(false);
	});

	it('derives status transitions purely from stream behavior definition', () => {
		const hypDef = FIXTURE_STREAMS.find((s) => s.id === 'hypotheses')!;
		expect(allowedStatusTransitions(hypDef, 'Draft')).toEqual(['Active', 'Archived']);
		expect(allowedStatusTransitions(hypDef, 'Active')).toEqual(['Completed', 'Archived']);
		expect(allowedStatusTransitions(hypDef, 'Completed')).toEqual(['Active', 'Archived']);
		expect(allowedStatusTransitions(hypDef, 'Archived')).toEqual(['Draft']);
	});

	it('strips protection metadata keys from editable fields', () => {
		const tamperedDef = {
			...FIXTURE_STREAMS.find((s) => s.id === 'notes')!,
			fields: [
				...FIXTURE_STREAMS.find((s) => s.id === 'notes')!.fields,
				{ path: 'source_owned', label: 'Source owned', type: 'boolean' as const, editable: true },
				{ path: 'protected', label: 'Protected', type: 'boolean' as const, editable: true }
			]
		};
		const editable = editableFields(tamperedDef).map((f) => f.path);
		expect(editable).not.toContain('source_owned');
		expect(editable).not.toContain('protected');
	});

	it('extracts metric null missingness, coordinates, and record titles generically', () => {
		const obsDef = FIXTURE_STREAMS.find((s) => s.id === 'observations')!;
		const measured = FIXTURE_RECORDS.find((r) => r.id === 'rec-hr-1')!;
		const missing = FIXTURE_RECORDS.find((r) => r.id === 'rec-hr-missing')!;

		expect(extractRecordNumericValue(measured, obsDef)).toBe(64.5);
		expect(extractRecordNumericValue(missing, obsDef)).toBeNull();
		expect(extractRecordTitle(missing, obsDef)).toBe('Missing');

		const locDef = FIXTURE_STREAMS.find((s) => s.id === 'location.tracks')!;
		const locRec = FIXTURE_RECORDS.find((r) => r.id === 'rec-loc-1')!;
		expect(extractCoordinates(locRec, locDef)).toEqual({
			lat: 55.7298,
			lon: 37.6012,
			accuracy: 12,
			label: 'Gorky Park'
		});
	});
});
