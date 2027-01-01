import { describe, expect, it } from 'vitest';
import { WILLCOX_FEELINGS, toggleWillcoxSelection } from './emotions';

describe('Willcox Feeling Wheel selection rules', () => {
	it('contains all 78 Willcox feelings (6 core, 36 secondary, 36 outer)', () => {
		expect(WILLCOX_FEELINGS).toHaveLength(78);
		expect(WILLCOX_FEELINGS.filter((f) => f.ring === 1)).toHaveLength(6);
		expect(WILLCOX_FEELINGS.filter((f) => f.ring === 2)).toHaveLength(36);
		expect(WILLCOX_FEELINGS.filter((f) => f.ring === 3)).toHaveLength(36);
	});

	it('replaces within the same core family instead of stacking redundant nuances', () => {
		let ids = toggleWillcoxSelection([], 'scared');
		expect(ids).toEqual(['scared']);
		// Drilling down Scared -> Anxious -> Overwhelmed replaces in place
		ids = toggleWillcoxSelection(ids, 'anxious');
		expect(ids).toEqual(['anxious']);
		ids = toggleWillcoxSelection(ids, 'overwhelmed');
		expect(ids).toEqual(['overwhelmed']);
		// Switching branch inside Scared (Embarrassed, Insignificant) still keeps 1 per core
		ids = toggleWillcoxSelection(ids, 'embarrassed');
		expect(ids).toEqual(['embarrassed']);
		ids = toggleWillcoxSelection(ids, 'insignificant');
		expect(ids).toEqual(['insignificant']);
	});

	it('allows co-occurring mixed emotions across distinct core families up to 3', () => {
		let ids = toggleWillcoxSelection([], 'anxious'); // scared
		ids = toggleWillcoxSelection(ids, 'excited'); // joyful
		expect(ids).toEqual(['anxious', 'excited']);

		// Refining scared in-place preserves primary order
		ids = toggleWillcoxSelection(ids, 'overwhelmed');
		expect(ids).toEqual(['overwhelmed', 'excited']);

		// Adding a 3rd distinct core works; a 4th rotates the oldest
		ids = toggleWillcoxSelection(ids, 'thankful'); // peaceful
		expect(ids).toEqual(['overwhelmed', 'excited', 'thankful']);
		ids = toggleWillcoxSelection(ids, 'frustrated'); // mad
		expect(ids).toEqual(['excited', 'thankful', 'frustrated']);

		// Tapping a selected feeling deselects it
		ids = toggleWillcoxSelection(ids, 'thankful');
		expect(ids).toEqual(['excited', 'frustrated']);
	});
});
