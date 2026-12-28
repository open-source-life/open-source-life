import type { RecordPresentation, PresentationKind } from '../registry/presentation';

const KIND_GLYPHS: Record<PresentationKind, string> = {
	text: '<svg viewBox="0 0 16 16" width="12" height="12" fill="none" stroke="currentColor" stroke-width="1.5"><rect x="3" y="2" width="10" height="12" rx="1.5"/><path d="M5.5 6h5M5.5 9h5M5.5 12h3"/></svg>',
	message: '<svg viewBox="0 0 16 16" width="12" height="12" fill="none" stroke="currentColor" stroke-width="1.5"><path d="M2.5 3.5h11v7.5h-6l-3 2.5V11h-2z"/></svg>',
	task: '<svg viewBox="0 0 16 16" width="12" height="12" fill="none" stroke="currentColor" stroke-width="1.5"><circle cx="8" cy="8" r="5.5"/></svg>',
	event: '<svg viewBox="0 0 16 16" width="12" height="12" fill="none" stroke="currentColor" stroke-width="1.5"><rect x="2.5" y="3.5" width="11" height="10" rx="1.5"/><path d="M5.5 2v3M10.5 2v3M2.5 7h11"/></svg>',
	transaction: '<svg viewBox="0 0 16 16" width="12" height="12" fill="none" stroke="currentColor" stroke-width="1.5"><rect x="2" y="3.5" width="12" height="9" rx="1.5"/><path d="M2 6.5h12"/></svg>',
	location: '<svg viewBox="0 0 16 16" width="12" height="12" fill="none" stroke="currentColor" stroke-width="1.5"><path d="M8 14s4.5-4.2 4.5-7.5a4.5 4.5 0 1 0-9 0C3.5 9.8 8 14 8 14z"/><circle cx="8" cy="6.5" r="1.5"/></svg>',
	music: '<svg viewBox="0 0 16 16" width="12" height="12" fill="none" stroke="currentColor" stroke-width="1.5"><path d="M6.5 12V4l6-1.5v8"/><circle cx="5" cy="12" r="1.5"/><circle cx="11" cy="10.5" r="1.5"/></svg>',
	activity: '<svg viewBox="0 0 16 16" width="12" height="12" fill="none" stroke="currentColor" stroke-width="1.5"><path d="M2 8h2.5l2-4.5 3 9 2-4.5H14"/></svg>',
	measurement: '<svg viewBox="0 0 16 16" width="12" height="12" fill="none" stroke="currentColor" stroke-width="1.5"><path d="M2 11l3-3 3 2 5-6"/></svg>',
	purchase: '<svg viewBox="0 0 16 16" width="12" height="12" fill="none" stroke="currentColor" stroke-width="1.5"><path d="M3 6h10l-1 7.5H4zM5.5 6l2.5-3.5L10.5 6"/></svg>',
	web: '<svg viewBox="0 0 16 16" width="12" height="12" fill="none" stroke="currentColor" stroke-width="1.5"><circle cx="8" cy="8" r="5.5"/><path d="M2.5 8h11M8 2.5c1.8 1.8 1.8 9.2 0 11M8 2.5c-1.8 1.8-1.8 9.2 0 11"/></svg>',
	code: '<svg viewBox="0 0 16 16" width="12" height="12" fill="none" stroke="currentColor" stroke-width="1.5"><circle cx="8" cy="8" r="2.2"/><path d="M2 8h3.8M10.2 8H14"/></svg>',
	person: '<svg viewBox="0 0 16 16" width="12" height="12" fill="none" stroke="currentColor" stroke-width="1.5"><circle cx="8" cy="5.5" r="2.5"/><path d="M3.5 13.5c.8-2.5 2.5-3.5 4.5-3.5s3.7 1 4.5 3.5"/></svg>',
	file: '<svg viewBox="0 0 16 16" width="12" height="12" fill="none" stroke="currentColor" stroke-width="1.5"><path d="M4 2h5.5L12.5 5v9H4z"/></svg>'
};

const TASK_DONE_GLYPH =
	'<svg viewBox="0 0 16 16" width="12" height="12" fill="none" stroke="currentColor" stroke-width="1.6"><circle cx="8" cy="8" r="5.5"/><path d="M5.5 8.2l1.8 1.8 3.2-3.6"/></svg>';

export function glyphForPresentation(p: RecordPresentation): string {
	if (p.kind === 'task' && p.status === 'completed') return TASK_DONE_GLYPH;
	return KIND_GLYPHS[p.kind] || KIND_GLYPHS.text;
}

