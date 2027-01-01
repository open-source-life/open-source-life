/**
 * Dr. Gloria Willcox's Feeling Wheel (1982) — 6 core emotions, 36 secondary feelings,
 * and 36 nuanced outer feelings (78 total), paired with Russell valence-arousal scores.
 */

export type WillcoxCoreId = 'joyful' | 'powerful' | 'peaceful' | 'sad' | 'mad' | 'scared';
export type WillcoxRing = 1 | 2 | 3;

export interface WillcoxCoreSpec {
	id: WillcoxCoreId;
	label: string;
	coreIndex: number;
	startDeg: number;
	endDeg: number;
	valence: number;
	arousal: number;
	ringColors: readonly [string, string, string];
	ringInks: readonly [string, string, string];
}

export interface WillcoxFeeling {
	id: string;
	label: string;
	core: WillcoxCoreId;
	coreIndex: number;
	secondary?: string;
	ring: WillcoxRing;
	/** Sector index 0..5 within the core (only for rings 2 and 3). */
	branchIndex: number;
	valence: number;
	arousal: number;
	fill: string;
	ink: string;
}

export const WILLCOX_CORES: readonly WillcoxCoreSpec[] = [
	{
		id: 'joyful',
		label: 'Joyful',
		coreIndex: 0,
		startDeg: 0,
		endDeg: 60,
		valence: 0.85,
		arousal: 0.45,
		ringColors: ['#D97706', '#F59E0B', '#FDE68A'],
		ringInks: ['#FFFFFF', '#18181B', '#451A03']
	},
	{
		id: 'powerful',
		label: 'Powerful',
		coreIndex: 1,
		startDeg: 60,
		endDeg: 120,
		valence: 0.75,
		arousal: 0.55,
		ringColors: ['#C2410C', '#F97316', '#FED7AA'],
		ringInks: ['#FFFFFF', '#FFFFFF', '#7C2D12']
	},
	{
		id: 'peaceful',
		label: 'Peaceful',
		coreIndex: 2,
		startDeg: 120,
		endDeg: 180,
		valence: 0.75,
		arousal: -0.5,
		ringColors: ['#15803D', '#22C55E', '#BBF7D0'],
		ringInks: ['#FFFFFF', '#052E16', '#14532D']
	},
	{
		id: 'sad',
		label: 'Sad',
		coreIndex: 3,
		startDeg: 180,
		endDeg: 240,
		valence: -0.75,
		arousal: -0.5,
		ringColors: ['#1D4ED8', '#3B82F6', '#BFDBFE'],
		ringInks: ['#FFFFFF', '#FFFFFF', '#1E3A8A']
	},
	{
		id: 'mad',
		label: 'Mad',
		coreIndex: 4,
		startDeg: 240,
		endDeg: 300,
		valence: -0.8,
		arousal: 0.75,
		ringColors: ['#B91C1C', '#EF4444', '#FECACA'],
		ringInks: ['#FFFFFF', '#FFFFFF', '#7F1D1D']
	},
	{
		id: 'scared',
		label: 'Scared',
		coreIndex: 5,
		startDeg: 300,
		endDeg: 360,
		valence: -0.75,
		arousal: 0.7,
		ringColors: ['#6D28D9', '#8B5CF6', '#DDD6FE'],
		ringInks: ['#FFFFFF', '#FFFFFF', '#3B0764']
	}
] as const;

interface BranchSeed {
	core: WillcoxCoreId;
	middle: [id: string, label: string, v: number, a: number];
	outer: [id: string, label: string, v: number, a: number];
}

