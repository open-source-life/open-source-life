/** Formatting utilities: preserve precision and keep 0 distinct from missing. */

// Intl construction is expensive enough to stall a large Timeline render. Reuse
// the few format/time-zone combinations used by cards and time-axis labels.
const dateFormatters = new Map<string, Intl.DateTimeFormat>();
export function dateTimeFormatter(options: Intl.DateTimeFormatOptions, locale = 'en-GB') {
	const key = `${locale}:${JSON.stringify(options)}`;
	let formatter = dateFormatters.get(key);
	if (!formatter) {
		formatter = new Intl.DateTimeFormat(locale, options);
		if (dateFormatters.size >= 32) dateFormatters.delete(dateFormatters.keys().next().value!);
		dateFormatters.set(key, formatter);
	}
	return formatter;
}

export function formatExactTimestamp(
	iso: string | null | undefined,
	tz?: string,
	referenceDate: Date = new Date()
): string {
	if (!iso) return 'Unknown time';
	const date = new Date(iso);
	if (Number.isNaN(date.getTime())) return iso;
	try {
		const dateParts = dateTimeFormatter({
			timeZone: tz || undefined,
			year: 'numeric',
			month: 'short',
			day: 'numeric'
		}).formatToParts(date);
		const refYear = dateTimeFormatter({
			timeZone: tz || undefined,
			year: 'numeric'
		}).format(referenceDate);
		const day = dateParts.find((p) => p.type === 'day')?.value;
		const month = dateParts.find((p) => p.type === 'month')?.value;
		const year = dateParts.find((p) => p.type === 'year')?.value;
		const time = formatShortTime(iso, tz);
		if (day && month && year) {
			const dateText = year === refYear ? `${day} ${month}` : `${day} ${month} ${year}`;
			return `${dateText}, ${time}`;
		}
		return `${dateTimeFormatter({
			timeZone: tz || undefined,
			day: 'numeric',
			month: 'short',
			...(date.getFullYear() === referenceDate.getFullYear() ? {} : { year: 'numeric' })
		}).format(date)}, ${time}`;
	} catch {
		return date.toISOString();
	}
}

export function formatShortTime(iso: string | null | undefined, tz?: string): string {
	if (!iso) return 'Undated';
	const date = new Date(iso);
	if (Number.isNaN(date.getTime())) return iso;
	try {
		return dateTimeFormatter({
			timeZone: tz || undefined,
			hour: '2-digit',
			minute: '2-digit',
			hour12: false
		}).format(date);
	} catch {
		return iso.slice(11, 16);
	}
}

export function formatDateHeading(ms: number, tz?: string): string {
	try {
		return dateTimeFormatter({
			timeZone: tz || undefined,
			weekday: 'short',
			day: 'numeric',
			month: 'short',
			year: 'numeric'
		}).format(ms);
	} catch {
		return new Date(ms).toISOString().slice(0, 10);
	}
}

export function formatISODate(date: Date, tz?: string): string {
	try {
		const parts = new Intl.DateTimeFormat('en-CA', {
			timeZone: tz || undefined,
			year: 'numeric',
			month: '2-digit',
			day: '2-digit'
		}).formatToParts(date);
		const y = parts.find((p) => p.type === 'year')?.value;
		const m = parts.find((p) => p.type === 'month')?.value;
		const d = parts.find((p) => p.type === 'day')?.value;
		if (y && m && d) return `${y}-${m}-${d}`;
	} catch {
		// fallback below
	}
	return date.toISOString().slice(0, 10);
}

export function formatShortDateLabel(dateIso: string, referenceDate: Date = new Date()): string {
	const parsed = parseISODate(dateIso);
	if (!parsed) return dateIso;
	const dt = new Date(Date.UTC(parsed.year, parsed.month - 1, parsed.day, 12, 0, 0));
	if (Number.isNaN(dt.getTime())) return dateIso;
	try {
		const sameYear = parsed.year === referenceDate.getFullYear();
		return dateTimeFormatter({
			timeZone: 'UTC',
			day: 'numeric',
			month: 'short',
			...(sameYear ? {} : { year: 'numeric' })
		}).format(dt);
	} catch {
		return dateIso;
	}
}

export function parseISODate(dateIso: string): { year: number; month: number; day: number } | null {
	const match = dateIso.trim().match(/^(\d{4})-(\d{2})-(\d{2})$/);
	if (!match) return null;
	const year = Number(match[1]);
	const month = Number(match[2]);
	const day = Number(match[3]);
	if (month < 1 || month > 12 || day < 1 || day > 31) return null;
	const dt = new Date(Date.UTC(year, month - 1, day));
	if (
		dt.getUTCFullYear() !== year ||
		dt.getUTCMonth() !== month - 1 ||
		dt.getUTCDate() !== day
	) {
		return null;
	}
	return { year, month, day };
}

export function formatISODateParts(year: number, month: number, day: number): string {
	return `${String(year).padStart(4, '0')}-${String(month).padStart(2, '0')}-${String(day).padStart(2, '0')}`;
}

export function shiftISODate(dateIso: string, deltaDays: number): string {
	const parsed = parseISODate(dateIso);
	if (!parsed) return dateIso;
	const dt = new Date(Date.UTC(parsed.year, parsed.month - 1, parsed.day + deltaDays));
	return formatISODateParts(dt.getUTCFullYear(), dt.getUTCMonth() + 1, dt.getUTCDate());
}

