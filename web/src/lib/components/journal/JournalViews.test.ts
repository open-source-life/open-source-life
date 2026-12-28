// @vitest-environment happy-dom
import { parseJournal, previewFixture } from '$lib/journal/fixture';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { flushSync, mount, unmount } from 'svelte';
import { FIXTURE_BOOTSTRAP, FIXTURE_STREAMS } from '$lib/api/fixtures';
import { type JournalData, type WeekRecordsFile } from '$lib/journal/model';
import { journalStore } from '$lib/journal/store.svelte';
import { appStore } from '$lib/state/store.svelte';
import JournalHomeView from './JournalHomeView.svelte';
import JournalWeekView from './JournalWeekView.svelte';
import PublicSiteShell from './PublicSiteShell.svelte';
import ResearchView from '../ResearchView.svelte';

const DATA: JournalData = {
	site: 'https://open-source-life.com/',
	repository: 'https://github.com/open-source-life/open-source-life',
	author: 'Open Source Life',
	email: 'hello@open-source-life.com',
	days: ['Mon', 'Tue', 'Wed', 'Thu', 'Fri', 'Sat', 'Sun'],
	updatedAt: '2026-12-14T17:01:22.567Z',
	timeZone: 'Europe/Moscow',
	measures: {
		study: { name: 'Net study time', unit: 's', summary: 'sum' },
		interruptions: { name: 'Task switches', unit: '', summary: 'sum' }
	},
	weeks: {
		'2026-w51': {
			observations: 'assets/records/2026-w51.json',
			title: 'Deferred Optimization',
			hypothesis: 'Wait until evening to evaluate study ideas.',
			background: 'Background paragraph one.\n\nBackground paragraph two.',
			method: 'Write one sentence within 15 seconds.',
			measurement: 'Track study time in Toggl.',
			reviewPlan: 'Review on Saturday.',
			limitations: 'Single week self-study.',
			metrics: [
				{
					key: 'study',
					dailyTarget: [21600, 21600, 21600, 21600, 21600, 21600, 0],
					values: [21827, null, null, null, null, null, null],
					baseline: [[13719, 17359, 17794, 13129, 16458, 0, null]]
				},
				{
					key: 'interruptions',
					values: [0, null, null, null, null, null, null]
				}
			]
		},
		'2026-w49': {
			title: 'Morning Single-Tasking',
			hypothesis: 'Starting with one task reduces context switches.',
			method: 'Keep one tab open until noon.',
			discussion: 'Worked well on 5 of 6 days.',
			metrics: [
				{
					key: 'study',
					dailyTarget: 18000,
					values: [19000, 20000, 18500, 18100, 19500, 10000, null]
				}
			]
		}
	}
};

const RECORDS: WeekRecordsFile = {
	week: '2026-w51',
	sources: [
		{
			name: 'Toggl',
			metric: 'study',
			records: [{ day: 1, time: '07:41', title: 'Study', durationSeconds: 5815 }]
		},
		{
			name: 'Obsidian review',
			metric: 'interruptions',
			records: [{ day: 1, time: '19:25', title: 'No ideas', text: 'Clean day.', inferred: 0 }]
		},
		{
			name: 'Notes · Obsidian',
			summary: 'count',
			records: [{ day: 1, time: '08:18', title: 'Boredom', text: 'Became bored.' }]
		}
	]
};

let component: ReturnType<typeof mount> | undefined;

beforeEach(() => {
	vi.spyOn(appStore.api, 'previewJournal').mockImplementation(async body => ({ metrics: previewFixture(body) }));
	vi.spyOn(appStore.api, 'getWeekHistory').mockResolvedValue({ weekId: '', itemId: '', edits: [] });
	appStore.bootstrap = { ...FIXTURE_BOOTSTRAP, owner: false };
	journalStore.recordsByWeek = { '2026-w51': RECORDS };
	if (!HTMLDialogElement.prototype.showModal) {
		HTMLDialogElement.prototype.showModal = function () {
			this.setAttribute('open', '');
		};
		HTMLDialogElement.prototype.close = function () {
			this.removeAttribute('open');
		};
	}
});

afterEach(async () => {
	if (component) await unmount(component);
	component = undefined;
	vi.restoreAllMocks();
	document.body.replaceChildren();
});