const WILLCOX_BRANCHES: readonly BranchSeed[] = [
	// Joyful (0..5)
	{ core: 'joyful', middle: ['excited', 'Excited', 0.85, 0.8], outer: ['daring', 'Daring', 0.7, 0.85] },
	{ core: 'joyful', middle: ['sensuous', 'Sensuous', 0.75, 0.4], outer: ['fascinating', 'Fascinating', 0.75, 0.55] },
	{ core: 'joyful', middle: ['energetic', 'Energetic', 0.8, 0.85], outer: ['stimulating', 'Stimulating', 0.75, 0.75] },
	{ core: 'joyful', middle: ['cheerful', 'Cheerful', 0.85, 0.5], outer: ['amused', 'Amused', 0.8, 0.45] },
	{ core: 'joyful', middle: ['creative', 'Creative', 0.75, 0.5], outer: ['extravagant', 'Extravagant', 0.65, 0.7] },
	{ core: 'joyful', middle: ['aware', 'Aware', 0.6, 0.25], outer: ['delightful', 'Delightful', 0.9, 0.45] },
	// Powerful (0..5)
	{ core: 'powerful', middle: ['faithful', 'Faithful', 0.65, 0.15], outer: ['confident', 'Confident', 0.8, 0.45] },
	{ core: 'powerful', middle: ['important', 'Important', 0.65, 0.35], outer: ['discerning', 'Discerning', 0.55, 0.25] },
	{ core: 'powerful', middle: ['hopeful', 'Hopeful', 0.75, 0.35], outer: ['surprised', 'Surprised', 0.3, 0.8] },
	{ core: 'powerful', middle: ['appreciated', 'Appreciated', 0.8, 0.2], outer: ['valuable', 'Valuable', 0.8, 0.25] },
	{ core: 'powerful', middle: ['respected', 'Respected', 0.8, 0.25], outer: ['worthwhile', 'Worthwhile', 0.75, 0.2] },
	{ core: 'powerful', middle: ['proud', 'Proud', 0.85, 0.5], outer: ['successful', 'Successful', 0.9, 0.55] },
	// Peaceful (0..5)
	{ core: 'peaceful', middle: ['content', 'Content', 0.75, -0.45], outer: ['relaxed', 'Relaxed', 0.75, -0.6] },
	{ core: 'peaceful', middle: ['thoughtful', 'Thoughtful', 0.45, -0.25], outer: ['pensive', 'Pensive', 0.2, -0.35] },
	{ core: 'peaceful', middle: ['intimate', 'Intimate', 0.8, -0.2], outer: ['responsive', 'Responsive', 0.65, 0.05] },
	{ core: 'peaceful', middle: ['loving', 'Loving', 0.9, -0.1], outer: ['serene', 'Serene', 0.8, -0.65] },
	{ core: 'peaceful', middle: ['trusting', 'Trusting', 0.7, -0.25], outer: ['sentimental', 'Sentimental', 0.4, -0.35] },
	{ core: 'peaceful', middle: ['nurturing', 'Nurturing', 0.8, -0.15], outer: ['thankful', 'Thankful', 0.85, -0.2] },
	// Sad (0..5)
	{ core: 'sad', middle: ['sleepy', 'Sleepy', -0.25, -0.8], outer: ['apathetic', 'Apathetic', -0.5, -0.75] },
	{ core: 'sad', middle: ['bored', 'Bored', -0.4, -0.65], outer: ['tired', 'Tired', -0.35, -0.75] },
	{ core: 'sad', middle: ['lonely', 'Lonely', -0.75, -0.55], outer: ['isolated', 'Isolated', -0.8, -0.6] },
	{ core: 'sad', middle: ['depressed', 'Depressed', -0.9, -0.7], outer: ['inferior', 'Inferior', -0.8, -0.45] },
	{ core: 'sad', middle: ['ashamed', 'Ashamed', -0.8, -0.25], outer: ['stupid', 'Stupid', -0.75, -0.3] },
	{ core: 'sad', middle: ['guilty', 'Guilty', -0.75, -0.2], outer: ['remorseful', 'Remorseful', -0.75, -0.35] },
	// Mad (0..5)
	{ core: 'mad', middle: ['hurt', 'Hurt', -0.75, 0.25], outer: ['jealous', 'Jealous', -0.7, 0.5] },
	{ core: 'mad', middle: ['hostile', 'Hostile', -0.85, 0.8], outer: ['sarcastic', 'Sarcastic', -0.45, 0.3] },
	{ core: 'mad', middle: ['angry', 'Angry', -0.8, 0.8], outer: ['frustrated', 'Frustrated', -0.7, 0.65] },
	{ core: 'mad', middle: ['selfish', 'Selfish', -0.55, 0.25], outer: ['distant', 'Distant', -0.45, -0.35] },
	{ core: 'mad', middle: ['hateful', 'Hateful', -0.95, 0.8], outer: ['irritated', 'Irritated', -0.6, 0.55] },
	{ core: 'mad', middle: ['critical', 'Critical', -0.55, 0.4], outer: ['skeptical', 'Skeptical', -0.3, 0.2] },
	// Scared (0..5)
	{ core: 'scared', middle: ['rejected', 'Rejected', -0.8, 0.2], outer: ['bewildered', 'Bewildered', -0.5, 0.45] },
	{ core: 'scared', middle: ['confused', 'Confused', -0.45, 0.35], outer: ['discouraged', 'Discouraged', -0.65, -0.3] },
	{ core: 'scared', middle: ['helpless', 'Helpless', -0.8, 0.15], outer: ['insignificant', 'Insignificant', -0.75, -0.35] },
	{ core: 'scared', middle: ['submissive', 'Submissive', -0.45, -0.25], outer: ['inadequate', 'Inadequate', -0.75, -0.15] },
	{ core: 'scared', middle: ['insecure', 'Insecure', -0.65, 0.4], outer: ['embarrassed', 'Embarrassed', -0.65, 0.5] },
	{ core: 'scared', middle: ['anxious', 'Anxious', -0.7, 0.75], outer: ['overwhelmed', 'Overwhelmed', -0.75, 0.85] }
];

const CORE_BY_ID: ReadonlyMap<WillcoxCoreId, WillcoxCoreSpec> = new Map(
	WILLCOX_CORES.map((c) => [c.id, c])
);

