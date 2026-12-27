import type { WikiEntry } from '../api/types';
import { displayWikiName, fileExtension } from './tree';

export type BaseLayout = 'table' | 'cards' | 'list' | 'kanban';

export interface BaseSortRule {
	property: string;
	direction: 'ASC' | 'DESC';
}

export interface BaseGroupRule {
	property: string;
	direction: 'ASC' | 'DESC';
}

export interface ObsidianBaseView {
	type: BaseLayout;
	rawType: string;
	name: string;
	filters?: unknown;
	order?: string[];
	sort?: BaseSortRule[];
	groupBy?: BaseGroupRule;
	limit?: number;
	image?: string;
}

export interface ObsidianBase {
	filters?: unknown;
	formulas: Record<string, string>;
	properties: Record<string, { displayName?: string }>;
	views: ObsidianBaseView[];
}

export interface BaseRow {
	entry: WikiEntry;
	values: Record<string, unknown>;
	image?: string;
}

export interface BaseGroup {
	key: string;
	rows: BaseRow[];
}

export interface EvaluatedBaseView {
	columns: { key: string; label: string }[];
	rows: BaseRow[];
	groups: BaseGroup[];
	groupKey?: string;
}

// --- Minimal universal YAML parser (mappings, sequences, flow lists/maps, scalars) ---

function stripYamlComment(line: string): string {
	let quote: '"' | "'" | null = null;
	for (let i = 0; i < line.length; i++) {
		const ch = line[i];
		if (quote) {
			if (ch === '\\' && quote === '"') i++;
			else if (ch === quote) quote = null;
		} else if (ch === '"' || ch === "'") {
			quote = ch;
		} else if (ch === '#' && (i === 0 || /\s/.test(line[i - 1]))) {
			return line.slice(0, i);
		}
	}
	return line;
}

function splitFlow(inner: string): string[] {
	const parts: string[] = [];
	let cur = '';
	let depth = 0;
	let quote: '"' | "'" | null = null;
	for (let i = 0; i < inner.length; i++) {
		const ch = inner[i];
		if (quote) {
			cur += ch;
			if (ch === '\\' && quote === '"' && i + 1 < inner.length) cur += inner[++i];
			else if (ch === quote) quote = null;
		} else if (ch === '"' || ch === "'") {
			quote = ch;
			cur += ch;
		} else if (ch === '[' || ch === '{') {
			depth++;
			cur += ch;
		} else if (ch === ']' || ch === '}') {
			depth--;
			cur += ch;
		} else if (ch === ',' && depth === 0) {
			if (cur.trim()) parts.push(cur.trim());
			cur = '';
		} else {
			cur += ch;
		}
	}
	if (cur.trim()) parts.push(cur.trim());
	return parts;
}

function findUnquotedColon(s: string): number {
	let quote: '"' | "'" | null = null;
	let depth = 0;
	for (let i = 0; i < s.length; i++) {
		const ch = s[i];
		if (quote) {
			if (ch === '\\' && quote === '"') i++;
			else if (ch === quote) quote = null;
		} else if (ch === '"' || ch === "'") {
			quote = ch;
		} else if (ch === '[' || ch === '{' || ch === '(') {
			depth++;
		} else if (ch === ']' || ch === '}' || ch === ')') {
			depth = Math.max(0, depth - 1);
		} else if (ch === ':' && depth === 0 && (i + 1 === s.length || /\s/.test(s[i + 1]))) {
			return i;
		}
	}
	return -1;
}

