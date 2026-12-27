/** A sorted interval index keeps scrolling proportional to visible items, not archive size. */
export class ViewportIndex<T> {
	readonly items: T[];
	private tops: number[];
	private bottoms: number[];

	constructor(items: T[], top: (item: T) => number, height: (item: T) => number) {
		this.items = [...items].sort((a, b) => top(a) - top(b));
		this.tops = this.items.map(top);
		let bottom = -Infinity;
		this.bottoms = this.items.map((item) => (bottom = Math.max(bottom, top(item) + height(item))));
	}

	range(top: number, bottom: number, neighbors = 0): [number, number] {
		return [
			Math.max(0, lowerBound(this.bottoms, top) - neighbors),
			Math.min(this.items.length, lowerBound(this.tops, bottom) + neighbors)
		];
	}
}

function lowerBound(values: number[], target: number): number {
	let lo = 0, hi = values.length;
	while (lo < hi) {
		const mid = (lo + hi) >>> 1;
		if (values[mid] < target) lo = mid + 1;
		else hi = mid;
	}
	return lo;
}

/** Preserve unchanged source arrays so viewport/selection updates reuse their layout. */
export function groupByStream<T extends { stream_id: string }>(items: T[], previous: Map<string, T[]>) {
	const groups = new Map<string, T[]>();
	for (const item of items) {
		const group = groups.get(item.stream_id);
		if (group) group.push(item);
		else groups.set(item.stream_id, [item]);
	}
	for (const [id, group] of groups) {
		const old = previous.get(id);
		if (old?.length === group.length && group.every((item, index) => item === old[index])) groups.set(id, old);
	}
	return groups;
}

export const VERTICAL_OVERSCAN = 320;