/**
 * Renders the leading visual badge for a record (album cover, circular avatar/initials,
 * favicon, product image, or subtle semantic glyph). Transactions omit the leading visual
 * so amounts lead cleanly with tabular numerals.
 */
export function buildRecordArtwork(p: RecordPresentation, showIcon = true): HTMLElement | null {
	if (p.kind === 'transaction') return null;

	const preview = p.preview;
	const hasVisual = Boolean(
		preview?.artwork ||
			preview?.favicon ||
			preview?.initials ||
			preview?.profiles?.length ||
			p.kind === 'music' ||
			p.kind === 'web' ||
			p.kind === 'person' ||
			p.kind === 'message' ||
			p.kind === 'purchase'
	);

	if (!hasVisual) {
		if (!showIcon) return null;
		const icon = document.createElement('span');
		icon.className = 'osl-tl-type-icon';
		icon.setAttribute('aria-hidden', 'true');
		icon.innerHTML = glyphForPresentation(p);
		return icon;
	}

	const art = document.createElement('span');
	art.className = 'osl-tl-art';
	art.setAttribute('aria-hidden', 'true');
	art.classList.toggle('is-favicon', p.kind === 'web' && !preview?.artwork);
	art.classList.toggle('is-avatar', p.kind === 'person' || p.kind === 'message');

	const addFallback = (host: HTMLElement, initials?: string) => {
		if (initials) {
			const span = document.createElement('span');
			span.className = 'osl-tl-initials';
			span.textContent = initials;
			host.append(span);
		} else {
			host.innerHTML = glyphForPresentation(p);
		}
	};

	const addImg = (src: string, host: HTMLElement) => {
		const img = document.createElement('img');
		img.src = src;
		img.alt = '';
		img.loading = 'lazy';
		img.decoding = 'async';
		img.referrerPolicy = 'no-referrer';
		img.addEventListener('error', () => img.remove());
		host.append(img);
	};

	const profiles = preview?.profiles;
	if (profiles && profiles.length > 0) {
		art.classList.toggle('has-profiles', profiles.length > 1);
		for (const profile of profiles.slice(0, 3)) {
			const host = profiles.length > 1 ? document.createElement('span') : art;
			if (profiles.length > 1) {
				host.className = 'osl-tl-profile';
				art.append(host);
			}
			addFallback(host, profile.initials);
			if (profile.artwork) addImg(profile.artwork, host);
		}
		return art;
	}

	addFallback(art, preview?.initials);
	const imgSrc = preview?.artwork || preview?.favicon;
	if (imgSrc) addImg(imgSrc, art);

	return art;
}

function setRecordState(btn: HTMLElement, p: RecordPresentation) {
	btn.dataset.kind = p.kind;
	if (p.flow) btn.dataset.flow = p.flow;
	else delete btn.dataset.flow;
	if (p.status) btn.dataset.status = p.status;
	else delete btn.dataset.status;

	const isCancelled = p.status === 'cancelled';
	btn.classList.toggle('is-cancelled', isCancelled);
	btn.classList.toggle('is-planned', p.status === 'planned' || p.primary.startsWith('Planned · ') || p.secondary?.startsWith('Planned') === true);
}

/** Rich source cards retain artwork and secondary text; metadata stays in details. */
export function populateRecordCard(
	btn: HTMLElement,
	p: RecordPresentation,
	view: 'columns' | 'feed' | 'mark' | 'sliver' = 'columns'
) {
	setRecordState(btn, p);
	if (view === 'sliver') {
		// Short proportional time bars omit inner content so text/icons never clip.
		return;
	}
	if (view === 'mark') {
		// Narrow lanes need only a glyph. The button holds the full accessible name.
		const mark = document.createElement('span');
		mark.className = 'osl-tl-card-mark';
		mark.setAttribute('aria-hidden', 'true');
		mark.innerHTML = glyphForPresentation(p);
		btn.append(mark);
		return;
	}

	const row = document.createElement('div');
	row.className = 'osl-tl-card-row';

	const visual = buildRecordArtwork(p, view === 'columns');
	if (visual) row.append(visual);

	const textCol = document.createElement('div');
	textCol.className = 'osl-tl-card-text';

	const titleSpan = document.createElement('span');
	titleSpan.className = 'osl-tl-card-title';
	titleSpan.textContent = p.primary;
	textCol.append(titleSpan);

	if (p.secondary) {
		const subSpan = document.createElement('span');
		subSpan.className = 'osl-tl-card-sub';
		subSpan.textContent = p.secondary;
		textCol.append(subSpan);
	}

	row.append(textCol);
	btn.append(row);
}