export function formatDisplayDate(dateIso: string): string {
	const parsed = parseISODate(dateIso);
	if (!parsed) return dateIso;
	const dt = new Date(Date.UTC(parsed.year, parsed.month - 1, parsed.day, 12, 0, 0));
	try {
		return dateTimeFormatter({
			timeZone: 'UTC',
			day: 'numeric',
			month: 'short',
			year: 'numeric'
		}).format(dt);
	} catch {
		return dateIso;
	}
}

export interface CalendarDayCell {
	iso: string;
	day: number;
	inMonth: boolean;
}

/** Builds a Monday-first 6×7 calendar grid for the given 1-based month. */
export function buildCalendarMonthGrid(year: number, month: number): CalendarDayCell[] {
	const firstUtc = new Date(Date.UTC(year, month - 1, 1));
	// Convert JS Sunday=0..Saturday=6 into Monday=0..Sunday=6
	const startOffset = (firstUtc.getUTCDay() + 6) % 7;
	const cells: CalendarDayCell[] = [];
	for (let i = 0; i < 42; i++) {
		const dt = new Date(Date.UTC(year, month - 1, 1 - startOffset + i));
		const y = dt.getUTCFullYear();
		const m = dt.getUTCMonth() + 1;
		const d = dt.getUTCDate();
		cells.push({
			iso: formatISODateParts(y, m, d),
			day: d,
			inMonth: y === year && m === month
		});
	}
	return cells;
}

export function formatDurationMs(ms: number): string {
	if (!Number.isFinite(ms) || ms < 0) return '';
	const totalSec = Math.round(ms / 1000);
	if (totalSec < 60) return `${totalSec}s`;
	const mins = Math.floor(totalSec / 60);
	const remSec = totalSec % 60;
	if (mins < 60) return remSec > 0 ? `${mins}m ${remSec}s` : `${mins}m`;
	const hrs = Math.floor(mins / 60);
	const remMin = mins % 60;
	return remMin > 0 ? `${hrs}h ${remMin}m` : `${hrs}h`;
}

export function formatBytes(size: string | number | undefined): string {
	if (size === undefined || size === null || size === '') return 'Unknown size';
	const num = typeof size === 'number' ? size : Number(size);
	if (!Number.isFinite(num) || num < 0) return String(size);
	if (num < 1024) return `${num} B`;
	if (num < 1024 * 1024) return `${(num / 1024).toFixed(1)} KB`;
	if (num < 1024 * 1024 * 1024) return `${(num / (1024 * 1024)).toFixed(1)} MB`;
	return `${(num / (1024 * 1024 * 1024)).toFixed(2)} GB`;
}

export type ValueState = 'value' | 'zero' | 'missing' | 'pending' | 'failed' | 'estimated' | 'na';

export interface FormattedValue {
	text: string;
	exactText: string;
	state: ValueState;
}

/** Distinguishes zero, missing, pending, failed, estimated, and not applicable explicitly. */
export function formatScientificValue(
	value: unknown,
	unit?: string,
	quality?: string
): FormattedValue {
	const u = unit ? ` ${unit}` : '';
	if (value === null || value === undefined || value === '') {
		return { text: 'No data', exactText: 'No data', state: 'missing' };
	}
	if (typeof value === 'string') {
		const lower = value.trim().toLowerCase();
		if (lower === 'pending') return { text: 'Pending', exactText: 'pending', state: 'pending' };
		if (lower === 'failed') return { text: 'Failed', exactText: 'failed', state: 'failed' };
		if (lower === 'n/a' || lower === 'na' || lower === 'not_applicable') {
			return { text: 'N/A', exactText: value, state: 'na' };
		}
		return { text: `${value}${u}`, exactText: `${value}${u}`, state: 'value' };
	}
	if (typeof value === 'number') {
		const exact = `${value}${u}`;
		const rounded = Number.isInteger(value) ? String(value) : value.toFixed(2).replace(/\.?0+$/, '');
		const state: ValueState =
			quality === 'estimated'
				? 'estimated'
				: value === 0
					? 'zero'
					: 'value';
		const prefix = state === 'estimated' ? '~' : '';
		return { text: `${prefix}${rounded}${u}`, exactText: exact, state };
	}
	if (typeof value === 'boolean') {
		return { text: value ? 'Yes' : 'No', exactText: String(value), state: 'value' };
	}
	const json = JSON.stringify(value);
	return { text: json, exactText: json, state: 'value' };
}

export function syncStatusLabel(status: string | undefined): {
	label: string;
	tone: 'synced' | 'local' | 'conflict' | 'muted';
} {
	switch (status) {
		case 'synced':
			return { label: 'Synced', tone: 'synced' };
		case 'syncing':
			return { label: 'Syncing', tone: 'local' };
		case 'standalone':
			return { label: 'Standalone', tone: 'muted' };
		case 'offline':
			return { label: 'Offline', tone: 'muted' };
		case 'error':
			return { label: 'Sync error', tone: 'conflict' };
		default:
			return { label: status || 'Unknown', tone: 'muted' };
	}
}

export function originLabel(origin: string | undefined): {
	label: string;
	description: string;
} {
	switch (origin) {
		case 'imported':
			return { label: 'Imported', description: 'From an external source' };
		case 'authored':
			return { label: 'Created here', description: 'Written or edited in app' };
		case 'derived':
			return { label: 'Calculated', description: 'Computed from other data' };
		default:
			return { label: origin || 'Unknown', description: '' };
	}
}
