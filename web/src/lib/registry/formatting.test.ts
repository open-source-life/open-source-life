import { describe, expect, it } from 'vitest';
import {
	buildCalendarMonthGrid,
	formatDisplayDate,
	formatExactTimestamp,
	formatShortDateLabel,
	parseISODate,
	shiftISODate
} from './formatting';

describe('date & timestamp formatting', () => {
	it('formats short date labels concisely', () => {
		const ref = new Date('2026-11-24T12:00:00Z');
		expect(formatShortDateLabel('2026-11-23', ref)).toBe('23 Nov');
		expect(formatShortDateLabel('2025-11-23', ref)).toBe('23 Nov 2025');
	});

	it('formats timestamps cleanly without seconds and omits current year', () => {
		const ref = new Date('2026-11-24T12:00:00Z');
		expect(formatExactTimestamp('2026-11-24T10:19:34Z', 'UTC', ref)).toBe('24 Nov, 10:19');
		expect(formatExactTimestamp('2025-11-24T10:19:34Z', 'UTC', ref)).toBe('24 Nov 2025, 10:19');
	});

	it('parses, shifts, formats, and builds Monday-first calendar grids for ISO dates', () => {
		expect(parseISODate('2026-11-24')).toEqual({ year: 2026, month: 11, day: 24 });
		expect(parseISODate('2024-02-29')).toEqual({ year: 2024, month: 2, day: 29 });
		expect(parseISODate('2026-02-29')).toBeNull();
		expect(parseISODate('2026-13-01')).toBeNull();
		expect(parseISODate('11/24/2026')).toBeNull();

		expect(shiftISODate('2026-11-24', -1)).toBe('2026-11-23');
		expect(shiftISODate('2026-11-24', 1)).toBe('2026-11-25');
		expect(shiftISODate('2026-03-01', -1)).toBe('2026-02-28');
		expect(shiftISODate('2024-03-01', -1)).toBe('2024-02-29');
		expect(shiftISODate('2026-12-31', 1)).toBe('2027-01-01');

		expect(formatDisplayDate('2026-11-24')).toBe('24 Nov 2026');

		// November 2026 starts on Sunday (Nov 1), so Monday-first grid starts on Oct 26
		const grid = buildCalendarMonthGrid(2026, 11);
		expect(grid).toHaveLength(42);
		expect(grid[0]).toEqual({ iso: '2026-10-26', day: 26, inMonth: false });
		expect(grid[6]).toEqual({ iso: '2026-11-01', day: 1, inMonth: true });
		expect(grid[35]).toEqual({ iso: '2026-11-30', day: 30, inMonth: true });
		expect(grid[36]).toEqual({ iso: '2026-12-01', day: 1, inMonth: false });
	});
});