function parseScalar(raw: string): unknown {
	const s = raw.trim();
	if (!s || s === 'null' || s === '~') return null;
	if (s === 'true') return true;
	if (s === 'false') return false;
	if ((s.startsWith('"') && s.endsWith('"')) || (s.startsWith("'") && s.endsWith("'"))) {
		const inner = s.slice(1, -1);
		return s.startsWith('"') ? inner.replace(/\\(["\\nrt])/g, (_, c) => (c === 'n' ? '\n' : c === 't' ? '\t' : c === 'r' ? '\r' : c)) : inner.replace(/''/g, "'");
	}
	if (s.startsWith('[') && s.endsWith(']')) {
		return splitFlow(s.slice(1, -1)).map(parseScalar);
	}
	if (s.startsWith('{') && s.endsWith('}')) {
		const obj: Record<string, unknown> = {};
		for (const part of splitFlow(s.slice(1, -1))) {
			const c = findUnquotedColon(part);
			if (c > 0) obj[String(parseScalar(part.slice(0, c)))] = parseScalar(part.slice(c + 1));
		}
		return obj;
	}
	if (/^-?\d+(?:\.\d+)?$/.test(s)) return Number(s);
	return s;
}

interface YLine {
	indent: number;
	text: string;
}

export function parseYaml(raw: string): unknown {
	const lines: YLine[] = [];
	for (const full of raw.replace(/\r\n/g, '\n').split('\n')) {
		const clean = stripYamlComment(full).replace(/\s+$/, '');
		if (!clean.trim()) continue;
		const indent = clean.length - clean.trimStart().length;
		lines.push({ indent, text: clean.trimStart() });
	}
	if (lines.length === 0) return {};

	let pos = 0;

	const parseBlock = (minIndent: number): unknown => {
		if (pos >= lines.length || lines[pos].indent < minIndent) return null;
		const baseIndent = lines[pos].indent;
		if (lines[pos].text === '-' || lines[pos].text.startsWith('- ')) {
			const arr: unknown[] = [];
			while (pos < lines.length && lines[pos].indent === baseIndent && (lines[pos].text === '-' || lines[pos].text.startsWith('- '))) {
				const rest = lines[pos].text.slice(1).trim();
				pos++;
				if (!rest) {
					arr.push(parseBlock(baseIndent + 1));
				} else {
					const colon = findUnquotedColon(rest);
					if (colon > 0) {
						const obj: Record<string, unknown> = {};
						const k = String(parseScalar(rest.slice(0, colon)));
						const vRaw = rest.slice(colon + 1).trim();
						obj[k] = vRaw ? parseScalar(vRaw) : parseBlock(baseIndent + 2);
						while (pos < lines.length && lines[pos].indent > baseIndent) {
							const itemIndent = lines[pos].indent;
							const c = findUnquotedColon(lines[pos].text);
							if (c <= 0) break;
							const key = String(parseScalar(lines[pos].text.slice(0, c)));
							const valRaw = lines[pos].text.slice(c + 1).trim();
							pos++;
							obj[key] = valRaw ? parseScalar(valRaw) : parseBlock(itemIndent + 1);
						}
						arr.push(obj);
					} else {
						arr.push(parseScalar(rest));
					}
				}
			}
			return arr;
		}

		const obj: Record<string, unknown> = {};
		while (pos < lines.length && lines[pos].indent === baseIndent) {
			const line = lines[pos].text;
			const colon = findUnquotedColon(line);
			if (colon <= 0) {
				pos++;
				continue;
			}
			const key = String(parseScalar(line.slice(0, colon)));
			const valRaw = line.slice(colon + 1).trim();
			pos++;
			if (valRaw === '|' || valRaw === '>') {
				const block: string[] = [];
				while (pos < lines.length && lines[pos].indent > baseIndent) {
					block.push(lines[pos].text);
					pos++;
				}
				obj[key] = block.join(valRaw === '|' ? '\n' : ' ');
			} else if (valRaw) {
				obj[key] = parseScalar(valRaw);
			} else {
				obj[key] = parseBlock(baseIndent + 1);
			}
		}
		return obj;
	};

	return parseBlock(0);
}

// --- Obsidian Bases schema normalization ---

export function normalizeLayoutType(rawType?: string, hasGroupBy = false): BaseLayout {
	const t = (rawType || '').toLowerCase().trim();
	if (t === 'cards' || t === 'card' || t === 'gallery' || t === 'grid') return 'cards';
	if (t === 'list') return 'list';
	if (t === 'kanban' || t === 'board') return 'kanban';
	if (t === 'table') return 'table';
	return hasGroupBy ? 'kanban' : 'table';
}

function parseGroupRule(raw: unknown): BaseGroupRule | undefined {
	if (typeof raw === 'string' && raw.trim()) {
		return { property: raw.trim(), direction: 'ASC' };
	}
	if (raw && typeof raw === 'object') {
		const rec = raw as Record<string, unknown>;
		const prop = typeof rec.property === 'string' ? rec.property.trim() : '';
		if (prop) {
			return {
				property: prop,
				direction: String(rec.direction || 'ASC').toUpperCase() === 'DESC' ? 'DESC' : 'ASC'
			};
		}
	}
	return undefined;
}

export function parseObsidianBase(raw: string): ObsidianBase {
	const parsed = parseYaml(raw);
	const root = parsed && typeof parsed === 'object' && !Array.isArray(parsed) ? (parsed as Record<string, unknown>) : {};

	const formulas: Record<string, string> = {};
	if (root.formulas && typeof root.formulas === 'object' && !Array.isArray(root.formulas)) {
		for (const [k, v] of Object.entries(root.formulas as Record<string, unknown>)) {
			if (typeof v === 'string') formulas[k] = v;
		}
	}

	const properties: Record<string, { displayName?: string }> = {};
	if (root.properties && typeof root.properties === 'object' && !Array.isArray(root.properties)) {
		for (const [k, v] of Object.entries(root.properties as Record<string, unknown>)) {
			if (v && typeof v === 'object' && typeof (v as Record<string, unknown>).displayName === 'string') {
				properties[k] = { displayName: String((v as Record<string, unknown>).displayName) };
			}
		}
	}

	const rawViews = Array.isArray(root.views) ? root.views : [];
	const views: ObsidianBaseView[] = rawViews
		.filter((v): v is Record<string, unknown> => Boolean(v && typeof v === 'object'))
		.map((v, idx) => {
			const groupBy =
				parseGroupRule(v.groupBy) ??
				parseGroupRule(v.columnProperty) ??
				parseGroupRule(v.groupProperty) ??
				parseGroupRule(v.laneProperty);
			const rawType = typeof v.type === 'string' ? v.type : 'table';
			const type = normalizeLayoutType(rawType, Boolean(groupBy));
			const sort: BaseSortRule[] = Array.isArray(v.sort)
				? v.sort
						.filter((s): s is Record<string, unknown> => Boolean(s && typeof s === 'object' && typeof (s as Record<string, unknown>).property === 'string'))
						.map((s) => ({
							property: String(s.property),
							direction: String(s.direction || 'ASC').toUpperCase() === 'DESC' ? 'DESC' : 'ASC'
						}))
				: [];
			return {
				type,
				rawType,
				name: typeof v.name === 'string' && v.name.trim() ? v.name.trim() : type[0].toUpperCase() + type.slice(1) + (idx > 0 ? ` ${idx + 1}` : ''),
				filters: v.filters,
				order: Array.isArray(v.order) ? v.order.map(String) : undefined,
				sort: sort.length > 0 ? sort : undefined,
				groupBy,
				limit: typeof v.limit === 'number' && v.limit > 0 ? v.limit : undefined,
				image: typeof v.image === 'string' ? v.image : undefined
			};
		});

	if (views.length === 0) {
		views.push({ type: 'table', rawType: 'table', name: 'Table' });
	}

	return { filters: root.filters, formulas, properties, views };
}

// --- Universal expression & filter evaluator ---

function folderOf(path: string): string {
	const slash = path.lastIndexOf('/');
	return slash > 0 ? path.slice(0, slash) : '';
}

function resolveProp(entry: WikiEntry, propKey: string, base: ObsidianBase, seen = new Set<string>()): unknown {
	const key = propKey.trim();
	if (key.startsWith('formula.')) {
		const name = key.slice(8);
		if (seen.has(name) || !(name in base.formulas)) return undefined;
		seen.add(name);
		return evalExpr(base.formulas[name], entry, base, seen);
	}
	if (key.startsWith('file.')) {
		const field = key.slice(5);
		switch (field) {
			case 'name':
				return displayWikiName(entry);
			case 'basename':
				return displayWikiName(entry);
			case 'path':
				return entry.path;
			case 'folder':
				return folderOf(entry.path);
			case 'ext':
				return fileExtension(entry.name);
			case 'size':
				return entry.size;
			case 'mtime':
			case 'ctime':
				return entry.modified_at || '';
			case 'tags':
				return entry.tags ?? [];
			case 'links':
				return entry.links ?? [];
			case 'file':
				return entry.name;
			default:
				return undefined;
		}
	}
	const propName = key.startsWith('note.') ? key.slice(5) : key;
	const props = entry.properties;
	if (!props) return undefined;
	if (propName in props) return props[propName];
	const lower = propName.toLowerCase();
	for (const [k, v] of Object.entries(props)) {
		if (k.toLowerCase() === lower) return v;
	}
	return undefined;
}

type Tok = { kind: 'str' | 'num' | 'id' | 'op' | 'punc'; val: string };

function tokenize(expr: string): Tok[] {
	const toks: Tok[] = [];
	let i = 0;
	while (i < expr.length) {
		const ch = expr[i];
		if (/\s/.test(ch)) {
			i++;
			continue;
		}
		if (ch === '"' || ch === "'") {
			const q = ch;
			let s = '';
			i++;
			while (i < expr.length && expr[i] !== q) {
				if (expr[i] === '\\' && i + 1 < expr.length) s += expr[++i];
				else s += expr[i];
				i++;
			}
			i++;
			toks.push({ kind: 'str', val: s });
			continue;
		}
		const two = expr.slice(i, i + 2);
		if (two === '&&' || two === '||' || two === '==' || two === '!=' || two === '>=' || two === '<=') {
			toks.push({ kind: 'op', val: two });
			i += 2;
			continue;
		}
		if ('!><+-*/'.includes(ch)) {
			toks.push({ kind: 'op', val: ch });
			i++;
			continue;
		}
		if ('().,[]'.includes(ch)) {
			toks.push({ kind: 'punc', val: ch });
			i++;
			continue;
		}
		if (/\d/.test(ch)) {
			let n = '';
			while (i < expr.length && /[\d.]/.test(expr[i])) n += expr[i++];
			toks.push({ kind: 'num', val: n });
			continue;
		}
		if (/[\p{L}_$]/u.test(ch)) {
			let id = '';
			while (i < expr.length && /[\p{L}\p{N}_$-]/u.test(expr[i])) id += expr[i++];
			toks.push({ kind: 'id', val: id });
			continue;
		}
		i++;
	}
	return toks;
}

function asArray(v: unknown): unknown[] {
	if (Array.isArray(v)) return v;
	if (v === undefined || v === null || v === '') return [];
	return [v];
}

function compareValues(a: unknown, b: unknown): number {
	if (a === b) return 0;
	if (a === undefined || a === null || a === '') return -1;
	if (b === undefined || b === null || b === '') return 1;
	if (typeof a === 'number' && typeof b === 'number') return a - b;
	if (typeof a === 'boolean' && typeof b === 'boolean') return Number(a) - Number(b);
	const sa = String(a).toLowerCase();
	const sb = String(b).toLowerCase();
	return sa.localeCompare(sb, undefined, { numeric: true });
}

function callMethod(target: unknown, name: string, args: unknown[], entry: WikiEntry): unknown {
	if (target === '__FILE__') {
		const tags = (entry.tags ?? []).map((t) => t.toLowerCase());
		const folder = folderOf(entry.path).toLowerCase();
		const links = (entry.links ?? []).map((l) => l.toLowerCase());
		if (name === 'hasTag') {
			return args.some((a) => {
				const q = String(a).replace(/^#/, '').toLowerCase();
				return tags.some((t) => t === q || t.startsWith(`${q}/`));
			});
		}
		if (name === 'inFolder') {
			const q = String(args[0] ?? '').replace(/^\/+|\/+$/g, '').toLowerCase();
			return !q ? true : folder === q || folder.startsWith(`${q}/`);
		}
		if (name === 'hasLink') {
			const q = String(args[0] ?? '').replace(/\.md$/i, '').toLowerCase();
			return links.some((l) => l.replace(/\.md$/i, '') === q || l.endsWith(`/${q}`));
		}
		if (name === 'hasProperty') {
			const q = String(args[0] ?? '').toLowerCase();
			return Boolean(entry.properties && Object.keys(entry.properties).some((k) => k.toLowerCase() === q));
		}
		return false;
	}

	switch (name) {
		case 'isEmpty':
			return target === undefined || target === null || target === '' || (Array.isArray(target) && target.length === 0);
		case 'contains': {
			const needle = String(args[0] ?? '').toLowerCase();
			if (Array.isArray(target)) return target.some((x) => String(x).toLowerCase() === needle || String(x).toLowerCase().includes(needle));
			return String(target ?? '').toLowerCase().includes(needle);
		}
		case 'containsAny': {
			const list = asArray(target).map((x) => String(x).toLowerCase());
			return args.some((a) => list.includes(String(a).toLowerCase()));
		}
		case 'containsAll': {
			const list = asArray(target).map((x) => String(x).toLowerCase());
			return args.every((a) => list.includes(String(a).toLowerCase()));
		}
		case 'startsWith':
			return String(target ?? '').toLowerCase().startsWith(String(args[0] ?? '').toLowerCase());
		case 'endsWith':
			return String(target ?? '').toLowerCase().endsWith(String(args[0] ?? '').toLowerCase());
		case 'lower':
			return String(target ?? '').toLowerCase();
		case 'upper':
			return String(target ?? '').toUpperCase();
		case 'trim':
			return String(target ?? '').trim();
		default:
			return undefined;
	}
}

export function evalExpr(expr: string, entry: WikiEntry, base: ObsidianBase, seen = new Set<string>()): unknown {
	const toks = tokenize(expr);
	let pos = 0;
	const peek = () => toks[pos];
	const eat = () => toks[pos++];

	const parseOr = (): unknown => {
		let left = parseAnd();
		while (peek()?.val === '||') {
			eat();
			const right = parseAnd();
			left = Boolean(left) || Boolean(right);
		}
		return left;
	};

	const parseAnd = (): unknown => {
		let left = parseCmp();
		while (peek()?.val === '&&') {
			eat();
			const right = parseCmp();
			left = Boolean(left) && Boolean(right);
		}
		return left;
	};

	const parseCmp = (): unknown => {
		let left = parseAdd();
		const op = peek()?.val;
		if (op === '==' || op === '!=' || op === '>' || op === '>=' || op === '<' || op === '<=') {
			eat();
			const right = parseAdd();
			const c = compareValues(left, right);
			if (op === '==') return c === 0;
			if (op === '!=') return c !== 0;
			if (op === '>') return c > 0;
			if (op === '>=') return c >= 0;
			if (op === '<') return c < 0;
			return c <= 0;
		}
		return left;
	};

	const parseAdd = (): unknown => {
		let left = parseMul();
		while (peek()?.val === '+' || peek()?.val === '-') {
			const op = eat().val;
			const right = parseMul();
			if (op === '+' && (typeof left === 'string' || typeof right === 'string')) {
				left = `${left ?? ''}${right ?? ''}`;
			} else {
				left = op === '+' ? Number(left ?? 0) + Number(right ?? 0) : Number(left ?? 0) - Number(right ?? 0);
			}
		}
		return left;
	};

	const parseMul = (): unknown => {
		let left = parseUnary();
		while (peek()?.val === '*' || peek()?.val === '/') {
			const op = eat().val;
			const right = parseUnary();
			left = op === '*' ? Number(left ?? 0) * Number(right ?? 0) : Number(right) ? Number(left ?? 0) / Number(right) : 0;
		}
		return left;
	};

	const parseUnary = (): unknown => {
		if (peek()?.val === '!') {
			eat();
			return !Boolean(parseUnary());
		}
		if (peek()?.val === '-') {
			eat();
			return -Number(parseUnary() ?? 0);
		}
		return parsePostfix();
	};

	const parseArgs = (): unknown[] => {
		const args: unknown[] = [];
		if (peek()?.val === '(') {
			eat();
			while (peek() && peek()?.val !== ')') {
				args.push(parseOr());
				if (peek()?.val === ',') eat();
			}
			if (peek()?.val === ')') eat();
		}
		return args;
	};

	const parsePostfix = (): unknown => {
		let val = parsePrimary();
		while (peek()?.val === '.') {
			eat();
			const prop = eat()?.val || '';
			if (peek()?.val === '(') {
				const args = parseArgs();
				val = callMethod(val, prop, args, entry);
			} else if (val === '__FILE__') {
				val = resolveProp(entry, `file.${prop}`, base, seen);
			} else if (val === '__NOTE__') {
				val = resolveProp(entry, `note.${prop}`, base, seen);
			} else if (val === '__FORMULA__') {
				val = resolveProp(entry, `formula.${prop}`, base, seen);
			} else if (prop === 'length') {
				val = Array.isArray(val) || typeof val === 'string' ? val.length : 0;
			} else if (val && typeof val === 'object') {
				val = (val as Record<string, unknown>)[prop];
			} else {
				val = undefined;
			}
		}
		return val;
	};

	const parsePrimary = (): unknown => {
		const t = peek();
		if (!t) return undefined;
		if (t.val === '(') {
			eat();
			const inner = parseOr();
			if (peek()?.val === ')') eat();
			return inner;
		}
		if (t.val === '[') {
			eat();
			const arr: unknown[] = [];
			while (peek() && peek()?.val !== ']') {
				arr.push(parseOr());
				if (peek()?.val === ',') eat();
			}
			if (peek()?.val === ']') eat();
			return arr;
		}
		eat();
		if (t.kind === 'str') return t.val;
		if (t.kind === 'num') return Number(t.val);
		if (t.val === 'true') return true;
		if (t.val === 'false') return false;
		if (t.val === 'null') return null;
		if (t.val === 'file') return '__FILE__';
		if (t.val === 'note') return '__NOTE__';
		if (t.val === 'formula') return '__FORMULA__';
		if (peek()?.val === '(') {
			const args = parseArgs();
			if (t.val === 'if') return args[0] ? args[1] : args[2];
			if (t.val === 'today') return new Date().toISOString().slice(0, 10);
			if (t.val === 'now') return new Date().toISOString();
			if (t.val === 'date') return String(args[0] ?? '');
			if (t.val === 'number') return Number(args[0] ?? 0);
			if (t.val === 'list') return asArray(args[0]);
			return undefined;
		}
		return resolveProp(entry, t.val, base, seen);
	};

	return parseOr();
}

function matchesFilter(filter: unknown, entry: WikiEntry, base: ObsidianBase): boolean {
	if (!filter) return true;
	if (typeof filter === 'string') return Boolean(evalExpr(filter, entry, base));
	if (Array.isArray(filter)) return filter.every((f) => matchesFilter(f, entry, base));
	if (typeof filter === 'object') {
		const obj = filter as Record<string, unknown>;
		if ('and' in obj) return asArray(obj.and).every((f) => matchesFilter(f, entry, base));
		if ('or' in obj) return asArray(obj.or).some((f) => matchesFilter(f, entry, base));
		if ('not' in obj) return !asArray(obj.not).some((f) => matchesFilter(f, entry, base));
	}
	return true;
}

export function propertyLabel(key: string, base: ObsidianBase): string {
	const custom = base.properties[key]?.displayName ?? base.properties[key.replace(/^note\./, '')]?.displayName;
	if (custom) return custom;
	const clean = key.replace(/^(?:file|note|formula)\./, '');
	if (key === 'file.mtime') return 'Modified';
	if (key === 'file.ctime') return 'Created';
	if (key === 'file.ext') return 'Type';
	return clean.replace(/[_-]+/g, ' ').replace(/^\w/, (c) => c.toUpperCase());
}

export function formatBaseValue(val: unknown): string {
	if (val === undefined || val === null) return '';
	if (typeof val === 'boolean') return val ? 'Yes' : 'No';
	if (Array.isArray(val)) return val.map(formatBaseValue).filter(Boolean).join(', ');
	if (typeof val === 'string') {
		// Shorten RFC3339 timestamps cleanly
		if (/^\d{4}-\d{2}-\d{2}T/.test(val)) return val.slice(0, 10);
		return val.replace(/^\[\[([^\]|]+)(?:\|([^\]]+))?\]\]$/, (_, t, a) => a || t);
	}
	return String(val);
}

export function evaluateBaseView(
	base: ObsidianBase,
	view: ObsidianBaseView,
	entries: WikiEntry[],
	layoutOverride?: BaseLayout
): EvaluatedBaseView {
	const layout = layoutOverride ?? view.type;
	const files = entries.filter(
		(e) => !e.is_dir && matchesFilter(base.filters, e, base) && matchesFilter(view.filters, e, base)
	);

	// Discover columns: explicit order or smart default from frontmatter keys
	let colKeys = view.order && view.order.length > 0 ? [...view.order] : [];
	if (colKeys.length === 0) {
		const counts = new Map<string, number>();
		for (const f of files) {
			for (const k of Object.keys(f.properties ?? {})) {
				counts.set(k, (counts.get(k) ?? 0) + 1);
			}
		}
		const topProps = Array.from(counts.entries())
			.sort((a, b) => b[1] - a[1] || a[0].localeCompare(b[0]))
			.slice(0, 4)
			.map(([k]) => k);
		colKeys = ['file.name', ...topProps];
	}

	const columns = colKeys.map((key) => ({ key, label: propertyLabel(key, base) }));

	// Sort files
	const sortRules = view.sort && view.sort.length > 0 ? view.sort : [{ property: 'file.name', direction: 'ASC' as const }];
	const sorted = [...files].sort((a, b) => {
		for (const rule of sortRules) {
			const cmp = compareValues(resolveProp(a, rule.property, base), resolveProp(b, rule.property, base));
			if (cmp !== 0) return rule.direction === 'DESC' ? -cmp : cmp;
		}
		return a.path.localeCompare(b.path);
	});

	const limited = view.limit ? sorted.slice(0, view.limit) : sorted;

	// Choose grouping key when groupBy is set or layout is kanban
	let groupRule = view.groupBy;
	if (!groupRule && layout === 'kanban') {
		const preferred = ['status', 'stage', 'column', 'state', 'priority', 'category'];
		const nonFileCols = colKeys.filter((k) => !k.startsWith('file.'));
		const candidate =
			nonFileCols.find((k) => preferred.includes(k.replace(/^note\./, '').toLowerCase())) ??
			nonFileCols[0] ??
			'file.folder';
		groupRule = { property: candidate, direction: 'ASC' };
	}

	const rows: BaseRow[] = limited.map((entry) => {
		const values: Record<string, unknown> = {};
		for (const c of columns) values[c.key] = resolveProp(entry, c.key, base);
		if (groupRule && !(groupRule.property in values)) {
			values[groupRule.property] = resolveProp(entry, groupRule.property, base);
		}
		let image: string | undefined;
		if (view.image) {
			const rawImg = resolveProp(entry, view.image, base);
			if (typeof rawImg === 'string' && rawImg.trim()) {
				image = rawImg.trim().replace(/^!?\[\[([^\]|]+)(?:\|[^\]]+)?\]\]$/, '$1');
			}
		}
		return { entry, values, image };
	});

	if (!groupRule) {
		return { columns, rows, groups: [] };
	}

	const bucketMap = new Map<string, BaseRow[]>();
	for (const row of rows) {
		const rawVal = row.values[groupRule.property];
		const keys = Array.isArray(rawVal)
			? rawVal.map(formatBaseValue).filter(Boolean)
			: [formatBaseValue(rawVal)];
		const labels = keys.length > 0 && keys[0] !== '' ? keys : ['Other'];
		for (const label of labels) {
			const list = bucketMap.get(label) ?? [];
			list.push(row);
			bucketMap.set(label, list);
		}
	}

	const groups: BaseGroup[] = Array.from(bucketMap.entries())
		.sort((a, b) => {
			if (a[0] === 'Other') return 1;
			if (b[0] === 'Other') return -1;
			const c = a[0].localeCompare(b[0], undefined, { sensitivity: 'base', numeric: true });
			return groupRule!.direction === 'DESC' ? -c : c;
		})
		.map(([key, bucketRows]) => ({ key, rows: bucketRows }));

	return { columns, rows, groups, groupKey: groupRule.property };
}