describe('Open Source Life Journal Views', () => {
	it('renders homepage hero, metric cards, Open Source Life pyramid, and searchable/filterable archive for visitors', () => {
		const parsed = parseJournal(DATA, new Date('2026-12-14T17:00:00Z'));
		const onSelectWeek = vi.fn();
		component = mount(JournalHomeView, { target: document.body, props: { journal: parsed, onSelectWeek } });
		flushSync();

		expect(document.querySelector('h1')?.textContent).toBe('Deferred Optimization');
		expect(document.querySelector('textarea')).toBeNull();
		expect(document.querySelectorAll('.metric-card')).toHaveLength(2);
		expect(document.querySelector('.result')?.textContent).toBe('1/6');
		expect(document.querySelector('#concept')?.textContent).toContain('Open Source Life');
		expect(document.querySelector('#concept')?.textContent).toContain('Treat routines like open-source code');
		const conceptCard = document.querySelector<HTMLAnchorElement>('#concept a.concept-card');
		expect(conceptCard?.getAttribute('href')).toBe('https://open-source-life.com/');
		expect(document.querySelector('.pyramid')).toBeTruthy();

		// Filter chips filter between Active and Reviewed hypotheses
		expect(document.querySelectorAll('.archive-row')).toHaveLength(2);
		const reviewedBtn = [...document.querySelectorAll<HTMLButtonElement>('.filter-chip')].find((b) =>
			b.textContent?.includes('Reviewed')
		)!;
		reviewedBtn.click();
		flushSync();
		expect(document.querySelectorAll('.archive-row')).toHaveLength(1);
		expect(document.querySelector('.archive-link')?.textContent?.trim()).toBe('Morning Single-Tasking');

		const allBtn = [...document.querySelectorAll<HTMLButtonElement>('.filter-chip')].find(
			(b) => b.textContent?.trim() === 'All'
		)!;
		allBtn.click();
		flushSync();

		const search = document.querySelector<HTMLInputElement>('#history input[type="search"]')!;
		search.value = 'https://open-source-life.com/2026-w51/';
		search.dispatchEvent(new Event('input', { bubbles: true }));
		flushSync();
		expect(document.querySelectorAll('.archive-row')).toHaveLength(1);

		document.querySelector<HTMLAnchorElement>('#details-link')!.click();
		expect(onSelectWeek).toHaveBeenCalledWith('2026-w51');
	});

	it('renders full weekly study page with baseline, highlights, hourly timeline, Copy for AI, and dialogs', () => {
		const parsed = parseJournal(DATA, new Date('2026-12-14T17:00:00Z'));
		vi.spyOn(journalStore, 'loadRecords').mockResolvedValue(RECORDS);
		const onSelectWeek = vi.fn();

		component = mount(JournalWeekView, {
			target: document.body,
			props: { journal: parsed, weekId: '2026-w51', onSelectWeek }
		});
		flushSync();

		expect(document.querySelector('h1')?.textContent).toBe('Deferred Optimization');
		expect(document.querySelector('#fork')?.textContent).toContain('Copy for AI');
		expect(document.querySelector('#download')).toBeNull();
		expect(document.querySelector('a[href$="-data.zip"]')).toBeNull();
		expect(document.querySelector('.baseline a')?.getAttribute('href')).toBe('/2026-w50/');
		expect(document.querySelector('#highlights')).toBeTruthy();
		expect(document.querySelector('#all-data')).toBeTruthy();
		expect(document.querySelector('#highlights')?.textContent).not.toContain('Notes · Obsidian');

		// Scientific article (IMRaD) section order: Review plan lives in Methods before Results; Discussion stays post-Results.
		const headings = [...document.querySelectorAll('article#week h2')].map((h) => h.textContent?.trim());
		expect(headings.indexOf('Method')).toBeLessThan(headings.indexOf('Review plan'));
		expect(headings.indexOf('Review plan')).toBeLessThan(headings.indexOf('Results'));
		expect(headings.indexOf('Results')).toBeLessThan(headings.indexOf('Discussion'));
		expect(document.querySelector('#discussion-heading')?.textContent?.trim()).toBe('Discussion');
		expect(document.querySelector('#discussion')?.textContent?.trim()).toBe('Review pending.');
		expect(document.body.textContent).not.toContain('Original review plan');

		// Clicking a highlighted cell opens the observation dialog.
		document.querySelector<HTMLButtonElement>('#highlights td button')!.click();
		flushSync();
		expect(document.querySelector('dialog[open]')?.textContent).toContain('Study');

		// Clicking baseline row navigates to the baseline week.
		document.querySelector<HTMLAnchorElement>('.baseline a')!.click();
		expect(onSelectWeek).toHaveBeenCalledWith('2026-w50');
	});

	it('supports WYSIWYG inline editing on JournalWeekView with Save/Discard only when edited (no modal)', async () => {
		appStore.bootstrap = { ...FIXTURE_BOOTSTRAP, owner: true };
		const parsed = parseJournal(DATA, new Date('2026-12-14T17:00:00Z'));
		vi.spyOn(journalStore, 'loadRecords').mockResolvedValue(RECORDS);
		vi.spyOn(appStore.api, 'getCollectionItems').mockResolvedValue({
			items: [
				{
					id: 'week-2026-w51',
					stream_id: 'hypotheses',
					revision: 'rev-1',
					deleted: false,
					fields: { week_id: '2026-w51', status: 'Testing' }
				} as never
			],
			next_cursor: ''
		});
		const submitOp = vi.spyOn(appStore, 'submitOperation').mockResolvedValue({ status: 'applied' } as never);
		vi.spyOn(journalStore, 'load').mockResolvedValue(parsed);
		vi.spyOn(appStore, 'notify').mockImplementation(() => {});

		component = mount(JournalWeekView, {
			target: document.body,
			props: { journal: parsed, weekId: '2026-w51', onSelectWeek: vi.fn(), onNewWeek: vi.fn() }
		});
		flushSync();

		// Never renders a modal editor, Duplicate action, or Sync week button, and Save/Discard bar is hidden before any edit
		expect(document.body.textContent).not.toContain('Sync week');
		expect(document.querySelector('button[title="Duplicate to a new week"]')).toBeNull();
		expect(document.querySelector('.week-editor-dialog')).toBeNull();
		expect(document.querySelector('.save-bar-pill')).toBeNull();

		const titleInput = document.querySelector<HTMLTextAreaElement>('textarea[aria-label="Hypothesis title"]')!;
		expect(titleInput.value).toBe('Deferred Optimization');

		// Editing title immediately shows Save / Discard bar
		titleInput.value = 'Deferred Optimization v2';
		titleInput.dispatchEvent(new Event('input', { bubbles: true }));
		flushSync();
		expect(document.querySelector('.save-bar-pill')).not.toBeNull();
		expect(document.querySelector('.bar-btn.save')?.textContent?.trim()).toBe('Save');
		expect(document.querySelector('.bar-btn.discard')?.textContent?.trim()).toBe('Discard');

		// Clicking Discard restores original value and hides the bar
		document.querySelector<HTMLButtonElement>('.bar-btn.discard')!.click();
		flushSync();
		expect(titleInput.value).toBe('Deferred Optimization');
		expect(document.querySelector('.save-bar-pill')).toBeNull();

		// Edit title + live metric reading -> updates MetricCard live and saves via item.update
		titleInput.value = 'Deferred Optimization Final';
		titleInput.dispatchEvent(new Event('input', { bubbles: true }));
		document.querySelector<HTMLButtonElement>('button[aria-expanded="false"]')!.click();
		flushSync();

		const tueInput = document.querySelector<HTMLInputElement>('input[aria-label="Net study time Tue"]')!;
		tueInput.value = '22000';
		tueInput.dispatchEvent(new Event('input', { bubbles: true }));
		flushSync();
		await vi.waitFor(() => expect(document.querySelector('.result')?.textContent).toBe('2/6'));

		document.querySelector<HTMLButtonElement>('.bar-btn.save')!.click();
		await vi.waitFor(() => expect(submitOp).toHaveBeenCalled());

		expect(submitOp).toHaveBeenCalledWith(
			expect.objectContaining({
				kind: 'item.update',
				item_id: 'week-2026-w51',
				base_revision: 'rev-1',
				payload: expect.objectContaining({
					fields: expect.objectContaining({
						title: 'Deferred Optimization Final'
					})
				})
			})
		);
	});

	it('creates a new week hypothesis in WYSIWYG mode without a modal', async () => {
		appStore.bootstrap = { ...FIXTURE_BOOTSTRAP, owner: true };
		const parsed = parseJournal(DATA, new Date('2026-12-14T17:00:00Z'));
		const onSelectWeek = vi.fn();
		const onCancelDraft = vi.fn();

		vi.spyOn(appStore.api, 'getCollectionItems').mockResolvedValue({ items: [], next_cursor: '' });
		const submitOp = vi.spyOn(appStore, 'submitOperation').mockResolvedValue({ status: 'applied' } as never);
		vi.spyOn(journalStore, 'load').mockResolvedValue(parsed);
		vi.spyOn(appStore, 'notify').mockImplementation(() => {});

		component = mount(JournalWeekView, {
			target: document.body,
			props: {
				journal: parsed,
				weekId: '2026-w52',
				isNewDraft: true,
				onSelectWeek,
				onCancelDraft
			}
		});
		flushSync();

		const weekInput = document.querySelector<HTMLInputElement>('input[aria-label="ISO week ID"]')!;
		expect(weekInput.value).toBe('2026-w52');
		document.querySelector<HTMLButtonElement>('button[aria-label="Next week"]')!.click();
		flushSync();
		expect(weekInput.value).toBe('2026-w53');
		document.querySelector<HTMLButtonElement>('button[aria-label="Previous week"]')!.click();
		flushSync();
		expect(weekInput.value).toBe('2026-w52');

		// All sections are directly visible as empty inputs (never collapsed behind chips)
		expect(document.querySelector('.section-chips')).toBeNull();
		expect(document.querySelector('textarea[aria-label="Background"]')).not.toBeNull();
		expect(document.querySelector('textarea[aria-label="Measures"]')).not.toBeNull();
		expect(document.querySelector('textarea[aria-label="Review plan"]')).not.toBeNull();
		expect(document.querySelector('textarea[aria-label="Limitations"]')).not.toBeNull();

		const titleInput = document.querySelector<HTMLTextAreaElement>('textarea[aria-label="Hypothesis title"]')!;
		titleInput.value = 'Deep Focus Mornings';
		titleInput.dispatchEvent(new Event('input', { bubbles: true }));

		const predInput = document.querySelector<HTMLTextAreaElement>('textarea[aria-label="Prediction"]')!;
		predInput.value = 'Morning blocks increase deep work.';
		predInput.dispatchEvent(new Event('input', { bubbles: true }));

		const methodInput = document.querySelector<HTMLTextAreaElement>('textarea[aria-label="Method"]')!;
		methodInput.value = 'No messages before noon.';
		methodInput.dispatchEvent(new Event('input', { bubbles: true }));
		flushSync();

		document.querySelector<HTMLButtonElement>('.bar-btn.save')!.click();
		await vi.waitFor(() => expect(onSelectWeek).toHaveBeenCalledWith('2026-w52'));

		expect(submitOp).toHaveBeenCalledWith(
			expect.objectContaining({
				kind: 'item.create',
				item_id: 'week-2026-w52'
			})
		);
	});

	it('supports WYSIWYG hero editing and inline two-tap delete in JournalHomeView', async () => {
		appStore.bootstrap = { ...FIXTURE_BOOTSTRAP, owner: true };
		const parsed = parseJournal(DATA, new Date('2026-12-14T17:00:00Z'));
		const onNewWeek = vi.fn();

		vi.spyOn(appStore.api, 'getCollectionItems').mockResolvedValue({
			items: [
				{
					id: 'week-2026-w49',
					stream_id: 'hypotheses',
					revision: 'rev-49',
					deleted: false,
					fields: { week_id: '2026-w49', status: 'Inference' }
				} as never
			],
			next_cursor: ''
		});
		const submitOp = vi.spyOn(appStore, 'submitOperation').mockResolvedValue({ status: 'applied' } as never);
		vi.spyOn(journalStore, 'load').mockResolvedValue(parsed);
		vi.spyOn(appStore, 'notify').mockImplementation(() => {});

		component = mount(JournalHomeView, {
			target: document.body,
			props: { journal: parsed, onSelectWeek: vi.fn(), onNewWeek }
		});
		flushSync();

		// Hero Save/Discard hidden initially
		expect(document.querySelector('.save-bar-pill')).toBeNull();
		const heroTitle = document.querySelector<HTMLTextAreaElement>('textarea[aria-label="Hypothesis title"]')!;
		heroTitle.value = 'Edited on Home';
		heroTitle.dispatchEvent(new Event('input', { bubbles: true }));
		flushSync();
		expect(document.querySelector('.save-bar-pill')).not.toBeNull();

		// Discard hides it
		document.querySelector<HTMLButtonElement>('.bar-btn.discard')!.click();
		flushSync();
		expect(heroTitle.value).toBe('Deferred Optimization');
		expect(document.querySelector('.save-bar-pill')).toBeNull();

		// No duplicate hypothesis action in archive rows
		expect(document.querySelector('button[aria-label^="Duplicate hypothesis"]')).toBeNull();

		// Two-tap inline delete submits item.delete
		document.querySelector<HTMLButtonElement>('button[aria-label="Delete hypothesis 2026-w49"]')!.click();
		flushSync();
		const confirmBtn = document.querySelector<HTMLButtonElement>('.row-confirm-btn.danger')!;
		expect(confirmBtn.textContent?.trim()).toBe('Delete?');
		confirmBtn.click();
		await vi.waitFor(() =>
			expect(submitOp).toHaveBeenCalledWith(
				expect.objectContaining({
					kind: 'item.delete',
					item_id: 'week-2026-w49',
					base_revision: 'rev-49'
				})
			)
		);
	});

	it('renders baseline-only week page cleanly with owner CTA to create hypothesis', () => {
		appStore.bootstrap = { ...FIXTURE_BOOTSTRAP, owner: true };
		const onNewWeek = vi.fn();
		const parsed = parseJournal(DATA, new Date('2026-12-14T17:00:00Z'));
		component = mount(JournalWeekView, {
			target: document.body,
			props: { journal: parsed, weekId: '2026-w50', onSelectWeek: vi.fn(), onNewWeek }
		});
		flushSync();

		expect(document.querySelector('h1')?.textContent).toBe('Baseline');
		expect(document.body.textContent).toContain('No hypothesis this week.');
		expect(document.querySelectorAll('.metric-card')).toHaveLength(1);

		const addBtn = [...document.querySelectorAll<HTMLButtonElement>('button')].find((b) =>
			b.textContent?.includes('Add hypothesis for 2026-w50')
		)!;
		addBtn.click();
		expect(onNewWeek).toHaveBeenCalledWith('2026-w50', expect.any(Object));
	});

	it('renders empty state cleanly when no hypotheses exist yet', () => {
		appStore.bootstrap = { ...FIXTURE_BOOTSTRAP, owner: true };
		const onNewWeek = vi.fn();
		const emptyParsed = parseJournal({ ...DATA, weeks: {} }, new Date('2026-12-14T17:00:00Z'));
		component = mount(JournalHomeView, {
			target: document.body,
			props: { journal: emptyParsed, onSelectWeek: vi.fn(), onNewWeek }
		});
		flushSync();

		expect(document.querySelector('h1')?.textContent).toBe('Start your first weekly hypothesis');
		const createBtn = [...document.querySelectorAll<HTMLButtonElement>('button')].find((b) =>
			b.textContent?.includes('New hypothesis')
		)!;
		createBtn.click();
		expect(onNewWeek).toHaveBeenCalled();
	});

	it('renders email and owner sign-in in public visitor footer, and hides owner footer when email is unset', async () => {
		const withEmail = parseJournal({ ...DATA, email: 'user@example.com' }, new Date('2026-12-14T17:00:00Z'));
		component = mount(JournalWeekView, {
			target: document.body,
			props: { journal: withEmail, weekId: '2026-w51', onSelectWeek: vi.fn() }
		});
		flushSync();

		const footer = document.querySelector('#footer');
		expect(footer).not.toBeNull();
		const links = footer!.querySelectorAll<HTMLAnchorElement>('a');
		expect(links).toHaveLength(1);
		expect(links[0].getAttribute('href')).toBe('mailto:user@example.com');
		expect(links[0].textContent).toContain('user@example.com');
		expect(footer!.textContent).toContain('Owner sign in');
		expect(footer!.textContent).not.toContain('Back to top');
		expect(footer!.textContent).not.toContain('Suggest an edit');
		expect(footer!.textContent).not.toContain('GitHub');

		await unmount(component);
		component = undefined;
		document.body.replaceChildren();

		const withoutEmail = parseJournal({ ...DATA, email: '' }, new Date('2026-12-14T17:00:00Z'));
		appStore.bootstrap = { ...FIXTURE_BOOTSTRAP, owner: true };
		component = mount(JournalWeekView, {
			target: document.body,
			props: { journal: withoutEmail, weekId: '2026-w51', onSelectWeek: vi.fn() }
		});
		flushSync();

		expect(document.querySelector('#footer')).toBeNull();
	});

	it('renders PublicSiteShell with only hypotheses site masthead and owner sign-in dialog', async () => {
		appStore.bootstrap = { ...FIXTURE_BOOTSTRAP, owner: false, public: true };
		const parsed = parseJournal(DATA, new Date('2026-12-14T17:00:00Z'));
		journalStore.parsed = parsed;
		journalStore.activeWeekId = null;
		vi.spyOn(journalStore, 'load').mockResolvedValue(parsed);

		component = mount(PublicSiteShell, { target: document.body });
		flushSync();

		expect(document.querySelector('.public-masthead')).not.toBeNull();
		expect(document.body.textContent).toContain('Open Source Life');
		expect(document.body.textContent).toContain('Deferred Optimization');
		expect(document.querySelector('.toolbar')).toBeNull();
		expect(document.querySelector('.bottom-nav')).toBeNull();
		expect(document.querySelector('.timeline-feed')).toBeNull();

		// Default open-source-life.com on a non-open-source-life.com host links out to https://open-source-life.com/
		const identityLink = document.querySelector<HTMLAnchorElement>('.public-masthead a.identity')!;
		expect(identityLink.textContent?.trim()).toBe('open-source-life.com');
		expect(identityLink.getAttribute('href')).toBe('https://open-source-life.com/');
		expect(identityLink.getAttribute('target')).toBe('_blank');
		expect(identityLink.getAttribute('rel')).toBe('noopener noreferrer');

		// Custom domain shows the custom host and navigates home locally
		journalStore.parsed = parseJournal({ ...DATA, site: 'https://life.example.com/' }, new Date('2026-12-14T17:00:00Z'));
		flushSync();
		expect(identityLink.textContent?.trim()).toBe('life.example.com');
		expect(identityLink.getAttribute('href')).toBe('/');
		expect(identityLink.getAttribute('target')).toBeNull();
		expect(identityLink.getAttribute('rel')).toBeNull();

		const signInBtn = [...document.querySelectorAll<HTMLButtonElement>('button')].find((b) =>
			b.textContent?.includes('Owner sign in')
		)!;
		expect(signInBtn).toBeDefined();
		signInBtn.click();
		flushSync();
		const dialog = document.querySelector('[role="dialog"]');
		expect(dialog).not.toBeNull();
		expect(dialog?.textContent).toContain('Owner sign in');
	});

	it('lets owners select week hypothesis metrics dynamically from available streams and collector metrics', async () => {
		appStore.bootstrap = { ...FIXTURE_BOOTSTRAP, owner: true };
		appStore.streams = [
			...FIXTURE_STREAMS,
			{
				id: 'wearable',
				definition_version: 1,
				label: 'Wearable',
				schema_ref: 'osl/wearable@1',
				origin: 'imported',
				fields: [],
				filters: [],
				capabilities: [],
				behaviors: [],
				display: { renderer: 'generic' },
				metrics: [
					{ key: 'heartrate', label: 'Heart rate', unit: 'bpm', aggregate: 'mean', group: 'pulse' }
				]
			}
		];
		const noPresetData: JournalData = { ...DATA, measures: {}, weeks: {} };
		const parsed = parseJournal(noPresetData, new Date('2026-12-14T17:00:00Z'));
		const onSelectWeek = vi.fn();
		vi.spyOn(appStore.api, 'getCollectionItems').mockResolvedValue({ items: [], next_cursor: '' });
		const submitOp = vi.spyOn(appStore, 'submitOperation').mockResolvedValue({ status: 'applied' } as never);
		vi.spyOn(journalStore, 'load').mockResolvedValue(parsed);
		vi.spyOn(appStore, 'notify').mockImplementation(() => {});

		component = mount(JournalWeekView, {
			target: document.body,
			props: {
				journal: parsed,
				weekId: '2026-w52',
				isNewDraft: true,
				onSelectWeek
			}
		});
		flushSync();

		const resultsGroup = document.querySelector('[role="group"][aria-label="Tracked measures"]')!;
		const chipButtons = [...resultsGroup.querySelectorAll<HTMLButtonElement>('.filter-chip')];
		const labels = chipButtons.map((b) => b.textContent?.trim() ?? '');
		expect(labels.some((l) => l.includes('Heart rate'))).toBe(true);
		expect(labels.some((l) => l.includes('bpm'))).toBe(true);
		expect(labels.some((l) => l.includes('Focus time'))).toBe(false);

		const hrChip = chipButtons.find((b) => b.textContent?.includes('Heart rate'))!;
		hrChip.click();
		flushSync();

		// All sections (Discussion, Review plan, Background, Measures, Limitations) are always visible, and Review plan sits inside Methods before Results.
		expect(document.querySelector('textarea[aria-label="Discussion"]')).not.toBeNull();
		expect(document.querySelector('.section-chips')).toBeNull();
		expect(document.querySelector('details.review-details')).toBeNull();
		const reviewPlanInput = document.querySelector('textarea[aria-label="Review plan"]')!;
		const resultsHeading = document.querySelector('#results')!;
		expect(reviewPlanInput).not.toBeNull();
		expect(reviewPlanInput.compareDocumentPosition(resultsHeading) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy();

		// Select metrics specifically for Highlighted data and All data as well.
		const highlightedGroup = document.querySelector('[role="group"][aria-label="Highlighted data metrics"]')!;
		const hlHrChip = [...highlightedGroup.querySelectorAll<HTMLButtonElement>('.filter-chip')].find((b) =>
			b.textContent?.includes('Heart rate')
		)!;
		hlHrChip.click();
		const allDataGroup = document.querySelector('[role="group"][aria-label="All data metrics"]')!;
		const allHrChip = [...allDataGroup.querySelectorAll<HTMLButtonElement>('.filter-chip')].find((b) =>
			b.textContent?.includes('Heart rate')
		)!;
		allHrChip.click();
		flushSync();

		const titleInput = document.querySelector<HTMLTextAreaElement>('textarea[aria-label="Hypothesis title"]')!;
		titleInput.value = 'Heart rate experiment';
		titleInput.dispatchEvent(new Event('input', { bubbles: true }));
		const hypTextarea = document.querySelector<HTMLTextAreaElement>('textarea[aria-label="Prediction"]')!;
		hypTextarea.value = 'Evening walks lower resting pulse.';
		hypTextarea.dispatchEvent(new Event('input', { bubbles: true }));
		const methodTextarea = document.querySelector<HTMLTextAreaElement>('textarea[aria-label="Method"]')!;
		methodTextarea.value = 'Walk 30 minutes after dinner.';
		methodTextarea.dispatchEvent(new Event('input', { bubbles: true }));
		flushSync();

		document.querySelector<HTMLButtonElement>('.bar-btn.save')!.click();
		await vi.waitFor(() => expect(onSelectWeek).toHaveBeenCalledWith('2026-w52'));

		const createCall = submitOp.mock.calls.find((c) => c[0].kind === 'item.create')?.[0];
		expect(createCall).toBeDefined();
		const fields = (createCall!.payload as {
			fields: { metrics: { key: string }[]; highlighted_metrics?: string[]; all_data_metrics?: string[] };
		}).fields;
		expect(fields.metrics.map((m) => m.key)).toContain('wearable:heartrate');
		expect(fields.metrics.map((m) => m.key)).not.toContain('focus_time');
		expect(fields.highlighted_metrics).toBeDefined();
		expect(fields.all_data_metrics).toBeDefined();
		appStore.streams = [];
	});

	it('lets owners create custom weekly formula metrics, previews them live, and saves rich formula config', async () => {
		appStore.bootstrap = { ...FIXTURE_BOOTSTRAP, owner: true };
		const parsed = parseJournal(DATA, new Date('2026-12-14T17:00:00Z'));
		const onSelectWeek = vi.fn();
		vi.spyOn(appStore.api, 'getCollectionItems').mockResolvedValue({ items: [], next_cursor: '' });
		const evalSpy = vi.spyOn(appStore.api, 'evaluateJournalMetrics').mockResolvedValue({
			results: [
				{ key: 'study', scope: 'daily', value: 21827, values: [21827, null, null, null, null, null, null] },
				{ key: 'interruptions', scope: 'daily', value: 0, values: [0, null, null, null, null, null, null] },
				{ key: 'metric_1', scope: 'weekly', value: 19, referencedSources: ['git'] }
			]
		});
		const submitOp = vi.spyOn(appStore, 'submitOperation').mockResolvedValue({ status: 'applied' } as never);
		vi.spyOn(journalStore, 'load').mockResolvedValue(parsed);
		vi.spyOn(appStore, 'notify').mockImplementation(() => {});

		component = mount(JournalWeekView, {
			target: document.body,
			props: { journal: parsed, weekId: '2026-w52', isNewDraft: true, onSelectWeek }
		});
		flushSync();

		const customBtn = [...document.querySelectorAll<HTMLButtonElement>('.custom-metric-btn')][0]!;
		expect(customBtn).toBeDefined();
		customBtn.click();
		flushSync();

		// Unsaved custom formula metrics immediately appear as selectable chips in Highlighted data and All data.
		const hlChips = [...document.querySelectorAll('[role="group"][aria-label="Highlighted data metrics"] .filter-chip')].map(
			(b) => b.textContent?.trim() ?? ''
		);
		const allChips = [...document.querySelectorAll('[role="group"][aria-label="All data metrics"] .filter-chip')].map(
			(b) => b.textContent?.trim() ?? ''
		);
		expect(hlChips.some((t) => t.includes('Metric 1'))).toBe(true);
		expect(allChips.some((t) => t.includes('Metric 1'))).toBe(true);

		// Switch the new custom metric to Weekly scope and set a formula + weekly target
		const scopeGroup = document.querySelector('[role="group"][aria-label="Metric 1 scope"]')!;
		const weeklyBtn = [...scopeGroup.querySelectorAll<HTMLButtonElement>('button')].find(
			(b) => b.textContent?.trim() === 'Weekly'
		)!;
		weeklyBtn.click();
		flushSync();

		const formulaInput = document.querySelector<HTMLInputElement>('input[aria-label="Metric 1 formula"]')!;
		formulaInput.value = 'count("git")';
		formulaInput.dispatchEvent(new Event('input', { bubbles: true }));
		const targetInput = document.querySelector<HTMLInputElement>('input[aria-label="Metric 1 weekly target"]')!;
		targetInput.value = '15';
		targetInput.dispatchEvent(new Event('input', { bubbles: true }));
		flushSync();

		await vi.waitFor(() => expect(evalSpy).toHaveBeenCalled());
		flushSync();

		// MetricCard for the weekly metric renders as a stat card with value 19 and target 15
		await vi.waitFor(() => expect(document.querySelector('.metric-card.is-stat')?.textContent).toContain('19'));
		const statCard = document.querySelector('.metric-card.is-stat');
		expect(statCard).not.toBeNull();
		expect(statCard?.textContent).toContain('19');
		expect(statCard?.textContent).toContain('Weekly target');
		expect(statCard?.textContent).toContain('15');

		const titleInput = document.querySelector<HTMLTextAreaElement>('textarea[aria-label="Hypothesis title"]')!;
		titleInput.value = 'Weekly Commits Goal';
		titleInput.dispatchEvent(new Event('input', { bubbles: true }));
		const predInput = document.querySelector<HTMLTextAreaElement>('textarea[aria-label="Prediction"]')!;
		predInput.value = 'Daily shipping raises weekly commits.';
		predInput.dispatchEvent(new Event('input', { bubbles: true }));
		const methodInput = document.querySelector<HTMLTextAreaElement>('textarea[aria-label="Method"]')!;
		methodInput.value = 'Ship small PRs daily.';
		methodInput.dispatchEvent(new Event('input', { bubbles: true }));
		flushSync();

		document.querySelector<HTMLButtonElement>('.bar-btn.save')!.click();
		await vi.waitFor(() => expect(onSelectWeek).toHaveBeenCalledWith('2026-w52'));

		const createCall = submitOp.mock.calls.find((c) => c[0].kind === 'item.create')?.[0];
		expect(createCall).toBeDefined();
		const savedMetrics = (
			createCall!.payload as { fields: { metrics: { key: string; scope?: string; formula?: string; target?: number }[] } }
		).fields.metrics;
		const customSaved = savedMetrics.find((m) => m.key === 'metric_1');
		expect(customSaved).toMatchObject({
			key: 'metric_1',
			scope: 'weekly',
			formula: 'count("git")',
			target: 15
		});
	});

	it('uses Material 3 Expressive Select/SegmentedControl, provides Formula Help dialog, and copies agent instructions without third-party brand mentions', async () => {
		appStore.bootstrap = { ...FIXTURE_BOOTSTRAP, owner: true };
		const parsed = parseJournal(DATA, new Date('2026-12-14T17:00:00Z'));
		vi.spyOn(appStore.api, 'getCollectionItems').mockResolvedValue({ items: [], next_cursor: '' });
		const notifySpy = vi.spyOn(appStore, 'notify').mockImplementation(() => {});
		const writeText = vi.fn().mockResolvedValue(undefined);
		Object.defineProperty(navigator, 'clipboard', {
			value: { writeText },
			configurable: true
		});

		component = mount(JournalWeekView, {
			target: document.body,
			props: { journal: parsed, weekId: '2026-w52', isNewDraft: true, onSelectWeek: vi.fn() }
		});
		flushSync();

		// Zero native <select> elements — M3E Select triggers and SegmentedControl groups only
		expect(document.querySelectorAll('select')).toHaveLength(0);
		expect(document.querySelector('[aria-haspopup="listbox"][aria-label="Net study time summary"]')).not.toBeNull();
		expect(document.querySelector('[aria-haspopup="listbox"][aria-label="Net study time chart"]')).not.toBeNull();
		expect(document.querySelector('[aria-haspopup="listbox"][aria-label="Net study time target comparison"]')).not.toBeNull();

		// Open inline Functions helper: no removed hint wall of text or "toggl" mention
		document.querySelector<HTMLButtonElement>('button[aria-label="Toggle formula helper for Net study time"]')!.click();
		flushSync();
		expect(document.querySelector('.helper-hint')).toBeNull();
		expect(document.querySelector('.formula-helper')?.textContent?.toLowerCase()).not.toContain('toggl');

		// Open M3E Formula Help dialog via help icon button
		document.querySelector<HTMLButtonElement>('button[aria-label="Formula help"]')!.click();
		flushSync();
		const helpDialog = document.querySelector<HTMLDialogElement>('dialog.journal-dialog[open]')!;
		expect(helpDialog).not.toBeNull();
		expect(helpDialog.textContent).toContain('Formula help');
		expect(helpDialog.textContent).toContain('Time & duration');
		expect(helpDialog.textContent).toContain('Copy for agent');
		expect(helpDialog.textContent?.toLowerCase()).not.toContain('toggl');

		// Click "Copy formula instructions for agent" icon button
		document.querySelector<HTMLButtonElement>('button[aria-label="Copy formula instructions for agent"]')!.click();
		await vi.waitFor(() =>
			expect(notifySpy).toHaveBeenCalledWith('Formula instructions copied for agent', 'success')
		);
		expect(writeText).toHaveBeenCalledTimes(1);
		const copied = writeText.mock.calls[0][0] as string;
		expect(copied).toContain('hypothesis metric formula');
		expect(copied).toContain('net_time("src", ...)');
		expect(copied).toContain('"study"');
		expect(copied.toLowerCase()).not.toContain('toggl');
	});

	it('shows the exit-approval sheet before leaving an unsaved hypothesis draft', async () => {
		appStore.bootstrap = { ...FIXTURE_BOOTSTRAP, owner: true };
		const parsed = parseJournal(DATA, new Date('2026-12-14T17:00:00Z'));
		const onSelectWeek = vi.fn();
		vi.spyOn(appStore.api, 'getCollectionItems').mockResolvedValue({ items: [], next_cursor: '' });
		const submitOp = vi.spyOn(appStore, 'submitOperation').mockResolvedValue({ status: 'applied' } as never);
		vi.spyOn(journalStore, 'load').mockResolvedValue(parsed);
		vi.spyOn(appStore, 'notify').mockImplementation(() => {});

		component = mount(JournalWeekView, {
			target: document.body,
			props: { journal: parsed, weekId: '2026-w52', isNewDraft: true, onSelectWeek }
		});
		flushSync();

		// Clicking "All hypotheses" while new draft is unsaved opens ConfirmSheet instead of leaving immediately
		document.querySelector<HTMLAnchorElement>('.back-link')!.click();
		flushSync();
		const dialog = document.querySelector<HTMLDialogElement>('dialog.confirm-sheet')!;
		expect(dialog.hasAttribute('open')).toBe(true);
		expect(dialog.textContent).toContain('Leave unsaved hypothesis?');
		expect(onSelectWeek).not.toHaveBeenCalled();

		// Keep editing stays on the unsaved draft
		const keepBtn = Array.from(dialog.querySelectorAll<HTMLButtonElement>('button')).find(
			(b) => b.textContent?.trim() === 'Keep editing'
		)!;
		keepBtn.click();
		flushSync();
		expect(dialog.hasAttribute('open')).toBe(false);

		// Fill required fields and test workspace-switch exit guard -> "Create & exit" saves and navigates
		const titleInput = document.querySelector<HTMLTextAreaElement>('textarea[aria-label="Hypothesis title"]')!;
		titleInput.value = 'Draft Focus Test';
		titleInput.dispatchEvent(new Event('input', { bubbles: true }));
		const predInput = document.querySelector<HTMLTextAreaElement>('textarea[aria-label="Prediction"]')!;
		predInput.value = 'Blocks improve focus.';
		predInput.dispatchEvent(new Event('input', { bubbles: true }));
		const methodInput = document.querySelector<HTMLTextAreaElement>('textarea[aria-label="Method"]')!;
		methodInput.value = 'Single-task in the morning.';
		methodInput.dispatchEvent(new Event('input', { bubbles: true }));
		flushSync();

		const switchedTab = vi.fn();
		expect(appStore.guardExit('hypothesis', switchedTab)).toBe(true);
		flushSync();
		expect(dialog.hasAttribute('open')).toBe(true);
		expect(dialog.textContent).not.toContain('Create & exit');
		expect(dialog.textContent).not.toContain('Save & exit');
		expect(switchedTab).not.toHaveBeenCalled();

		const discardExitBtn = Array.from(dialog.querySelectorAll<HTMLButtonElement>('button')).find(
			(b) => b.textContent?.trim() === 'Discard & exit'
		)!;
		discardExitBtn.click();
		flushSync();
		expect(switchedTab).toHaveBeenCalledTimes(1);
		expect(submitOp).not.toHaveBeenCalled();
	});

	it('streams live metric updates in JournalWeekView without clobbering unsaved edits or closing the metrics editor', async () => {
		appStore.bootstrap = { ...FIXTURE_BOOTSTRAP, owner: true };
		const initial = parseJournal(DATA, new Date('2026-12-14T17:00:00Z'));
		const updatedData = structuredClone(DATA);
		updatedData.weeks['2026-w51'].metrics[0].values = [21900, 18000, null, null, null, null, null];
		const updated = parseJournal(updatedData, new Date('2026-12-14T17:01:00Z'));

		vi.spyOn(journalStore, 'load').mockResolvedValue(initial);
		journalStore.parsed = initial;
		journalStore.activeWeekId = '2026-w51';

		component = mount(ResearchView, {
			target: document.body,
			props: { active: true }
		});
		flushSync();

		// Open the metrics editor and type an unsaved edit in the title.
		const metricsBtn = Array.from(document.querySelectorAll<HTMLButtonElement>('button')).find(
			(b) => b.textContent?.trim() === 'Metrics'
		)!;
		metricsBtn.click();
		flushSync();
		expect(document.querySelector('.metrics-editor')).not.toBeNull();

		const titleInput = document.querySelector<HTMLTextAreaElement>('textarea[aria-label="Hypothesis title"]')!;
		titleInput.value = 'Unsaved Live Title';
		titleInput.dispatchEvent(new Event('input', { bubbles: true }));
		flushSync();

		// Push a live journal update (simulating a ticking timer updating study seconds).
		journalStore.parsed = updated;
		flushSync();

		// Unsaved title edit and open metrics editor MUST be preserved.
		expect(titleInput.value).toBe('Unsaved Live Title');
		expect(document.querySelector('.metrics-editor')).not.toBeNull();
	});

	it('continuously refreshes ResearchView while a timer is running', async () => {
		vi.useFakeTimers();
		try {
			appStore.bootstrap = { ...FIXTURE_BOOTSTRAP, owner: true };
			const parsed = parseJournal(DATA, new Date('2026-12-14T17:00:00Z'));
			const loadSpy = vi.spyOn(journalStore, 'load').mockResolvedValue(parsed);
			journalStore.parsed = parsed;
			journalStore.activeWeekId = null;
			appStore.timeTracker.entries = [
				{
					id: 'time_entries:live-1',
					revision: 'r1',
					description: 'Deep work',
					project: 'Study',
					projectColor: '#0b57d0',
					startISO: '2026-12-14T16:50:00Z',
					startMs: Date.parse('2026-12-14T16:50:00Z'),
					endISO: null,
					endMs: null,
					body: '',
					item: {
						id: 'time_entries:live-1',
						stream_id: 'time_entries',
						definition_version: 1,
						revision: 'r1',
						fields: { title: 'Deep work', project: 'Study', project_color: '#0b57d0', start_time: '2026-12-14T16:50:00Z', end_time: null },
						body: '',
						created_at: '2026-12-14T16:50:00Z',
						updated_at: '2026-12-14T16:50:00Z',
						deleted: false,
						sync_status: 'synced',
						source_owned: false,
						protected: false
					}
				}
			];

			component = mount(ResearchView, {
				target: document.body,
				props: { active: true }
			});
			flushSync();
			const callsAfterMount = loadSpy.mock.calls.length;

			await vi.advanceTimersByTimeAsync(1050);
			expect(loadSpy.mock.calls.length).toBeGreaterThan(callsAfterMount);
			const liveCall = loadSpy.mock.calls.at(-1);
			expect(liveCall).toEqual([true, { silent: true }]);
		} finally {
			appStore.timeTracker.entries = [];
			vi.useRealTimers();
		}
	});

	it('shows shared VersionsBar on hypothesis details page, switches to full historical snapshots with in-place diffs, and supports keyboard navigation', async () => {
		const parsed = parseJournal(DATA, new Date('2026-12-14T17:00:00Z'));
		vi.spyOn(journalStore, 'loadRecords').mockResolvedValue(RECORDS);

		const snapData = structuredClone(DATA);
		snapData.weeks['2026-w51'].title = 'Deferred Optimization v1';
		snapData.weeks['2026-w51'].method = 'Write one sentence within 30 seconds.';
		const snapParsed = parseJournal(snapData, new Date('2026-12-15T10:00:00Z'));
		const snapView = {
			data: snapParsed.data,
			weeks: snapParsed.weeks.map(({ id, title, url, start, metrics, baseline }) => ({
				id,
				title,
				url,
				start,
				metrics,
				baseline
			})),
			latestId: snapParsed.latest?.id ?? '',
			label: snapParsed.label,
			today: snapParsed.today,
			baselinePages: Object.fromEntries(snapParsed.baselinePages)
		};

		const edits = [
			{ revision: 'seed-2026-w51', editedAt: '2026-12-14T17:00:00Z', kind: 'created' as const },
			{
				revision: 'op-1',
				editedAt: '2026-12-15T10:00:00Z',
				kind: 'updated' as const,
				changedFields: ['Title', 'Method']
			},
			{
				revision: 'op-2',
				editedAt: '2026-12-18T18:30:00Z',
				kind: 'updated' as const,
				changedFields: ['Discussion']
			}
		];

		const getHistory = vi.spyOn(appStore.api, 'getWeekHistory').mockImplementation(async (_id, at) => ({
			weekId: '2026-w51',
			itemId: 'week-2026-w51',
			edits,
			...(at
				? {
						snapshot: {
							at,
							revision: 'op-1',
							editedAt: '2026-12-15T10:00:00Z',
							kind: 'updated' as const,
							changedFields: ['Title', 'Method'],
							previousText: {
								title: 'Deferred Optimization',
								hypothesis: 'Wait until evening to evaluate study ideas.',
								method: 'Write one sentence within 15 seconds.'
							},
							view: snapView,
							records: RECORDS
						}
					}
				: {})
		}));

		component = mount(JournalWeekView, {
			target: document.body,
			props: { journal: parsed, weekId: '2026-w51', onSelectWeek: vi.fn() }
		});
		flushSync();

		// Latest version merges into Live; older versions follow newest-first: [Live, op-1, created]
		await vi.waitFor(() => {
			expect(getHistory).toHaveBeenCalledWith('2026-w51', undefined, expect.any(AbortSignal));
			expect(document.querySelectorAll('[data-version-btn]')).toHaveLength(3);
		});

		const versionButtons = [...document.querySelectorAll<HTMLButtonElement>('[data-version-btn]')];
		expect(versionButtons[0].textContent).toContain('Live');
		expect(versionButtons[0].getAttribute('aria-pressed')).toBe('true');
		expect(versionButtons[1].getAttribute('aria-pressed')).toBe('false');

		// Click an older version -> switches directly in place with full snapshot + inline word diffs
		versionButtons[1].click();
		flushSync();

		await vi.waitFor(() => {
			expect(getHistory).toHaveBeenCalledWith('2026-w51', '2026-12-15T10:00:00Z', expect.any(AbortSignal));
			expect(document.querySelector('#heading .diff-add')?.textContent).toContain('v1');
		});

		expect(versionButtons[0].getAttribute('aria-pressed')).toBe('false');
		expect(versionButtons[1].getAttribute('aria-pressed')).toBe('true');
		expect(document.querySelector('#method .diff-del')?.textContent).toBe('15');
		expect(document.querySelector('#method .diff-add')?.textContent).toBe('30');

		// Press Home on the version bar -> returns immediately to Live without diff marks
		versionButtons[1].dispatchEvent(new KeyboardEvent('keydown', { key: 'Home', bubbles: true }));
		flushSync();
		expect(versionButtons[0].getAttribute('aria-pressed')).toBe('true');
		expect(document.querySelector('#heading')?.textContent?.trim()).toBe('Deferred Optimization');
		expect(document.querySelector('.diff-del')).toBeNull();
	});
});
