// @vitest-environment happy-dom
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { FIXTURE_RECORDS, FIXTURE_STREAMS } from '../api/fixtures';
import { TimelineController, type TimelineCallbacks, type TimelineRenderInput } from './controller';
import { ViewportIndex } from './viewport';
import { buildTimelineColumns } from './columns';

let controller: TimelineController;
let root: HTMLElement;
let viewport: HTMLElement;
let callbacks: Record<string, ReturnType<typeof vi.fn>>;
let frames: Map<number, FrameRequestCallback>;
let resizeViewport: () => void;
let frameId = 0;
const center = Date.parse('2026-11-24T09:00:00Z');
function frame() {
 const pending = [...frames.values()]; frames.clear();
 for (const callback of pending) callback(performance.now());
}
function input(): TimelineRenderInput {
 const streams = Array.from({ length: 30 }, (_, i) => ({ ...FIXTURE_STREAMS[0], id: `s${i}`, label: `Stream ${i}` }));
 return { streams, records: streams.flatMap(s => Array.from({ length: 60 }, (_, i) => ({
  ...FIXTURE_RECORDS[0], stream_id: s.id, id: `${s.id}-${i}`, media: [],
  event_time: new Date(center + (i - 30) * 20 * 60000).toISOString(), end_time: null, payload: { title: `Record ${i}` }
 }))), overview: [], columnOrder: streams.map(s => s.id), pinnedColumns: ['s29'], hiddenColumns: [],
 columnWidthScale: 1, columnWidths: {}, centerMs: center, zoom: 1.2, loading: false, mediaUrl: id => `/media/${id}` };
}
beforeEach(() => {
 vi.useFakeTimers(); frames = new Map();
 vi.stubGlobal('requestAnimationFrame', (cb: FrameRequestCallback) => { frames.set(++frameId, cb); return frameId; });
 vi.stubGlobal('cancelAnimationFrame', (id: number) => frames.delete(id));
 vi.stubGlobal('ResizeObserver', class {
  constructor(private callback: () => void) {}
  observe(target: Element) {
   if (target.classList.contains('osl-tl-viewport')) resizeViewport = this.callback;
  }
  disconnect() {}
 });
 vi.stubGlobal('IntersectionObserver', class {
  constructor(private callback: IntersectionObserverCallback) {}
  observe(target: Element) { this.callback([{ target, isIntersecting: true } as IntersectionObserverEntry], this as unknown as IntersectionObserver); }
  unobserve() {}
  disconnect() {}
 });
 root = document.createElement('div'); document.body.append(root);
 callbacks = Object.fromEntries([
  'onRangeNeeded', 'onSelectRecord', 'onSelectBucket', 'onTogglePin', 'onReorderColumns', 'onSendColumnToEnd',
  'onViewportChange', 'onColumnWidthScaleChange', 'onResizeColumn', 'onResetColumnWidth'
 ].map(k => [k, vi.fn()]));
 controller = new TimelineController(root, callbacks as unknown as TimelineCallbacks);
 viewport = root.querySelector('.osl-tl-viewport')!;
 Object.defineProperties(viewport, {
  clientWidth: { value: 800, configurable: true },
  clientHeight: { value: 600, configurable: true }
 });
});
afterEach(() => { controller.destroy(); root.remove(); vi.unstubAllGlobals(); vi.useRealTimers(); });

