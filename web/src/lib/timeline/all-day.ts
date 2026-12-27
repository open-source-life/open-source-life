export interface AllDayGroup<T> {
	key: string;
	startMs: number;
	entries: T[];
}

/** Group date-only entries by their local calendar day, preserving source identities. */
export function splitAllDayEntries<T extends { isAllDay: boolean; startMs: number }>(entries: T[]) {
	const timed: T[] = [];
	const groups = new Map<string, AllDayGroup<T>>();
	for (const entry of entries) {
		if (!entry.isAllDay) { timed.push(entry); continue; }
		const day = new Date(entry.startMs);
		day.setHours(0, 0, 0, 0);
		const key = `all-day:${day.getFullYear()}-${day.getMonth() + 1}-${day.getDate()}`;
		let group = groups.get(key);
		if (!group) {
			group = { key, startMs: day.getTime(), entries: [] };
			groups.set(key, group);
		}
		group.entries.push(entry);
	}
	return { timed, groups: [...groups.values()] };
}