export const WILLCOX_FEELINGS: readonly WillcoxFeeling[] = (() => {
	const list: WillcoxFeeling[] = [];
	for (const core of WILLCOX_CORES) {
		list.push({
			id: core.id,
			label: core.label,
			core: core.id,
			coreIndex: core.coreIndex,
			ring: 1,
			branchIndex: -1,
			valence: core.valence,
			arousal: core.arousal,
			fill: core.ringColors[0],
			ink: core.ringInks[0]
		});
	}
	const branchCount = new Map<WillcoxCoreId, number>();
	for (const b of WILLCOX_BRANCHES) {
		const core = CORE_BY_ID.get(b.core)!;
		const idx = branchCount.get(b.core) ?? 0;
		branchCount.set(b.core, idx + 1);
		list.push({
			id: b.middle[0],
			label: b.middle[1],
			core: b.core,
			coreIndex: core.coreIndex,
			ring: 2,
			branchIndex: idx,
			valence: b.middle[2],
			arousal: b.middle[3],
			fill: core.ringColors[1],
			ink: core.ringInks[1]
		});
		list.push({
			id: b.outer[0],
			label: b.outer[1],
			core: b.core,
			coreIndex: core.coreIndex,
			secondary: b.middle[0],
			ring: 3,
			branchIndex: idx,
			valence: b.outer[2],
			arousal: b.outer[3],
			fill: core.ringColors[2],
			ink: core.ringInks[2]
		});
	}
	return list;
})();

export const FEELINGS_BY_ID: ReadonlyMap<string, WillcoxFeeling> = new Map(
	WILLCOX_FEELINGS.map((f) => [f.id, f])
);

export function feelingBreadcrumb(feeling: WillcoxFeeling): string {
	const coreLabel = CORE_BY_ID.get(feeling.core)?.label ?? feeling.core;
	if (feeling.ring === 1) return coreLabel;
	if (feeling.ring === 2) return `${coreLabel} › ${feeling.label}`;
	const secLabel = feeling.secondary ? FEELINGS_BY_ID.get(feeling.secondary)?.label : undefined;
	return secLabel ? `${coreLabel} › ${secLabel} › ${feeling.label}` : `${coreLabel} › ${feeling.label}`;
}

/**
 * Hierarchical + mixed-emotion selection on Willcox's Feeling Wheel:
 * - Tapping an already-selected feeling deselects it.
 * - Tapping another feeling in the same core family replaces the existing pick in that family
 *   in place (supports core -> secondary -> specific drill-down without double-counting).
 * - Tapping a feeling in a different core family adds a co-occurring mixed emotion (up to maxCores).
 */
export function toggleWillcoxSelection(
	currentIds: readonly string[],
	targetId: string,
	maxCores = 3
): string[] {
	const target = FEELINGS_BY_ID.get(targetId);
	if (!target) return [...currentIds];
	if (currentIds.includes(targetId)) {
		return currentIds.filter((id) => id !== targetId);
	}
	const sameCoreIdx = currentIds.findIndex((id) => FEELINGS_BY_ID.get(id)?.core === target.core);
	if (sameCoreIdx >= 0) {
		const next = [...currentIds];
		next[sameCoreIdx] = targetId;
		return next;
	}
	if (currentIds.length >= maxCores) {
		return [...currentIds.slice(1), targetId];
	}
	return [...currentIds, targetId];
}

export function summarizeWillcoxSelection(selected: readonly WillcoxFeeling[]): {
	emotion: string;
	core: WillcoxCoreId;
	secondary?: string;
	ring: WillcoxRing;
	emotions: string[];
	valence: number;
	arousal: number;
	title: string;
} | null {
	if (selected.length === 0) return null;
	const primary = selected[0];
	const valence = Number(
		(selected.reduce((sum, f) => sum + f.valence, 0) / selected.length).toFixed(2)
	);
	const arousal = Number(
		(selected.reduce((sum, f) => sum + f.arousal, 0) / selected.length).toFixed(2)
	);
	const title = selected.map((f) => f.label).join(' + ');
	return {
		emotion: primary.id,
		core: primary.core,
		...(primary.secondary ? { secondary: primary.secondary } : {}),
		ring: primary.ring,
		emotions: selected.map((f) => f.id),
		valence,
		arousal,
		title
	};
}

/** Polar coordinates (angleDeg clockwise from 12 o'clock) -> SVG (x, y). */
export function polarToCartesian(radius: number, angleDeg: number): { x: number; y: number } {
	const rad = ((angleDeg - 90) * Math.PI) / 180;
	return {
		x: Number((radius * Math.cos(rad)).toFixed(2)),
		y: Number((radius * Math.sin(rad)).toFixed(2))
	};
}

/** Generates an SVG donut-wedge path between innerR..outerR and startDeg..endDeg. */
export function wedgePath(innerR: number, outerR: number, startDeg: number, endDeg: number): string {
	const p1 = polarToCartesian(outerR, startDeg);
	const p2 = polarToCartesian(outerR, endDeg);
	const p3 = polarToCartesian(innerR, endDeg);
	const p4 = polarToCartesian(innerR, startDeg);
	const largeArc = endDeg - startDeg > 180 ? 1 : 0;
	return `M ${p1.x} ${p1.y} A ${outerR} ${outerR} 0 ${largeArc} 1 ${p2.x} ${p2.y} L ${p3.x} ${p3.y} A ${innerR} ${innerR} 0 ${largeArc} 0 ${p4.x} ${p4.y} Z`;
}