describe('Timeline viewport rendering', () => {
 it('renders only the visible density, keeping the same focused and labelled button on resize', () => {
  const data = input();
  const records = data.records.slice(0, 4).map(record => ({ ...record, event_time: new Date(center).toISOString() }));
  const update = (width: number) => {
   controller.update({ ...data, records, columnWidths: { s0: width } }); frame();
  };
  update(120);
  const button = root.querySelector<HTMLButtonElement>('[data-record-id="s0-0"]')!;
  expect(button.dataset.density).toBe('mark');
  expect(button.querySelector('.osl-tl-card-row')).toBeNull();
  expect(button.getAttribute('aria-label')).toContain('Record 0');
  button.focus();
  button.querySelector('svg')!.dispatchEvent(new MouseEvent('click', { bubbles: true }));
  expect(callbacks.onSelectRecord).toHaveBeenLastCalledWith(records[0]);
  update(360);
  expect(document.activeElement).toBe(button);
  expect(button.querySelector('.osl-tl-card-mark')).toBeNull();
  expect(button.querySelector('.osl-tl-card-title')?.textContent).toBe('Record 0');
  button.querySelector('.osl-tl-card-title')!.dispatchEvent(new MouseEvent('click', { bubbles: true }));
  expect(callbacks.onSelectRecord).toHaveBeenCalledTimes(2);
  update(120);
  expect(button.querySelector('.osl-tl-card-mark')).toBeTruthy();
  expect(button.querySelector('.osl-tl-card-row')).toBeNull();
  expect(document.activeElement).toBe(button);
 });

 it('coalesces sidebar resize notifications before moving the centered viewport', () => {
  controller.update(input()); frame(); frame();
  const top = viewport.scrollTop;
  const label = root.querySelector('.osl-tl-visible-time')!;
  const time = label.textContent;
  for (const height of [640, 680, 720]) {
   Object.defineProperty(viewport, 'clientHeight', { value: height, configurable: true });
   resizeViewport();
  }
  expect(viewport.scrollTop).toBe(top);
  expect(frames.size).toBe(1);
  frame();
  expect(viewport.scrollTop).toBeCloseTo(top - 60, 1);
  expect(label.textContent).toBe(time);
 });

 it('collapses all-day tasks into one group and preserves expansion and source selection', () => {
  const data = input();
  const day = new Date(2026, 10, 24).getTime();
  const record = {
   ...data.records[0], id: 'all-day', event_time: new Date(day).toISOString(),
   end_time: new Date(day + 86400000).toISOString(),
   payload: { allDay: true, presentation: { kind: 'task', primary: 'Book appointment', secondary: 'Planned' } }
  };
  const records = [record, { ...record, id: 'second' }];
  controller.update({ ...data, centerMs: day, records }); frame();
  const group = root.querySelector('.osl-tl-all-day-group') as HTMLElement;
  const toggle = group.querySelector('button')!;
  expect(root.querySelectorAll('.osl-tl-all-day-group')).toHaveLength(1);
  expect(group.style.height).toBe('30px');
  expect(toggle.getAttribute('aria-expanded')).toBe('false');
  expect(toggle.textContent).toContain('All day · 2');
  expect(root.querySelector('[data-record-id="all-day"]')).toBeNull();
  toggle.focus(); toggle.click(); frame();
  expect(toggle.getAttribute('aria-expanded')).toBe('true');
  expect(document.activeElement).toBe(toggle);
  const card = root.querySelector('[data-record-id="all-day"]') as HTMLButtonElement;
  expect(card.dataset.density).toBe('compact');
  expect(card.querySelector('.osl-tl-card-title')?.textContent).toBe('Book appointment');
  card.dispatchEvent(new MouseEvent('mouseenter'));
  const tooltip = root.querySelector('.osl-tl-tooltip')!;
  expect(tooltip.textContent).toContain('All day');
  expect(tooltip.textContent).not.toMatch(/\d{2}:\d{2}|24h/);
  card.click();
  expect(callbacks.onSelectRecord).toHaveBeenCalledWith(record);
  controller.update({ ...data, centerMs: day, records: records.map(r => ({ ...r })) }); frame();
  expect(root.querySelector('.osl-tl-all-day-group')).toBe(group);
  expect(toggle.getAttribute('aria-expanded')).toBe('true');
  expect(group.querySelectorAll('.osl-tl-card')).toHaveLength(2);
  toggle.click(); frame();
  expect(toggle.getAttribute('aria-expanded')).toBe('false');
  expect(group.style.height).toBe('30px');
  expect(group.querySelector('.osl-tl-card')).toBeNull();
 });
 it('removes All and keeps source media playable on phones', () => {
  const data = input();
  const record = data.records.find(r => r.id === 's0-30')!;
  record.media = [{ id: 'audio', mime: 'audio/webm', local: true, remote: false }];
  const view = buildTimelineColumns(data.streams, [record], []);
  Object.defineProperty(viewport, 'clientWidth', { value: 375, configurable: true });
  controller.update({ ...data, ...view, pinnedColumns: [], columnOrder: ['s0'] }); frame();
  expect(root.querySelector('[data-stream-id="all"]')).toBeNull();
  const source = root.querySelector('[data-stream-id="s0"]') as HTMLElement;
  expect(source.style.gridColumn).toBe('2');
  expect((source.querySelector('.osl-tl-pin') as HTMLButtonElement).disabled).toBe(false);
  expect(source.querySelector('audio')).not.toBeNull();
 });

 it('bounds mounted content in both axes while retaining pinned columns', () => {
  const data = input(); controller.update(data); frame();
  expect(root.querySelectorAll('[data-record-id]').length).toBeLessThan(300);
  expect(root.querySelector('[data-stream-id="s29"] [data-record-id]')).not.toBeNull();
  expect(root.querySelector('[data-stream-id="s20"] [data-record-id]')).toBeNull();
  viewport.scrollLeft = 4200; viewport.dispatchEvent(new Event('scroll')); frame();
  expect(root.querySelector('[data-stream-id="s20"] [data-record-id]')).not.toBeNull();
  expect(root.querySelector('[data-stream-id="s1"] [data-record-id]')).toBeNull();
  expect(root.querySelector('[data-stream-id="s29"] [data-record-id]')).not.toBeNull();
 });
 it('reuses cards, chart SVG and time labels on viewport state updates', () => {
  const data = input(); data.streams[1] = { ...data.streams[1], display: { renderer: 'metric', value_field: 'value' } };
  data.records = data.records.map(r => r.stream_id === 's1' ? { ...r, payload: { value: 50 } } : r);
  controller.update(data); frame();
  const card = root.querySelector('[data-record-id="s0-30"]');
  const chart = root.querySelector('.osl-tl-metric-svg');
  const tick = root.querySelector('.osl-tl-tick');
  expect(card).not.toBeNull(); expect(chart).not.toBeNull();
  controller.update({ ...data, centerMs: center + 60000, streams: [...data.streams] }); frame();
  expect(root.querySelector('[data-record-id="s0-30"]')).toBe(card);
  expect(root.querySelector('.osl-tl-metric-svg')).toBe(chart);
  expect(root.querySelector('.osl-tl-tick')).toBe(tick);
 });
 it('leaves sticky header layout untouched while scrolling, saving the date, and loading records', () => {
  const data = input(); controller.update(data); frame();
  const grid = root.querySelector('.osl-tl-grid')!;
  const corner = root.querySelector('.osl-tl-rail-head')!;
  // The corner must stick in both axes independently of the tall time rail.
  expect(corner.parentElement).toBe(grid);
  const observer = new MutationObserver(() => {});
  observer.observe(grid, { attributes: true });
  observer.observe(corner, { attributes: true, childList: true });
  for (const column of root.querySelectorAll('.osl-tl-col')) {
   observer.observe(column, { attributes: true });
   observer.observe(column.querySelector('.osl-tl-col-head')!, { attributes: true, childList: true, subtree: true });
  }
  viewport.scrollTop -= 120;
  viewport.scrollLeft = 240;
  viewport.dispatchEvent(new Event('scroll')); frame();
  controller.update({ ...data, centerMs: center - 60000, loading: true }); frame();
  controller.update({ ...data, streams: data.streams.map(s => ({ ...s })), records: data.records.map(r => ({ ...r })), loading: false }); frame();
  expect(observer.takeRecords()).toEqual([]);
  // Pinning still updates both the column position and its header controls.
  controller.update({ ...data, pinnedColumns: ['s0'] }); frame();
  expect(observer.takeRecords().length).toBeGreaterThan(0);
  const pinned = root.querySelector('.osl-tl-col[data-stream-id="s0"]') as HTMLElement;
  expect(pinned.classList.contains('is-pinned')).toBe(true);
  expect(pinned.querySelector('.osl-tl-pin')?.getAttribute('aria-pressed')).toBe('true');
  observer.disconnect();
 });
 it('keeps a playing media card mounted when it leaves the viewport', () => {
  const data = input();
  const record = data.records.find(r => r.id === 's0-30')!;
  record.media = [{ id: 'audio', mime: 'audio/webm', local: true, remote: false, size: '100' }];
  controller.update(data); frame();
  const audio = root.querySelector('audio')!;
  expect(audio.preload).toBe('none');
  Object.defineProperty(audio, 'paused', { value: false, configurable: true });
  viewport.scrollLeft = 4200; viewport.dispatchEvent(new Event('scroll')); frame();
  expect(audio.isConnected).toBe(true);
  Object.defineProperty(audio, 'paused', { value: true });
  viewport.dispatchEvent(new Event('scroll')); frame();
  expect(audio.isConnected).toBe(false);
 });
 it('places loading placeholders only where real card slots exist and delays the progress bar', () => {
  const emptyLoading = { ...input(), records: [], overview: [], loading: true };
  controller.update(emptyLoading); frame();
  // No fake column-wide placeholders when no cards exist
  expect(root.querySelector('.osl-tl-col-body.is-loading')).toBeNull();
  expect(root.querySelector('.osl-tl-placeholder')).toBeNull();
  expect(root.querySelector('.osl-tl-loading-bar.is-active')).toBeNull();
  vi.advanceTimersByTime(180);
  expect(root.querySelector('.osl-tl-loading-bar.is-active')).not.toBeNull();

  // Real card slot in s0 renders a placeholder ONLY in s0 at the exact card position
  const slotTime = new Date(center).toISOString();
  const slotEnd = new Date(center + 45 * 60000).toISOString();
  const withSlots: TimelineRenderInput = {
   ...emptyLoading,
   overview: [{
    stream_id: 's0',
    start: slotTime,
    end: slotEnd,
    count: '1',
    calculation: { id: 'slot', version: 1 },
    coverage: { complete: true }
   }]
  };
  controller.update(withSlots); frame();
  const s0Placeholders = root.querySelectorAll('[data-stream-id="s0"] .osl-tl-placeholder');
  const s1Placeholders = root.querySelectorAll('[data-stream-id="s1"] .osl-tl-placeholder');
  expect(s0Placeholders).toHaveLength(1);
  expect(s1Placeholders).toHaveLength(0);
  const phEl = s0Placeholders[0] as HTMLElement;
  const phTop = phEl.style.top;
  const phHeight = phEl.style.height;

  // Replacing the slot with the real record places the card at the exact same top and height
  controller.update({
   ...emptyLoading,
   loading: false,
   records: [{
    ...FIXTURE_RECORDS[0],
    id: 'real-1',
    stream_id: 's0',
    media: [],
    event_time: slotTime,
    end_time: slotEnd,
    payload: { title: 'Real card' }
   }]
  }); frame();
  expect(root.querySelector('.osl-tl-placeholder')).toBeNull();
  expect(root.querySelector('.osl-tl-loading-bar.is-active')).toBeNull();
  const realCard = root.querySelector('[data-record-id="real-1"]') as HTMLElement;
  expect(realCard).not.toBeNull();
  expect(realCard.style.top).toBe(phTop);
  expect(realCard.style.height).toBe(phHeight);
 });
 it('renders column headers without subheading metadata', () => {
  controller.update(input()); frame();
  expect(root.querySelector('[data-stream-id="s0"] .osl-tl-col-title')?.textContent).toBe('Stream 0');
  expect(root.querySelector('.osl-tl-col-meta')).toBeNull();
 });
 it('cancels scheduled rendering on unmount', () => {
  controller.update(input()); controller.destroy(); frame();
  expect(root.children).toHaveLength(0);
 });
 it('keeps fixed canvas height and scrollTop stable across scrolling and chunk loads, changing height only on zoom', () => {
  const bounds = { startMs: Date.parse('2021-01-01T00:00:00Z'), endMs: Date.parse('2026-11-24T23:59:59Z') };
  const data: TimelineRenderInput = { ...input(), bounds };
  controller.update(data); frame();
  const grid = root.querySelector('.osl-tl-grid') as HTMLElement;
  const initialHeight = grid.style.height;
  expect(parseInt(initialHeight, 10)).toBeGreaterThan(1_000_000);
  // Ticks are virtualized for the visible viewport rather than across all 6 years
  expect(root.querySelectorAll('.osl-tl-tick').length).toBeLessThan(60);
  const initialRangeCalls = callbacks.onRangeNeeded.mock.calls.length;

  // Scroll upward far enough to trigger a chunk fetch
  const scrolledTop = Math.max(0, viewport.scrollTop - 4000);
  viewport.scrollTop = scrolledTop;
  viewport.dispatchEvent(new Event('scroll'));
  frame();
  vi.advanceTimersByTime(150);

  expect(callbacks.onRangeNeeded.mock.calls.length).toBeGreaterThan(initialRangeCalls);
  expect(grid.style.height).toBe(initialHeight);
  expect(viewport.scrollTop).toBe(scrolledTop);

  // Loading state transitions and newly arriving chunks never alter canvas height or scrollTop
  controller.update({ ...data, loading: true }); frame();
  expect(grid.style.height).toBe(initialHeight);
  expect(viewport.scrollTop).toBe(scrolledTop);

  const loadedRecords = data.records.map(r => ({ ...r, id: `chunk-${r.id}` }));
  controller.update({ ...data, records: loadedRecords, loading: false }); frame();
  expect(grid.style.height).toBe(initialHeight);
  expect(viewport.scrollTop).toBe(scrolledTop);

  // Explicit jump within known bounds without zoom change keeps height fixed
  controller.scrollToTimestamp(Date.parse('2024-06-15T12:00:00Z')); frame();
  expect(grid.style.height).toBe(initialHeight);

  // Only zoom changes canvas/scrollbar height
  controller.scrollToTimestamp(Date.parse('2024-06-15T12:00:00Z'), 0.2); frame();
  const zoomedOutHeight = grid.style.height;
  expect(parseInt(zoomedOutHeight, 10)).toBeLessThan(parseInt(initialHeight, 10));

  // Zooming back to the original zoom restores the exact original height
  controller.scrollToTimestamp(Date.parse('2024-06-15T12:00:00Z'), data.zoom); frame();
  expect(grid.style.height).toBe(initialHeight);
 });
 it('caps DOM height at MAX_CANVAS_HEIGHT at extreme zoom while rendering items in-viewport', () => {
  const bounds = { startMs: Date.parse('2006-01-01T00:00:00Z'), endMs: Date.parse('2026-11-24T23:59:59Z') };
  const data: TimelineRenderInput = { ...input(), bounds, zoom: 3.0 };
  controller.update(data); frame();
  const grid = root.querySelector('.osl-tl-grid') as HTMLElement;
  expect(grid.style.height).toBe('15000000px');
  const card = root.querySelector('[data-record-id="s0-30"]') as HTMLElement | null;
  expect(card).not.toBeNull();
  const cardDomTop = parseFloat(card!.style.top);
  expect(cardDomTop).toBeGreaterThan(0);
  expect(cardDomTop).toBeLessThanOrEqual(15_000_000);
 });
 it('syncs current-time indicator coordinates to the grid and hides it when out of bounds', () => {
  vi.setSystemTime(center);
  const data = input();
  controller.update(data); frame();
  const grid = root.querySelector('.osl-tl-grid') as HTMLElement;
  const nowLine = root.querySelector('.osl-tl-now') as HTMLElement;
  expect(nowLine.style.display).toBe('block');
  expect(grid.classList.contains('has-now')).toBe(true);
  expect(grid.style.getPropertyValue('--tl-now-y')).toBe(nowLine.style.top);

  vi.setSystemTime(Date.parse('2035-01-01T00:00:00Z'));
  vi.advanceTimersByTime(30_000);
  expect(nowLine.style.display).toBe('none');
  expect(grid.classList.contains('has-now')).toBe(false);
  expect(grid.style.getPropertyValue('--tl-now-y')).toBe('');
 });

 it('keeps focus and updates text and detail targets when a record changes', () => {
  const data = input();
  const entry = data.records.find(r => r.id === 's0-30')!;
  controller.update({ ...data, records: [entry] }); frame();
  const button = root.querySelector<HTMLButtonElement>('[data-record-id="s0-30"]')!;
  button.focus();
  const edited = { ...entry, payload: { title: 'Revised' } };
  controller.update({ ...data, records: [edited] }); frame();
  expect(document.activeElement).toBe(button);
  expect(button.textContent).toContain('Revised');
  button.click();
  expect(callbacks.onSelectRecord).toHaveBeenCalledWith(edited);
 });
 it('keeps the active attachment through a reorder and discards a replaced file', () => {
  const data = input();
  const audio = { id: 'original', mime: 'audio/webm', local: true, remote: false };
  const image = { id: 'image', mime: 'image/png', local: true, remote: false };
  const record = { ...data.records.find(r => r.id === 's0-30')!, media: [audio] };
  controller.update({ ...data, records: [record] }); frame();
  const player = root.querySelector('audio')!;
  expect(player).not.toBeNull();
  const edited = { ...record, media: [image, audio] };
  controller.update({ ...data, records: [edited] }); frame();
  expect(root.querySelector('audio')).toBe(player);
  expect(root.querySelector('.osl-tl-media-count')?.textContent).toBe('2 / 2');
  root.querySelector<HTMLButtonElement>('.osl-tl-media-info')!.click();
  expect(callbacks.onSelectRecord).toHaveBeenCalledWith(edited);
  controller.update({ ...data, records: [{ ...record, media: [image] }] }); frame();
  expect(player.isConnected).toBe(false);
  expect(root.querySelector('.osl-tl-media-count')).toBeNull();
  expect(root.querySelector('img')?.getAttribute('src')).toBe('/media/image');
 });
 it('renders live interactive media cards with readable preview height and multi-attachment controls', () => {
  const data = input();
  const videoRec = data.records.find(r => r.id === 's0-30')!;
  videoRec.payload = { fields: { title: 'Morning clip' } };
  videoRec.media = [
   { id: 'vid-1', name: 'clip.mp4', mime: 'video/mp4', local: true, remote: false, size: '5000' },
   { id: 'img-2', name: 'frame.jpg', mime: 'image/jpeg', local: true, remote: false, size: '1200' }
  ];
  controller.update(data); frame();

  const card = root.querySelector('[data-record-id="s0-30"]') as HTMLElement;
  expect(card).not.toBeNull();
  expect(card.classList.contains('osl-tl-media-card')).toBe(true);
  expect(card.dataset.mediaType).toBe('video');
  // Video preview card gets a readable 16:9 footprint instead of a clipped 34px sliver
  expect(parseFloat(card.style.height)).toBeGreaterThanOrEqual(88);
  expect(card.querySelector('.osl-tl-media-play')).not.toBeNull();
  expect(card.querySelector('.osl-tl-media-info')).not.toBeNull();
  expect(card.querySelector('.osl-tl-media-count')?.textContent).toBe('1 / 2');

  const video = card.querySelector('video') as HTMLVideoElement;
  expect(video.src).not.toContain('#t=');
  expect(video.preload).toBe('auto');
  Object.defineProperty(video, 'duration', { value: 32, configurable: true });
  video.dispatchEvent(new Event('loadedmetadata'));
  expect(video.currentTime).toBeCloseTo(0.25);
  video.dispatchEvent(new Event('seeked'));
  expect(card.classList.contains('is-preview-ready')).toBe(true);
  expect(card.classList.contains('is-preview-loading')).toBe(false);

  // Cycling to the second attachment switches cleanly to the image preview
  (card.querySelector('.osl-tl-media-next') as HTMLButtonElement).click();
  expect(card.dataset.mediaType).toBe('img');
  expect(card.querySelector('.osl-tl-media-count')?.textContent).toBe('2 / 2');
  expect(card.querySelector('img')?.getAttribute('src')).toBe('/media/img-2');

  // Clicking Info opens record details
  (card.querySelector('.osl-tl-media-info') as HTMLButtonElement).click();
  expect(callbacks.onSelectRecord).toHaveBeenCalledWith(videoRec);
 });

 it('renders interactive map cards for location streams and groups nearby same-day samples into a route', () => {
  const data = input();
  data.streams[0] = { ...data.streams[0], id: 'geo', label: 'Location', display: { renderer: 'location' } };
  data.columnOrder = data.streams.map(s => s.id);
  data.records = [
   {
    ...FIXTURE_RECORDS[0],
    id: 'loc-1',
    stream_id: 'geo',
    media: [],
    event_time: new Date(center).toISOString(),
    end_time: null,
    payload: { latitude: 55.7558, longitude: 37.6173, accuracy: 15, location: 'Tverskaya' }
   },
   {
    ...FIXTURE_RECORDS[0],
    id: 'loc-2',
    stream_id: 'geo',
    media: [],
    event_time: new Date(center + 10 * 60000).toISOString(),
    end_time: null,
    payload: { latitude: 55.7601, longitude: 37.625, accuracy: 20, location: 'Kurskaya' }
   }
  ];
  controller.update(data); frame();

  const maps = root.querySelectorAll('.osl-tl-map-card');
  expect(maps).toHaveLength(1);
  const mapCard = maps[0] as HTMLElement;
  expect(parseFloat(mapCard.style.height)).toBeGreaterThanOrEqual(96);
  expect(mapCard.querySelector('.osl-tl-map-caption')?.textContent).toContain('2 samples');
  expect(mapCard.querySelector('.osl-tl-map-caption')?.textContent).toContain('Kurskaya');
  expect(mapCard.querySelectorAll('.osl-tl-map-controls button')).toHaveLength(4);
  const edited = { ...data.records[1], payload: { latitude: 55.8, longitude: 37.6, location: 'Updated location' } };
  controller.update({ ...data, records: [data.records[0], edited] }); frame();
  expect(root.querySelectorAll('.osl-tl-map-card')).toHaveLength(1);
  expect(root.querySelector('.osl-tl-map-caption')?.textContent).toContain('Updated location');
 });

 it('renders sparse station entries as a daily path and preserves unknown boarding locations', () => {
  const data = input();
  data.streams[0] = { ...data.streams[0], label: 'Troika', display: { renderer: 'structured' } };
  data.records = [0, 6, 8].map((hour, i) => ({
   ...FIXTURE_RECORDS[0], id: `station-${i}`, stream_id: data.streams[0].id, media: [],
   event_time: new Date(center + hour * 3600000).toISOString(), end_time: null,
   payload: { latitude: 55.789704 + i / 100, longitude: 37.558212,
    locationType: 'station', location: `Station ${i}`, presentation: { kind: 'location', primary: `Station ${i}` } }
  }));
  data.records.push({ ...data.records[0], id: 'bus',
   payload: { location: 'т65 электробус', presentation: { kind: 'location', primary: 'т65 электробус' } } } as typeof data.records[number]);
  controller.update(data); frame();
  const maps = root.querySelectorAll('.osl-tl-map-card');
  expect(maps).toHaveLength(1);
  expect(maps[0].querySelector('.osl-tl-map-caption')?.textContent).toBe('3 stations · Entry sequence');
  expect(root.querySelector('[data-record-id="bus"]')).not.toBeNull();
 });

 it('formats transaction cards and currency metrics with currency symbols and incoming/outgoing flow', () => {
  const data = input();
  data.streams[1] = { ...data.streams[1], display: { renderer: 'metric', value_field: 'value' }, unit: 'RUB' };
  data.records = [
   {
    ...FIXTURE_RECORDS[0],
    id: 'tx-out',
    stream_id: 's0',
    media: [],
    event_time: new Date(center).toISOString(),
    end_time: null,
    payload: {
     source: 'ZenMoney',
     money: { amount: -27000, currency: 'RUB' },
     presentation: { kind: 'transaction', primary: '−27000 RUB', secondary: 'Business · Максим К.' }
    }
   },
   {
    ...FIXTURE_RECORDS[0],
    id: 'tx-in',
    stream_id: 's0',
    media: [],
    event_time: new Date(center + 90 * 60000).toISOString(),
    end_time: null,
    payload: {
     source: 'ZenMoney',
     money: { amount: 50000, currency: 'RUB' },
     presentation: { kind: 'transaction', primary: '+50000 RUB', secondary: 'Income' }
    }
   },
   {
    ...FIXTURE_RECORDS[0],
    id: 'spend-1',
    stream_id: 's1',
    media: [],
    event_time: new Date(center).toISOString(),
    end_time: null,
    payload: { value: 27000, unit: 'RUB' }
   }
  ];
  controller.update(data); frame();

  const outCard = root.querySelector('[data-record-id="tx-out"]') as HTMLElement;
  const inCard = root.querySelector('[data-record-id="tx-in"]') as HTMLElement;
  expect(outCard.dataset.kind).toBe('transaction');
  expect(outCard.dataset.flow).toBe('out');
  expect(outCard.querySelector('.osl-tl-card-title')?.textContent).toBe('−27,000 ₽');
  expect(outCard.textContent).not.toContain('RUB');
  expect(inCard.dataset.flow).toBe('in');
  expect(inCard.querySelector('.osl-tl-card-title')?.textContent).toBe('+50,000 ₽');

  const metricValue = root.querySelector('[data-stream-id="s1"] .osl-tl-metric-value');
  expect(metricValue?.textContent).toBe('27000');
  expect(metricValue?.getAttribute('aria-label')).toContain('₽');
  expect(metricValue?.getAttribute('aria-label')).not.toContain('RUB');
  expect(root.querySelector('.osl-tl-metric-scale')).toBeNull();
 });

 it('gracefully demotes overflow pinned columns on narrow phones and re-pins them on wider viewports', () => {
  Object.defineProperty(viewport, 'clientWidth', { value: 360, configurable: true });
  const data: TimelineRenderInput = { ...input(), pinnedColumns: ['s28', 's29'] };
  controller.update(data); frame();

  const col28 = root.querySelector('[data-stream-id="s28"]') as HTMLElement;
  const col29 = root.querySelector('[data-stream-id="s29"]') as HTMLElement;
  // Both remain first in order with aria-pressed="true", but neither traps the 360px viewport as sticky
  expect(col28.classList.contains('is-pinned')).toBe(false);
  expect(col28.classList.contains('is-pinned-overflow')).toBe(true);
  expect(col29.classList.contains('is-pinned-overflow')).toBe(true);
  expect(col28.querySelector('.osl-tl-pin')?.getAttribute('aria-pressed')).toBe('true');

  // Widening to desktop restores sticky pinning automatically without mutating preferences
  Object.defineProperty(viewport, 'clientWidth', { value: 1200, configurable: true });
  controller.update({ ...data }); frame();
  expect(col28.classList.contains('is-pinned')).toBe(true);
  expect(col28.classList.contains('is-pinned-overflow')).toBe(false);
  expect(col29.classList.contains('is-pinned')).toBe(true);
 });

 it('requires a touch hold before starting column reorder so touch scrolling is never hijacked', () => {
  const data = input();
  controller.update(data); frame();
  const header = root.querySelector('[data-stream-id="s0"] .osl-tl-col-head') as HTMLElement;

  // Touch drag immediately moving 20px cancels reorder instead of hijacking scroll
  header.dispatchEvent(new PointerEvent('pointerdown', { pointerId: 1, button: 0, clientX: 100, clientY: 20, pointerType: 'touch', bubbles: true }));
  window.dispatchEvent(new PointerEvent('pointermove', { pointerId: 1, clientX: 120, clientY: 20, pointerType: 'touch' }));
  expect(viewport.classList.contains('is-reordering')).toBe(false);
  window.dispatchEvent(new PointerEvent('pointerup', { pointerId: 1, clientX: 120, clientY: 20, pointerType: 'touch' }));

  // Mouse drag still activates immediately after >= 5px horizontal movement
  header.dispatchEvent(new PointerEvent('pointerdown', { pointerId: 2, button: 0, clientX: 100, clientY: 20, pointerType: 'mouse', bubbles: true }));
  window.dispatchEvent(new PointerEvent('pointermove', { pointerId: 2, clientX: 112, clientY: 20, pointerType: 'mouse' }));
  expect(viewport.classList.contains('is-reordering')).toBe(true);
  window.dispatchEvent(new PointerEvent('pointerup', { pointerId: 2, clientX: 112, clientY: 20, pointerType: 'mouse' }));
  expect(viewport.classList.contains('is-reordering')).toBe(false);
 });

 it('labels midnight once without overlaying a second date on the first column', () => {
  const midnight = new Date(2026, 10, 24).getTime();
  controller.update({ ...input(), centerMs: midnight }); frame();
  const tick = root.querySelector<HTMLTimeElement>(`time[datetime="${new Date(midnight).toISOString()}"]`)!;
  expect(tick.title).toContain('2026');
  expect(tick.getAttribute('aria-label')).toBe(tick.title);
  expect(root.querySelector('.osl-tl-day-tag')).toBeNull();
 });
 it('does not duplicate time-rail labels as day-tag pills at year/decade zoom', () => {
  const bounds = { startMs: Date.parse('2000-01-01T00:00:00Z'), endMs: Date.parse('2026-11-24T23:59:59Z') };
  const data: TimelineRenderInput = { ...input(), bounds, zoom: 0.0006 };
  controller.update(data); frame();
  expect(root.querySelectorAll('.osl-tl-tick').length).toBeGreaterThan(2);
  expect(root.querySelectorAll('.osl-tl-day-tag').length).toBe(0);
 });

 it('keeps vertical timeline position fixed while changing window height in both normal and compressed canvases', () => {
  const bounds = { startMs: Date.parse('2006-01-01T00:00:00Z'), endMs: Date.parse('2026-11-24T23:59:59Z') };
  // zoom 3.0 over ~21 years exceeds MAX_CANVAS_HEIGHT -> compressed canvas
  const data: TimelineRenderInput = { ...input(), bounds, zoom: 3.0 };
  controller.update(data); frame();

  const visibleTime = root.querySelector('.osl-tl-visible-time') as HTMLElement;
  const initialLabel = visibleTime.textContent;
  const initialScrollTop = viewport.scrollTop;
  const card = () => root.querySelector('[data-record-id="s0-30"]') as HTMLElement | null;
  const screenCenter = (vh: number) => 48 + (vh - 48) * 0.5;
  expect(card()).not.toBeNull();
  expect(parseFloat(card()!.style.top) - viewport.scrollTop).toBeCloseTo(screenCenter(600), 1);

  // Shrink window height -> centered card stays centered and visible timestamp does not drift
  Object.defineProperty(viewport, 'clientHeight', { value: 360, configurable: true });
  window.dispatchEvent(new Event('resize'));
  expect(visibleTime.textContent).toBe(initialLabel);
  expect(parseFloat(card()!.style.top) - viewport.scrollTop).toBeCloseTo(screenCenter(360), 1);

  // Grow window height -> centered card stays centered
  Object.defineProperty(viewport, 'clientHeight', { value: 920, configurable: true });
  window.dispatchEvent(new Event('resize'));
  expect(visibleTime.textContent).toBe(initialLabel);
  expect(parseFloat(card()!.style.top) - viewport.scrollTop).toBeCloseTo(screenCenter(920), 1);

  // Return to original height -> exact original scrollTop restored without emitting drifted viewport change
  Object.defineProperty(viewport, 'clientHeight', { value: 600, configurable: true });
  window.dispatchEvent(new Event('resize'));
  frame();
  vi.advanceTimersByTime(200);
  expect(viewport.scrollTop).toBeCloseTo(initialScrollTop, 1);
  expect(visibleTime.textContent).toBe(initialLabel);
  expect(callbacks.onViewportChange).not.toHaveBeenCalled();
 });

 it('keeps both vertical and horizontal timeline positions fixed across window width and height resizes', () => {
  Object.defineProperty(viewport, 'clientWidth', { value: 1200, configurable: true });
  Object.defineProperty(viewport, 'clientHeight', { value: 800, configurable: true });
  const data: TimelineRenderInput = {
   ...input(),
   pinnedColumns: ['s28', 's29'],
   columnWidths: Object.fromEntries(Array.from({ length: 30 }, (_, i) => [`s${i}`, 320]))
  };
  controller.update(data); frame();

  // User scrolls vertically to a new time and horizontally to column s5
  const userScrollTop = viewport.scrollTop - 360;
  viewport.scrollTop = userScrollTop;
  // Two sticky pinned cols (640px) + 5 unpinned cols (1600px) -> s5 sits flush at sticky edge
  viewport.scrollLeft = 5 * 320;
  viewport.dispatchEvent(new Event('scroll'));
  frame();
  vi.advanceTimersByTime(150);

  const visibleTime = root.querySelector('.osl-tl-visible-time') as HTMLElement;
  const savedLabel = visibleTime.textContent;
  const savedViewportCalls = callbacks.onViewportChange.mock.calls.length;
  expect(savedViewportCalls).toBe(1);

  // Resize width down to phone (360px: rail shrinks, columns capped, sticky pins demoted) and height to 460px
  Object.defineProperty(viewport, 'clientWidth', { value: 360, configurable: true });
  Object.defineProperty(viewport, 'clientHeight', { value: 460, configurable: true });
  window.dispatchEvent(new Event('resize'));
  frame();

  // Vertical time stays centered on the user's scrolled timestamp
  expect(visibleTime.textContent).toBe(savedLabel);
  expect(viewport.scrollTop).toBeCloseTo(userScrollTop + (800 - 460) * 0.5, 1);
  // s5 stays aligned at the left edge of the scrollable viewport (after 2 overflow pinned cols + 5 cols)
  expect(viewport.scrollLeft).toBeGreaterThan(0);
  expect(root.querySelector('[data-stream-id="s5"] [data-record-id]')).not.toBeNull();

  // Transient 0x0 resize (minimized/hidden window) must not corrupt saved position
  Object.defineProperty(viewport, 'clientWidth', { value: 0, configurable: true });
  Object.defineProperty(viewport, 'clientHeight', { value: 0, configurable: true });
  window.dispatchEvent(new Event('resize'));
  frame();

  // Restore original 1200x800 desktop window -> both scrollTop and scrollLeft return to exact saved values
  Object.defineProperty(viewport, 'clientWidth', { value: 1200, configurable: true });
  Object.defineProperty(viewport, 'clientHeight', { value: 800, configurable: true });
  window.dispatchEvent(new Event('resize'));
  frame();
  vi.advanceTimersByTime(200);

  expect(viewport.scrollTop).toBeCloseTo(userScrollTop, 1);
  expect(viewport.scrollLeft).toBeCloseTo(5 * 320, 1);
  expect(visibleTime.textContent).toBe(savedLabel);
  expect(callbacks.onViewportChange).toHaveBeenCalledTimes(savedViewportCalls);
 });

 it('preserves timeline position when browser clamps scrollTop before resize event fires', () => {
  const data = input();
  controller.update(data); frame();
  const visibleTime = root.querySelector('.osl-tl-visible-time') as HTMLElement;
  const savedLabel = visibleTime.textContent;
  const savedScrollTop = viewport.scrollTop;

  // Simulate browser changing clientHeight and clamping scrollTop, dispatching scroll BEFORE resize
  Object.defineProperty(viewport, 'clientHeight', { value: 900, configurable: true });
  viewport.scrollTop = savedScrollTop - 500;
  viewport.dispatchEvent(new Event('scroll'));
  frame();
  vi.advanceTimersByTime(200);

  expect(viewport.scrollTop).toBeCloseTo(savedScrollTop - (900 - 600) * 0.5, 1);
  expect(visibleTime.textContent).toBe(savedLabel);
  expect(callbacks.onViewportChange).not.toHaveBeenCalled();
 });

 it('renders proportional interval cards with sliver/compact/full transitions and preserves focus as a live timer grows', () => {
  const data = input();
  const timeStream = { ...FIXTURE_STREAMS[0], id: 'time_entries', label: 'Time' };
  const startIso = new Date(center).toISOString();
  const shortDone = {
   ...FIXTURE_RECORDS[0],
   id: 'done-tall',
   stream_id: 'time_entries',
   media: [],
   event_time: new Date(center - 120 * 60_000).toISOString(),
   end_time: new Date(center).toISOString(),
   payload: { title: 'Deep work', project: 'OSL', project_color: '#0b57d0', status: 'tracked' }
  };
  const running = {
   ...FIXTURE_RECORDS[0],
   id: 'live-timer',
   stream_id: 'time_entries',
   media: [],
   event_time: startIso,
   end_time: null,
   payload: { title: 'OSL updates', status: 'running', fields: { title: 'OSL updates', end_time: null } }
  };

  const renderAt = (elapsedMin: number) => {
   controller.update({
    ...data,
    streams: [timeStream],
    records: [shortDone, running],
    columnOrder: ['time_entries'],
    pinnedColumns: [],
    zoom: 1.2,
    centerMs: center,
    nowMs: center + elapsedMin * 60_000
   });
   frame();
  };

  // At 5 minutes (6px tall at zoom 1.2): renders as a clean sliver without clipped text, full width next to 2h block.
  renderAt(5);
  const doneEl = root.querySelector<HTMLButtonElement>('[data-record-id="done-tall"]')!;
  const liveEl = root.querySelector<HTMLButtonElement>('[data-record-id="live-timer"]')!;
  expect(doneEl.classList.contains('is-interval')).toBe(true);
  expect(doneEl.classList.contains('is-tall')).toBe(true);
  expect(doneEl.style.height).toBe('144px');
  expect(doneEl.style.width).toBe('calc(100% - 8px)');
  expect(doneEl.style.getPropertyValue('--stream-color')).toBe('#0b57d0');

  expect(liveEl.classList.contains('is-interval')).toBe(true);
  expect(liveEl.dataset.density).toBe('sliver');
  expect(liveEl.style.height).toBe('6px');
  expect(liveEl.style.width).toBe('calc(100% - 8px)');
  expect(liveEl.childElementCount).toBe(0);
  expect(liveEl.getAttribute('aria-label')).toContain('OSL updates');
  liveEl.focus();

  // At 15 minutes (18px tall): transitions in-place to compact tight single-line card while keeping focus.
  renderAt(15);
  expect(root.querySelector('[data-record-id="live-timer"]')).toBe(liveEl);
  expect(document.activeElement).toBe(liveEl);
  expect(liveEl.dataset.density).toBe('compact');
  expect(liveEl.classList.contains('is-tight')).toBe(true);
  expect(liveEl.style.height).toBe('18px');
  expect(liveEl.querySelector('.osl-tl-card-title')?.textContent).toBe('OSL updates');

  // At 45 minutes (54px tall): transitions to full tall card while keeping the same button.
  renderAt(45);
  expect(root.querySelector('[data-record-id="live-timer"]')).toBe(liveEl);
  expect(liveEl.dataset.density).toBe('full');
  expect(liveEl.classList.contains('is-tall')).toBe(true);
  expect(liveEl.style.height).toBe('54px');
  expect(liveEl.querySelector('.osl-tl-card-sub')?.textContent).toContain('Running');
 });

 it('positions hover tooltips relative to the timeline host container and flips near edges', () => {
  const data = input();
  controller.update(data); frame();
  const card = root.querySelector<HTMLButtonElement>('[data-record-id="s0-30"]')!;
  const tooltip = root.querySelector<HTMLElement>('.osl-tl-tooltip')!;

  vi.spyOn(root, 'getBoundingClientRect').mockReturnValue({
   left: 40,
   top: 120,
   right: 640,
   bottom: 620,
   width: 600,
   height: 500,
   x: 40,
   y: 120,
   toJSON: () => ({})
  });
  Object.defineProperties(tooltip, {
   offsetWidth: { value: 180, configurable: true },
   offsetHeight: { value: 60, configurable: true }
  });

  // Hover near top-left inside offset host: tooltip tracks cursor in host-local coordinates (not shifted down by 120px).
  card.dispatchEvent(new MouseEvent('mouseenter', { clientX: 140, clientY: 220 }));
  expect(tooltip.hidden).toBe(false);
  expect(tooltip.style.transform).toBe('translate(112px, 112px)');

  // Hover near bottom-right edge of host: tooltip flips left and above the cursor instead of colliding with it.
  card.dispatchEvent(new MouseEvent('mousemove', { bubbles: true, clientX: 590, clientY: 590 }));
  expect(tooltip.style.transform).toBe('translate(358px, 398px)');
 });
});

it('includes long intervals and line neighbors at viewport boundaries', () => {
 const index = new ViewportIndex([{ top: 0, height: 1000 }, { top: 10, height: 10 }, { top: 1100, height: 10 }], i => i.top, i => i.height);
 expect(index.range(500, 600)).toEqual([0, 2]);
 expect(index.range(1001, 1050)).toEqual([2, 2]);
 expect(index.range(1001, 1050, 1)).toEqual([1, 3]);
});
