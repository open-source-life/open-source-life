import { describe, expect, it } from 'vitest';
import { FIXTURE_RECORDS, FIXTURE_STREAMS } from '../api/fixtures';
import { parseUrlState, serializeUrlState } from '../state/url';
import {
	buildTimeTicks,
	computeTimelineCanvas,
	domScrollTopToVirtualScrollTop,
	HEADER_HEIGHT,
	MAX_CANVAS_HEIGHT,
	resolutionForZoom,
	resolveTimelineCanvasBounds,
	TIME_RAIL_WIDTH,
	virtualScrollTopToDomScrollTop,
	YEAR_MS
} from './geometry';
import {
	baseWidthForRenderedColumnWidth,
	captureHorizontalScrollAnchor,
	cardDensity,
	clampColumnWidthPx,
	clampColumnWidthScale,
	clampSidebarWidth,
	columnWidthForStream,
	computeAutoFitColumnWidth,
	computeStickyPinnedCount,
	DEFAULT_COLUMN_WIDTH_SCALE,
	DEFAULT_SIDEBAR_WIDTH_PX,
	defaultColumnWidth,
	effectiveColumnWidth,
	layoutMetricPoints,
	layoutOverviewBuckets,
	layoutStreamCards,
	MAX_COLUMN_WIDTH_PX,
	MAX_COLUMN_WIDTH_SCALE,
	MAX_SIDEBAR_WIDTH_PX,
	MIN_COLUMN_WIDTH_PX,
	MIN_COLUMN_WIDTH_SCALE,
	MIN_INTERVAL_HEIGHT_PX,
	MIN_SIDEBAR_WIDTH_PX,
	remapHorizontalScrollPosition,
	resolveHorizontalScrollAnchor,
	resolveWheelPinchIntent,
	sanitizeColumnWidths
} from './layout';

