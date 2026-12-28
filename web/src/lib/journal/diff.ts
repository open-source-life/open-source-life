export interface DiffPart {
	type: 'same' | 'del' | 'add';
	text: string;
}

const MAX_LCS_CELLS = 200_000;

function coalesce(parts: DiffPart[]): DiffPart[] {
	const out: DiffPart[] = [];
	for (const part of parts) {
		if (!part.text) continue;
		const prev = out[out.length - 1];
		if (prev && prev.type === part.type) {
			prev.text += part.text;
		} else {
			out.push({ type: part.type, text: part.text });
		}
	}
	// Collapse single whitespace-only "same" bridges between adjacent edits
	// so multi-word replacements read cleanly as one removed phrase + one added phrase.
	const merged: DiffPart[] = [];
	for (let i = 0; i < out.length; i++) {
		const cur = out[i];
		const prev = merged[merged.length - 1];
		const next = out[i + 1];
		if (cur.type === 'same' && /^[ \t]+$/.test(cur.text) && prev && next && prev.type !== 'same' && next.type !== 'same') {
			// Fold the whitespace into both sides of the surrounding edit run.
			const delParts: string[] = [];
			const addParts: string[] = [];
			// Rewind the immediately preceding del/add run from merged.
			while (merged.length > 0 && merged[merged.length - 1].type !== 'same') {
				const popped = merged.pop()!;
				if (popped.type === 'del') delParts.unshift(popped.text);
				else addParts.unshift(popped.text);
			}
			delParts.push(cur.text);
			addParts.push(cur.text);
			// Consume the following del/add run.
			let j = i + 1;
			while (j < out.length && out[j].type !== 'same') {
				if (out[j].type === 'del') delParts.push(out[j].text);
				else addParts.push(out[j].text);
				j++;
			}
			const delText = delParts.join('');
			const addText = addParts.join('');
			if (delText) merged.push({ type: 'del', text: delText });
			if (addText) merged.push({ type: 'add', text: addText });
			i = j - 1;
		} else {
			merged.push(cur);
		}
	}
	return merged;
}

function lcsDiff(a: string[], b: string[]): DiffPart[] {
	const n = a.length;
	const m = b.length;
	const width = m + 1;
	const dp = new Int32Array((n + 1) * width);

	for (let i = n - 1; i >= 0; i--) {
		const row = i * width;
		const nextRow = (i + 1) * width;
		for (let j = m - 1; j >= 0; j--) {
			if (a[i] === b[j]) {
				dp[row + j] = dp[nextRow + j + 1] + 1;
			} else {
				const down = dp[nextRow + j];
				const right = dp[row + j + 1];
				dp[row + j] = down >= right ? down : right;
			}
		}
	}

	const parts: DiffPart[] = [];
	let i = 0;
	let j = 0;
	while (i < n && j < m) {
		if (a[i] === b[j]) {
			parts.push({ type: 'same', text: a[i] });
			i++;
			j++;
		} else if (dp[(i + 1) * width + j] >= dp[i * width + j + 1]) {
			parts.push({ type: 'del', text: a[i] });
			i++;
		} else {
			parts.push({ type: 'add', text: b[j] });
			j++;
		}
	}
	while (i < n) parts.push({ type: 'del', text: a[i++] });
	while (j < m) parts.push({ type: 'add', text: b[j++] });
	return coalesce(parts);
}

/**
 * Computes a minimal, human-readable inline diff between two text values.
 * Uses word+whitespace tokens when small enough for LCS, falling back to
 * line-level LCS and finally whole-block replacement for very large texts.
 */
export function diffText(before: string, after: string): DiffPart[] {
	if (before === after) {
		return before ? [{ type: 'same', text: before }] : [];
	}
	if (!before) return [{ type: 'add', text: after }];
	if (!after) return [{ type: 'del', text: before }];

	const wordA = before.match(/\s+|\S+/g) ?? [before];
	const wordB = after.match(/\s+|\S+/g) ?? [after];
	if (wordA.length * wordB.length <= MAX_LCS_CELLS) {
		return lcsDiff(wordA, wordB);
	}

	const lineA = before.split(/(?<=\n)/);
	const lineB = after.split(/(?<=\n)/);
	if (lineA.length * lineB.length <= MAX_LCS_CELLS) {
		return lcsDiff(lineA, lineB);
	}

	return [
		{ type: 'del', text: before },
		{ type: 'add', text: after }
	];
}
