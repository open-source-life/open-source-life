import { describe, expect, it } from 'vitest';
import {
	formatHistoryEventKind,
	humanizeKey,
	isCodeLike,
	isEmail,
	isEmptyValue,
	isFactList,
	isHandle,
	isIsoDate,
	isTimezone,
	resolveSemanticBadge,
	shortUrl,
	truncateCode,
	visibleEntries
} from './structured';

describe('DRY structured data presentation helpers', () => {
	it('omits null, empty strings, empty arrays, and internal-only objects', () => {
		expect(isEmptyValue(null)).toBe(true);
		expect(isEmptyValue(undefined)).toBe(true);
		expect(isEmptyValue('   ')).toBe(true);
		expect(isEmptyValue([])).toBe(true);
		expect(isEmptyValue([null, ''])).toBe(true);
		expect(isEmptyValue({ dbKey: 'internal', id: '1' })).toBe(true);
		expect(isEmptyValue(0)).toBe(false);
		expect(isEmptyValue(false)).toBe(false);
		expect(isEmptyValue({ title: 'Hello' })).toBe(false);
	});

	it('humanizes snake_case and camelCase field names cleanly', () => {
		expect(humanizeKey('start_date')).toBe('Start date');
		expect(humanizeKey('localDate')).toBe('Local date');
		expect(humanizeKey('co2_ppm')).toBe('Co2 ppm');
	});

	it('filters out internal noise and empty fields while keeping real data', () => {
		const entries = visibleEntries({
			dbKey: 'record:abc',
			canonical: 'x',
			empty_field: null,
			blank: '',
			room: 'Study',
			co2_ppm: 612
		});
		expect(entries).toEqual([
			['room', 'Study'],
			['co2_ppm', 612]
		]);
		expect(shortUrl('https://open-source-life.com/notes')).toBe('open-source-life.com/notes');
	});

	it('detects smart scalar types and semantic badges', () => {
		expect(isIsoDate('2026-11-22')).toBe(true);
		expect(isIsoDate('not-a-date')).toBe(false);
		expect(isTimezone('UTC')).toBe(true);
		expect(isEmail('hello@open-source-life.com')).toBe(true);
		expect(isHandle('@opensourcelife')).toBe(true);
		expect(isCodeLike('fields.source_json.created_at')).toBe(true);
		expect(isCodeLike('e3b0c44298fc1c149afbf4c8996fb924')).toBe(true);
		expect(truncateCode('e3b0c44298fc1c149afbf4c8996fb924')).toBe('e3b0c44298…6fb924');
		expect(resolveSemanticBadge('active', 'status')).toMatchObject({ label: 'Active', tone: 'success' });
		expect(resolveSemanticBadge('failed', 'status')).toMatchObject({ label: 'Failed', tone: 'danger' });
		expect(resolveSemanticBadge('done', 'outcome')).toMatchObject({
			label: 'Done',
			tone: 'success',
			icon: 'check'
		});
		expect(formatHistoryEventKind('item.create')).toEqual({ label: 'Created', tone: 'success' });
		expect(isFactList([{ label: 'Metric', value: 'Focus' }])).toBe(true);
	});
});