describe('timeline geometry, layout, and URL restoration', () => {
	it('keeps daily station paths separate from GPS fixes and the following day', () => {
		const def = { ...FIXTURE_STREAMS[0], id: 'geo', display: { renderer: 'location' as const } };
		const start = new Date(2026, 10, 24, 8).getTime();
		const records = [0, 8, 9, 24].map((hour, i) => ({
			...FIXTURE_RECORDS[0], id: `location-${i}`, stream_id: 'geo', media: [], end_time: null,
			event_time: new Date(start + hour * 3600000).toISOString(),
			payload: { latitude: 55.8, longitude: 37.5 + i / 100, locationType: i === 2 ? undefined : 'station' }
		}));
		const cards = layoutStreamCards(records, def, start, 1.2, 320);
		expect(cards.map(card => card.mapPoints?.length)).toEqual([2, 1, 1]);
		expect(cards[0].mapPoints?.map(point => point.timeMs)).toEqual([start, start + 8 * 3600000]);
	});

	it('maps zoom levels continuously from records through decades', () => {
		expect(resolutionForZoom(3.0, 800)).toBe('records');
		expect(resolutionForZoom(0.6, 800)).toBe('hour');
		expect(resolutionForZoom(0.15, 800)).toBe('day');
		expect(resolutionForZoom(0.03, 800)).toBe('week');
		expect(resolutionForZoom(0.008, 800)).toBe('month');
		expect(resolutionForZoom(0.0008, 800)).toBe('year');
		expect(resolutionForZoom(0.0001, 800)).toBe('decade');
	});

	it('generates bounded calendar ticks across zoomed-out windows', () => {
		const start = Date.parse('2026-01-01T00:00:00Z');
		const end = Date.parse('2026-12-31T00:00:00Z');
		const ticks = buildTimeTicks(start, end, 0.005, 'UTC');
		expect(ticks.length).toBeGreaterThan(2);
		expect(ticks.length).toBeLessThan(30);
	});

	it('keeps metric null values explicitly missing instead of coercing to zero', () => {
		const obsDef = FIXTURE_STREAMS.find((s) => s.id === 'observations')!;
		const obsRecs = FIXTURE_RECORDS.filter((r) => r.stream_id === 'observations');
		const winStart = Date.parse('2026-11-24T00:00:00Z');
		const { points, unit } = layoutMetricPoints(obsRecs, obsDef, winStart, 1.2);
		expect(points).toHaveLength(2);
		expect(points[0].value).toBe(64.5);
		expect(points[1].value).toBeNull();
		expect(unit).toBe('bpm');
	});

	it('aggregates metric numbers by the legacy zoom windows using mean or sum', () => {
		const start = Date.parse('2026-11-24T00:00:00Z');
		const records = [10, 20, 30].map((value, index) => ({
			...FIXTURE_RECORDS[0], id: `reading-${index}`, stream_id: 'observations', media: [], end_time: null,
			event_time: new Date(Date.parse('2026-11-24T10:05:00Z') + (index === 2 ? 65 : index * 5) * 60000).toISOString(),
			payload: { value }
		}));
		const base = FIXTURE_STREAMS.find((stream) => stream.id === 'observations')!;
		for (const [mode, hourly, period] of [['mean', [15, 30], [20]], ['sum', [30, 30], [60]]] as const) {
			const def = { ...base, calculations: [{ id: mode, version: 1, field: 'value', unit: 'bpm' }] };
			expect(layoutMetricPoints(records, def, start, 1.2).points.map((point) => point.value)).toEqual([10, 20, 30]);
			expect(layoutMetricPoints(records, def, start, 0.5).points.map((point) => point.value)).toEqual(hourly);
			expect(layoutMetricPoints(records, def, start, 0.01).points.map((point) => point.value)).toEqual(period);
		}
	});

	it('uses the same placement for short, simultaneous and staggered cards and their placeholders', () => {
		const start = Date.parse('2026-11-24T08:00:00Z');
		const time = (minutes: number) => new Date(start + minutes * 60_000).toISOString();
		const rows = [[0, 60], [5, 120], [10, 40], [20, 90], [70, 72], [85, 90], [140, 140]];
		const cards = layoutStreamCards(rows.map(([from, to], i) => ({
			...FIXTURE_RECORDS[0], id: String(i), stream_id: 'notes', event_time: time(from),
			end_time: time(to), payload: { title: 'Entry' }
		})), FIXTURE_STREAMS[0], start, 1, 200);
		const slots = layoutOverviewBuckets(rows.map(([from, to]) => ({
			stream_id: 'notes', start: time(from), end: time(to), count: '1',
			calculation: { id: 'slot', version: 1 }, coverage: {}
		})), start, 1);
		expect(slots).toHaveLength(rows.length);
		for (const [i, { top, height, leftPct, widthPct }] of cards.entries()) {
			expect(slots[i]).toMatchObject({ top, height, leftPct, widthPct });
		}
	});

	it('packs overlapping cards into distinct horizontal lanes', () => {
		const def = FIXTURE_STREAMS.find((s) => s.id === 'notes')!;
		const winStart = Date.parse('2026-11-24T08:00:00Z');
		const overlapping = [
			{
				...FIXTURE_RECORDS[0],
				id: 'a',
				stream_id: 'notes',
				event_time: '2026-11-24T09:00:00Z',
				end_time: '2026-11-24T10:00:00Z',
				payload: { title: 'A' }
			},
			{
				...FIXTURE_RECORDS[0],
				id: 'b',
				stream_id: 'notes',
				event_time: '2026-11-24T09:15:00Z',
				end_time: '2026-11-24T10:15:00Z',
				payload: { title: 'B' }
			}
		];
		const cards = layoutStreamCards(overlapping, def, winStart, 1.0, 200);
		expect(cards).toHaveLength(2);
		expect(cards[0].widthPct).toBe(50);
		expect(cards[1].widthPct).toBe(50);
		expect(cards[0].leftPct).not.toBe(cards[1].leftPct);
	});

	it('sizes interval sessions proportionally to their real duration and avoids fake lane splits across all streams', () => {
		const timeStream = {
			...FIXTURE_STREAMS[0],
			id: 'time_entries',
			label: 'Time'
		};
		const genericStream = {
			...FIXTURE_STREAMS[0],
			id: 'calendar',
			label: 'Calendar'
		};
		const winStart = Date.parse('2026-12-28T18:00:00Z');
		const at = (mins: number) => new Date(winStart + mins * 60_000).toISOString();
		const nowMs = winStart + (5 * 60 + 41) * 60_000; // 23:41

		// Back-to-back sequential sessions: 30m, 113m, 3m, 25m, 15m, plus a 7m50s running session.
		const sessions = [
			{
				...FIXTURE_RECORDS[0],
				id: 's1',
				stream_id: 'time_entries',
				event_time: at(35),
				end_time: at(65),
				payload: { title: 'On the way', project: 'Commute', project_color: '#6366f1', status: 'tracked' }
			},
			{
				...FIXTURE_RECORDS[0],
				id: 's2',
				stream_id: 'time_entries',
				event_time: at(65),
				end_time: at(178),
				payload: { title: 'OSL updates', project: 'OSL', project_color: '#0b57d0', status: 'tracked' }
			},
			{
				...FIXTURE_RECORDS[0],
				id: 's3',
				stream_id: 'time_entries',
				event_time: at(194),
				end_time: at(197), // 3 min -> rawH = 3.6px at zoom 1.2, clamped visually to MIN_INTERVAL_HEIGHT_PX
				payload: { title: 'Quick check', status: 'tracked' }
			},
			{
				...FIXTURE_RECORDS[0],
				id: 's4',
				stream_id: 'time_entries',
				event_time: at(197),
				end_time: at(222), // 25 min immediately after 3 min session
				payload: { title: 'On the way', status: 'tracked' }
			},
			{
				...FIXTURE_RECORDS[0],
				id: 's5',
				stream_id: 'time_entries',
				event_time: at(222),
				end_time: at(237), // 15 min
				payload: { title: 'Shower', status: 'tracked' }
			},
			{
				...FIXTURE_RECORDS[0],
				id: 'live',
				stream_id: 'time_entries',
				event_time: new Date(nowMs - (7 * 60 + 50) * 1000).toISOString(),
				end_time: null,
				payload: { title: 'OSL updates', status: 'running', fields: { title: 'OSL updates', end_time: null } }
			}
		];

		for (const zoom of [0.08, 0.45, 1.2, 1.8]) {
			const cards = layoutStreamCards(sessions, timeStream, winStart, zoom, 204, undefined, undefined, nowMs);
			expect(cards).toHaveLength(sessions.length);

			// None of these sequential sessions overlap in time, so every one keeps 100% column width.
			for (const card of cards) {
				expect(card.isInterval).toBe(true);
				expect(card.widthPct).toBe(100);
				expect(card.leftPct).toBe(0);
			}

			// Exact proportional height for each session (clamped only to MIN_INTERVAL_HEIGHT_PX).
			const byId = new Map(cards.map((c) => [c.id, c]));
			expect(byId.get('s1')!.height).toBeCloseTo(Math.max(MIN_INTERVAL_HEIGHT_PX, 30 * zoom), 5);
			expect(byId.get('s2')!.height).toBeCloseTo(Math.max(MIN_INTERVAL_HEIGHT_PX, 113 * zoom), 5);
			expect(byId.get('s3')!.height).toBeCloseTo(Math.max(MIN_INTERVAL_HEIGHT_PX, 3 * zoom), 5);
			expect(byId.get('s4')!.height).toBeCloseTo(Math.max(MIN_INTERVAL_HEIGHT_PX, 25 * zoom), 5);
			expect(byId.get('s5')!.height).toBeCloseTo(Math.max(MIN_INTERVAL_HEIGHT_PX, 15 * zoom), 5);

			// Running session (7m50s) never balloons to 42px; at zoom >= 1.2 its bottom sits flush with now.
			const live = byId.get('live')!;
			const liveMinutes = (7 * 60 + 50) / 60;
			expect(live.height).toBeCloseTo(Math.max(MIN_INTERVAL_HEIGHT_PX, liveMinutes * zoom), 5);
			if (liveMinutes * zoom >= MIN_INTERVAL_HEIGHT_PX) {
				const nowY = HEADER_HEIGHT + ((nowMs - winStart) / 60_000) * zoom;
				expect(live.top + live.height).toBeCloseTo(nowY, 5);
			}

			// Per-record project color propagates universally.
			expect(byId.get('s1')!.sourceColor).toBe('#6366f1');
			expect(byId.get('s2')!.sourceColor).toBe('#0b57d0');
			expect(byId.get('s3')!.sourceColor).toBeUndefined();
		}

		// Universal check on a non-time_entries stream (e.g. calendar events with subtitles & custom color).
		const calEvents = [
			{
				...FIXTURE_RECORDS[0],
				id: 'cal-1',
				stream_id: 'calendar',
				event_time: at(0),
				end_time: at(15),
				payload: { color: '#14b8a6', presentation: { kind: 'event', primary: 'Standup', secondary: 'Meet' } }
			},
			{
				...FIXTURE_RECORDS[0],
				id: 'cal-2',
				stream_id: 'calendar',
				event_time: at(15),
				end_time: at(45),
				payload: { color: 'javascript:alert(1)', presentation: { kind: 'event', primary: 'Design review', secondary: 'Room B' } }
			}
		];
		const calCards = layoutStreamCards(calEvents, genericStream, winStart, 1.2, 204);
		expect(calCards.map((c) => c.height)).toEqual([18, 36]);
		expect(calCards.map((c) => c.widthPct)).toEqual([100, 100]);
		expect(calCards[0].sourceColor).toBe('#14b8a6');
		expect(calCards[1].sourceColor).toBeUndefined();

		// Density adapts cleanly across sliver, mark, compact, and full sizes.
		expect(cardDensity(200, 8)).toBe('sliver');
		expect(cardDensity(30, 30)).toBe('mark');
		expect(cardDensity(200, 18)).toBe('compact');
		expect(cardDensity(200, 36)).toBe('full');
	});

	it('keeps all-day entries compact and readable in source and combined columns at every detailed zoom', () => {
		const source = FIXTURE_STREAMS[0];
		const start = '2026-11-24T00:00:00Z';
		const records = Array.from({ length: 7 }, (_, i) => ({
			...FIXTURE_RECORDS[0], id: `all-day-${i}`, stream_id: source.id, media: [],
			event_time: start, end_time: i === 0 ? null : '2026-11-26T00:00:00Z',
			payload: { allDay: true, presentation: { kind: 'task', primary: `Task ${i}`, secondary: 'Planned' } }
		}));
		const timed = {
			...records[0], id: 'timed', event_time: '2026-11-24T12:00:00Z', end_time: '2026-11-24T13:00:00Z',
			payload: { allDay: false, title: 'Timed appointment' }
		};
		for (const stream of [source]) {
			for (const zoom of [0.45, 1.2, 3, 12]) {
				const allRecords = [...records, timed];
				const layout = (input: typeof allRecords, origin = Date.parse(start)) =>
					layoutStreamCards(input, stream, origin, zoom, 204, new Map([[source.id, source]]));
				const cards = layout(allRecords);
				const allDay = cards.filter(card => card.isAllDay);
				expect(allDay).toHaveLength(records.length);
				expect(allDay[0].top).toBe(HEADER_HEIGHT);
				for (const [i, card] of allDay.entries()) {
					expect(card.height).toBeLessThanOrEqual(32);
					expect(card.density).toBe('compact');
					expect(card.widthPct).toBe(100);
					expect(card.isInterval).toBe(false);
					if (i > 0) expect(card.top).toBeGreaterThan(allDay[i - 1].top + allDay[i - 1].height);
				}
				const appointment = cards.find(card => card.record.id === timed.id)!;
				expect(appointment.top).toBe(HEADER_HEIGHT + 12 * 60 * zoom);
				expect(appointment.isInterval).toBe(true);
				expect(appointment.height).toBe(Math.max(MIN_INTERVAL_HEIGHT_PX, 60 * zoom));
				expect(appointment.widthPct).toBe(100);
				// Reloading in another order or prepending a day must not rearrange the rows.
				expect(layout([...allRecords].reverse())).toEqual(cards);
				expect(layout(allRecords, Date.parse(start) - 86400000).map(card => card.top))
					.toEqual(cards.map(card => card.top + 1440 * zoom));
			}
		}
		expect(records[1].end_time).toBe('2026-11-26T00:00:00Z');
	});

	it('renders backend-supplied overview buckets directly without recalculation', () => {
		const winStart = Date.parse('2026-11-01T00:00:00Z');
		const positioned = layoutOverviewBuckets(
			[
				{
					stream_id: 'observations',
					start: '2026-11-01T00:00:00Z',
					end: '2026-11-02T00:00:00Z',
					count: '42',
					value: 67.4,
					unit: 'bpm',
					calculation: { id: 'mean', version: 1 },
					coverage: { complete: true }
				}
			],
			winStart,
			0.1
		);
		expect(positioned).toHaveLength(1);
		expect(positioned[0].label).toBe('67.4 bpm');
		expect(positioned[0].sublabel).toContain('mean');
		expect(positioned[0].sublabel).toContain('42 records');
	});

	it('round-trips URL state for direct share links and Browser Back', () => {
		const original = {
			at: Date.parse('2026-11-24T09:30:00.000Z'),
			zoom: 1.5,
			sidebar: { kind: 'item' as const, itemId: 'note-1', revision: 'rev-note-0' }
		};
		const qs = serializeUrlState(original);
		const parsed = parseUrlState(qs);
		expect(parsed.at).toBe(original.at);
		expect(parsed.zoom).toBeCloseTo(1.5, 2);
		expect(parsed.sidebar).toEqual({
			kind: 'item',
			itemId: 'note-1',
			revision: 'rev-note-0',
			edit: false
		});
	});

	it('scales and clamps column widths across renderer types', () => {
		const notes = FIXTURE_STREAMS.find((s) => s.id === 'notes')!;
		const obs = FIXTURE_STREAMS.find((s) => s.id === 'observations')!;

		expect(clampColumnWidthScale(NaN)).toBe(DEFAULT_COLUMN_WIDTH_SCALE);
		expect(clampColumnWidthScale(-1)).toBe(DEFAULT_COLUMN_WIDTH_SCALE);
		expect(clampColumnWidthScale(0.01)).toBe(MIN_COLUMN_WIDTH_SCALE);
		expect(clampColumnWidthScale(99)).toBe(MAX_COLUMN_WIDTH_SCALE);

		expect(columnWidthForStream(notes, 1)).toBe(defaultColumnWidth(notes));
		expect(columnWidthForStream(notes, 1.5)).toBe(Math.round(defaultColumnWidth(notes) * 1.5));
		expect(columnWidthForStream(obs, 0.1)).toBeGreaterThanOrEqual(MIN_COLUMN_WIDTH_PX);
		expect(columnWidthForStream(notes, 10)).toBe(
			Math.round(defaultColumnWidth(notes) * MAX_COLUMN_WIDTH_SCALE)
		);
	});

	it('routes pinch+shift to column width scaling and handles macOS deltaX axis swap', () => {
		// Regular trackpad pinch without Shift -> vertical time zoom
		const zoomIn = resolveWheelPinchIntent({
			ctrlKey: true,
			metaKey: false,
			shiftKey: false,
			deltaX: 0,
			deltaY: -40
		});
		expect(zoomIn?.mode).toBe('zoom');
		expect(zoomIn!.factor).toBeGreaterThan(1);

		// Trackpad pinch + Shift -> widen columns
		const widen = resolveWheelPinchIntent({
			ctrlKey: true,
			metaKey: false,
			shiftKey: true,
			deltaX: 0,
			deltaY: -40
		});
		expect(widen?.mode).toBe('columns');
		expect(widen!.factor).toBeGreaterThan(1);

		// Trackpad pinch + Shift inward -> narrow columns
		const narrow = resolveWheelPinchIntent({
			ctrlKey: true,
			metaKey: false,
			shiftKey: true,
			deltaX: 0,
			deltaY: 40
		});
		expect(narrow?.mode).toBe('columns');
		expect(narrow!.factor).toBeLessThan(1);

		// macOS Shift+Cmd/Ctrl+wheel often moves vertical delta onto deltaX
		const swappedAxis = resolveWheelPinchIntent({
			ctrlKey: false,
			metaKey: true,
			shiftKey: true,
			deltaX: -50,
			deltaY: 0
		});
		expect(swappedAxis?.mode).toBe('columns');
		expect(swappedAxis!.factor).toBeGreaterThan(1);

		// Tracked Shift fallback (if a browser omits shiftKey on synthetic pinch wheel)
		const fallbackShift = resolveWheelPinchIntent(
			{
				ctrlKey: true,
				metaKey: false,
				shiftKey: false,
				deltaX: 0,
				deltaY: -30
			},
			true
		);
		expect(fallbackShift?.mode).toBe('columns');

		// Plain Shift+scroll without ctrl/meta must stay normal scrolling
		const plainShiftScroll = resolveWheelPinchIntent({
			ctrlKey: false,
			metaKey: false,
			shiftKey: true,
			deltaX: -40,
			deltaY: 0
		});
		expect(plainShiftScroll).toBeNull();
	});

	it('preserves horizontal anchor position when column widths scale with or without pinned columns', () => {
		const oldWidths = [200, 200, 200, 200, 200];
		const newWidths = [400, 400, 400, 400, 400];

		// Unpinned: scrollLeft=400, pointer at TIME_RAIL_WIDTH + 300 -> gridX = 768 (midpoint of col #3)
		const pointerX = TIME_RAIL_WIDTH + 300;
		const nextScroll = remapHorizontalScrollPosition(400, pointerX, oldWidths, newWidths, 0);
		// Midpoint of col #3 moves to TIME_RAIL_WIDTH + 1400; keeping it at pointerX needs scrollLeft = 1100
		expect(nextScroll).toBe(1100);

		// With 1 pinned column and pointer over the pinned column: anchor at the pinned/unpinned edge
		const pinnedScroll = remapHorizontalScrollPosition(
			300,
			TIME_RAIL_WIDTH + 80,
			oldWidths,
			newWidths,
			1
		);
		// Edge point was 300px into unpinned area -> doubles to 600px into unpinned area
		expect(pinnedScroll).toBe(600);
	});

	it('clamps sidebar and per-column widths and round-trips with global scale', () => {
		const notes = FIXTURE_STREAMS.find((s) => s.id === 'notes')!;

		expect(clampSidebarWidth(NaN)).toBe(DEFAULT_SIDEBAR_WIDTH_PX);
		expect(clampSidebarWidth(50)).toBe(MIN_SIDEBAR_WIDTH_PX);
		expect(clampSidebarWidth(5000)).toBe(MAX_SIDEBAR_WIDTH_PX);
		expect(clampSidebarWidth(700, 520)).toBe(520);

		expect(clampColumnWidthPx(10)).toBe(MIN_COLUMN_WIDTH_PX);
		expect(clampColumnWidthPx(5000)).toBe(MAX_COLUMN_WIDTH_PX);

		// Custom width at scale 1 stores exact integer pixel width
		const base1 = baseWidthForRenderedColumnWidth(320, 1);
		expect(base1).toBe(320);
		expect(columnWidthForStream(notes, 1, { [notes.id]: base1 })).toBe(320);

		// Custom width at non-unit scale round-trips back to exact rendered width and scales proportionally
		const baseScaled = baseWidthForRenderedColumnWidth(301, 1.5);
		expect(columnWidthForStream(notes, 1.5, { [notes.id]: baseScaled })).toBe(301);
		expect(columnWidthForStream(notes, 0.75, { [notes.id]: baseScaled })).toBe(151);

		// Sanitization strips invalid entries and preserves valid ones
		expect(
			sanitizeColumnWidths({
				notes: 340,
				badZero: 0,
				badNeg: -20,
				badStr: 'wide',
				'': 200
			})
		).toEqual({ notes: 340 });
	});

	it('computes bounded auto-fit column widths from header and record content', () => {
		const notes = FIXTURE_STREAMS.find((s) => s.id === 'notes')!;
		const shortFit = computeAutoFitColumnWidth(notes, [], []);
		expect(shortFit).toBeGreaterThanOrEqual(112);
		expect(shortFit).toBeLessThanOrEqual(460);

		const longRec = {
			...FIXTURE_RECORDS[0],
			stream_id: notes.id,
			payload: { title: 'A significantly longer card title that needs extra horizontal space' }
		};
		const longFit = computeAutoFitColumnWidth(notes, [longRec], []);
		expect(longFit).toBeGreaterThan(shortFit);
		expect(longFit).toBeLessThanOrEqual(460);
	});

	it('resolves fixed canvas bounds and maps virtual/DOM scroll cleanly across zoom levels', () => {
		const now = Date.parse('2026-11-24T12:00:00Z');
		const bounds = resolveTimelineCanvasBounds(
			{ startMs: Date.parse('2020-03-15T08:00:00Z'), endMs: Date.parse('2026-11-20T10:00:00Z') },
			now,
			now
		);
		expect(bounds.startMs).toBeLessThan(Date.parse('2020-03-15T08:00:00Z'));
		expect(bounds.endMs).toBeGreaterThan(now);

		// Missing bounds fall back to a sensible multi-year fixed span
		const fallback = resolveTimelineCanvasBounds(null, now, now);
		expect(fallback.endMs - fallback.startMs).toBeGreaterThanOrEqual(5 * YEAR_MS);

		// Uncompressed zoom level: domHeight matches rounded virtualHeight
		const dayCanvas = computeTimelineCanvas(bounds.startMs, bounds.endMs, 0.14);
		expect(dayCanvas.compressed).toBe(false);
		expect(dayCanvas.domHeight).toBe(Math.round(dayCanvas.virtualHeight));
		expect(dayCanvas.domHeight).toBeGreaterThan(HEADER_HEIGHT);

		// Compressed high zoom level: domHeight caps at MAX_CANVAS_HEIGHT with exact scroll round-trip
		const deepCanvas = computeTimelineCanvas(bounds.startMs, bounds.endMs, 8.0);
		expect(deepCanvas.compressed).toBe(true);
		expect(deepCanvas.domHeight).toBe(MAX_CANVAS_HEIGHT);
		const vh = 800;
		const midVirtual = (deepCanvas.virtualHeight - vh) * 0.42;
		const domTop = virtualScrollTopToDomScrollTop(midVirtual, deepCanvas, vh);
		expect(domTop).toBeGreaterThan(0);
		expect(domTop).toBeLessThan(MAX_CANVAS_HEIGHT);
		expect(domScrollTopToVirtualScrollTop(domTop, deepCanvas, vh)).toBeCloseTo(midVirtual, 3);
	});

	it('caps rendered column widths on narrow phone viewports without altering tablet/desktop widths', () => {
		// Phone 320px with 52px rail: 320 - 52 - 16 = 252px max
		expect(effectiveColumnWidth(420, 320, 52)).toBe(252);
		expect(effectiveColumnWidth(180, 320, 52)).toBe(180);
		// Narrow column below cap is untouched
		expect(effectiveColumnWidth(96, 375, 52)).toBe(96);
		// Tablet / desktop (>= 640px) keeps full user width
		expect(effectiveColumnWidth(420, 640, 68)).toBe(420);
		expect(effectiveColumnWidth(600, 1280, 68)).toBe(600);
	});

	it('limits sticky pinned columns on narrow viewports so unpinned columns remain scrollable', () => {
		const widths = [204, 204, 204, 204];
		// On a 375px phone (52px rail, min scroll room ~158px => 165px budget): 204px pinned col overflows
		expect(computeStickyPinnedCount(widths, 2, 375, 52)).toBe(0);
		// A compact 140px pinned column still fits on a 375px phone
		expect(computeStickyPinnedCount([140, 204, 204], 2, 375, 52)).toBe(1);
		// On a 768px tablet (68px rail, 180px min scroll room => 520px budget): 2 pinned cols fit
		expect(computeStickyPinnedCount(widths, 2, 768, 68)).toBe(2);
		// On a 1280px desktop: all 3 pinned cols fit comfortably
		expect(computeStickyPinnedCount(widths, 3, 1280, 68)).toBe(3);
	});

	it('anchors and restores horizontal scroll across rail-width, column-cap, and sticky-pinning changes', () => {
		const ids = ['p1', 'p2', 'c0', 'c1', 'c2', 'c3'];
		const desktopWidths = [204, 204, 320, 320, 320, 320];
		// Desktop: rail 68, 2 sticky pinned cols (408px), scrolled 480px -> halfway through c1
		const anchor = captureHorizontalScrollAnchor(480, ids, desktopWidths, 2, 68);
		expect(anchor).toEqual({ kind: 'column', streamId: 'c1', offsetRatio: 0.5 });

		// Narrow phone: rail 52, 0 sticky pinned cols, columns capped to 252px
		const phoneWidths = [204, 204, 252, 252, 252, 252];
		const phoneScrollLeft = resolveHorizontalScrollAnchor(anchor, ids, phoneWidths, 0, 52);
		// c1 starts at 204 + 204 + 252 = 660; halfway through c1 (126) => 786
		expect(phoneScrollLeft).toBe(786);

		// Widening back to desktop restores exact original scrollLeft
		expect(resolveHorizontalScrollAnchor(anchor, ids, desktopWidths, 2, 68)).toBe(480);

		// Starting at scrollLeft 0 stays pinned to start across breakpoints so overflow pinned columns remain visible
		const startAnchor = captureHorizontalScrollAnchor(0, ids, desktopWidths, 2, 68);
		expect(startAnchor).toEqual({ kind: 'start' });
		expect(resolveHorizontalScrollAnchor(startAnchor, ids, phoneWidths, 0, 52)).toBe(0);
	});
});
