<script lang="ts">
	import { tick, untrack } from 'svelte';
	import { autosize } from '$lib/journal/autosize';
	import {
		buildAvailableMeasures,
		buildEvaluationPayload,
		buildPreviewPayload,
		cloneDraft,
		createCustomMetricDraft,
		createDraftFromWeek,
		createNewWeekDraft,
		deleteWeekHypothesis,
		FORMULA_SNIPPETS,
		isDraftDirty,
		saveWeekDraft,
		type AvailableMeasure,
		type LiveFormulaEval,
		type MetricDraft,
		type WeekDraft
	} from '$lib/journal/editor';
	import { diffText } from '$lib/journal/diff';
	import {
		buildTimelineModel,
		currentIsoWeekId,
		DAY_MS,
		defaultChartFor,
		formatValue,
		hydrateJournal,
		isWeekId,
		monday,
		splitParagraphs,
		SUMMARY_LABELS,
		summaryLabel as formatSummaryLabel,
		weekId as formatWeekId,
		weekRange,
		type ChartKind,
		type DailyCellModel,
		type MeasureDefinition,
		type MetricScope,
		type ParsedJournal,
		type SummaryKind,
		type TargetOp,
		type WeekEditEntry,
		type WeekHistoricalSnapshot,
		type WeekInput
	} from '$lib/journal/model';
	import { buildAiPrompt, buildFormulaAgentInstructions, writeClipboard, type FormulaSourceInfo } from '$lib/journal/prompt';
	import { journalStore } from '$lib/journal/store.svelte';
	import { appStore } from '$lib/state/store.svelte';
	import ConfirmSheet from '../ConfirmSheet.svelte';
	import Icon from '../Icon.svelte';
	import SegmentedControl from '../SegmentedControl.svelte';
	import Select, { type SelectOption } from '../Select.svelte';
	import VersionsBar, { type VersionBarItem } from '../VersionsBar.svelte';
	import BaselineFigure from './BaselineFigure.svelte';
	import FloatingSaveBar from './FloatingSaveBar.svelte';
	import HighlightedDataTable from './HighlightedDataTable.svelte';
	import MetricCard from './MetricCard.svelte';
	import ObservationDialog, { type JournalDialogState } from './ObservationDialog.svelte';
	import SiteFooter from './SiteFooter.svelte';
	import WeekTimelineTable from './WeekTimelineTable.svelte';

	interface Props {
		journal: ParsedJournal;
		weekId: string;
		isNewDraft?: boolean;
		draftTemplate?: Partial<WeekInput>;
		draftSeq?: number;
		onSelectWeek: (id: string | null) => void;
		onNewWeek?: (weekId?: string, template?: Partial<WeekInput>) => void;
		onCancelDraft?: () => void;
	}

	let {
		journal,
		weekId,
		isNewDraft = false,
		draftTemplate,
		draftSeq = 0,
		onSelectWeek,
		onNewWeek,
		onCancelDraft
	}: Props = $props();

	let dialog = $state<JournalDialogState>(null);
	let historyEdits = $state.raw<WeekEditEntry[]>([]);
	let snapshotAt = $state('');
	let historySnapshot = $state.raw<WeekHistoricalSnapshot | null>(null);
	let historyAbort: AbortController | null = null;
	let saving = $state(false);
	let deleting = $state(false);
	let confirmDelete = $state(false);
	let errorMsg = $state('');
	let exitSheet: ConfirmSheet | undefined = $state();
	let metricsEditorOpen = $state(false);
	let formulaHelpKey = $state<string | null>(null);
	let formulaEvals = $state<Record<string, LiveFormulaEval>>({});
	let formulaEvaluating = $state(false);

	let titleInputEl: HTMLTextAreaElement | undefined = $state();
	let predictionInputEl: HTMLTextAreaElement | undefined = $state();

	let baselinePage = $derived(!isNewDraft ? (journal.baselinePages.get(weekId) ?? null) : null);
	let week = $derived(!isNewDraft ? (journal.weeks.find((w) => w.id === weekId) ?? null) : null);
	let weekIndex = $derived(week ? journal.weeks.findIndex((w) => w.id === week.id) : -1);
	let previousWeek = $derived(weekIndex >= 0 ? journal.weeks[weekIndex + 1] : undefined);
	let nextWeek = $derived(weekIndex > 0 ? journal.weeks[weekIndex - 1] : undefined);
	let priorMetrics = $derived(
		week && previousWeek && previousWeek.start === week.start - 7 * DAY_MS ? previousWeek.metrics : []
	);

	let snapshotJournal = $derived(historySnapshot ? hydrateJournal(historySnapshot.view) : null);
	let snapshotWeek = $derived(
		snapshotJournal ? (snapshotJournal.weeks.find((w) => w.id === weekId) ?? snapshotJournal.weeks[0] ?? null) : null
	);
	let isViewingSnapshot = $derived(Boolean(snapshotAt && snapshotWeek));
	let displayJournal = $derived(isViewingSnapshot && snapshotJournal ? snapshotJournal : journal);
	let displayWeek = $derived(isViewingSnapshot && snapshotWeek ? snapshotWeek : week);
	let showInlineDiff = $derived(Boolean(isViewingSnapshot && historySnapshot?.previousText));
	let prevText = $derived(showInlineDiff ? historySnapshot?.previousText : undefined);

	let liveEdit = $derived(historyEdits.length > 0 ? historyEdits[historyEdits.length - 1] : null);
	let olderVersionItems = $derived<VersionBarItem[]>(
		historyEdits
			.slice(0, -1)
			.reverse()
			.map((edit) => {
				const summary =
					edit.kind === 'created'
						? 'Created'
						: edit.changedFields?.length
							? `Edited ${edit.changedFields.join(', ')}`
							: edit.kind === 'deleted'
								? 'Deleted'
								: 'Edited';
				return {
					id: edit.revision,
					at: edit.editedAt,
					badge: edit.kind === 'deleted' ? 'Deleted' : undefined,
					title: summary,
					deleted: edit.kind === 'deleted'
				};
			})
	);

	let canEditDoc = $derived(!isViewingSnapshot && appStore.canEdit && (isNewDraft || Boolean(week)));

	let draft = $state<WeekDraft>({
		weekId: '',
		title: '',
		hypothesis: '',
		background: '',
		method: '',
		measurement: '',
		reviewPlan: '',
		limitations: '',
		discussion: '',
		metrics: [],
		highlightedMetrics: [],
		allDataMetrics: []
	});
	let baselineDraft = $state<WeekDraft>({
		weekId: '',
		title: '',
		hypothesis: '',
		background: '',
		method: '',
		measurement: '',
		reviewPlan: '',
		limitations: '',
		discussion: '',
		metrics: [],
		highlightedMetrics: [],
		allDataMetrics: []
	});

	let lastWeekScopeKey = '';
	let lastSyncKey = '';
	$effect(() => {
		const weekScopeKey = isNewDraft ? `new:${weekId}:${draftSeq}` : `week:${weekId}`;
		const syncKey = isNewDraft
			? weekScopeKey
			: `week:${weekId}:${JSON.stringify(journal.data.weeks[weekId] ?? null)}`;
		if (syncKey === lastSyncKey) return;
		const scopeChanged = weekScopeKey !== lastWeekScopeKey;
		lastWeekScopeKey = weekScopeKey;
		lastSyncKey = syncKey;

		const next = isNewDraft
			? createNewWeekDraft(weekId, journal.data, draftTemplate)
			: createDraftFromWeek(weekId, journal.data);

		if (scopeChanged) {
			draft = cloneDraft(next);
			baselineDraft = cloneDraft(next);
			errorMsg = '';
			confirmDelete = false;
			exitSnapshot();
			historyEdits = [];
			metricsEditorOpen = isNewDraft;

			if (isNewDraft) {
				void tick().then(() => {
					titleInputEl?.focus({ preventScroll: true });
				});
			}
			return;
		}

		// Live update for the currently open week: never collapse the editor or clobber unsaved edits.
		untrack(() => {
			if (!isDraftDirty(draft, baselineDraft)) {
				draft = cloneDraft(next);
				baselineDraft = cloneDraft(next);
				return;
			}
			// Preserve user edits while streaming fresh live values into untouched metric readings.
			const prevBaselineByKey = new Map(baselineDraft.metrics.map((m) => [m.key, m]));
			const nextByKey = new Map(next.metrics.map((m) => [m.key, m]));
			draft.metrics = draft.metrics.map((m) => {
				const prevBase = prevBaselineByKey.get(m.key);
				const fresh = nextByKey.get(m.key);
				if (!prevBase || !fresh) return m;
				const sameValue = m.value.trim() === prevBase.value.trim();
				const sameValues =
					m.values.length === prevBase.values.length &&
					m.values.every((v, i) => v.trim() === prevBase.values[i].trim());
				if (!sameValue && !sameValues) return m;
				return {
					...m,
					...(sameValue ? { value: fresh.value } : {}),
					...(sameValues ? { values: [...fresh.values] } : {})
				};
			});
			baselineDraft = cloneDraft(next);
		});
	});

	$effect(() => {
		const id = week?.id;
		const obs = week?.observations;
		if (!id) return;
		untrack(() => {
			void journalStore.loadRecords(id, obs);
		});
	});

	let normalizedDraftWeekId = $derived(draft.weekId.trim().toLowerCase());
	let draftWeekValid = $derived(isWeekId(normalizedDraftWeekId));
	let draftWeekStart = $derived(draftWeekValid ? monday(normalizedDraftWeekId) : null);
	let draftWeekRange = $derived(draftWeekStart != null ? weekRange(draftWeekStart) : '');
	let existingTargetWeek = $derived(
		isNewDraft && draftWeekValid && Boolean(journal.data.weeks[normalizedDraftWeekId])
	);

	let isDirty = $derived(canEditDoc && (isNewDraft || isDraftDirty(draft, baselineDraft)));

	let availableMeasures = $derived(buildAvailableMeasures(journal.data, appStore.streams));
	let availableMeasureKeys = $derived(Object.keys(availableMeasures));
	let pickerMeasures = $derived.by(() => {
		const out: Record<string, AvailableMeasure> = { ...availableMeasures };
		for (const m of draft.metrics) {
			const k = m.key.trim();
			if (!k) continue;
			const base = out[k];
			out[k] = {
				key: k,
				stream: m.stream ?? base?.stream,
				sourceLabel: base?.sourceLabel,
				def: {
					name: m.name.trim() || base?.def.name || k,
					unit: m.unit.trim(),
					summary: m.summary,
					chart: m.scope === 'weekly' ? 'none' : m.chart
				}
			};
		}
		return out;
	});
	let pickerMeasureKeys = $derived(Object.keys(pickerMeasures));
	let formulaSources = $derived<FormulaSourceInfo[]>(
		availableMeasureKeys.map((key) => ({
			key,
			name: availableMeasures[key]?.def.name ?? key,
			unit: availableMeasures[key]?.def.unit
		}))
	);

	const SCOPE_SEGMENTS = [
		{ value: 'daily', label: 'Daily' },
		{ value: 'weekly', label: 'Weekly' }
	];
	const CHART_OPTIONS: SelectOption[] = [
		{ value: 'bar', label: 'Bars' },
		{ value: 'line', label: 'Line' },
		{ value: 'none', label: 'Stat only' }
	];
	const TARGET_OP_OPTIONS: SelectOption[] = [
		{ value: '>=', label: '≥  At least', triggerLabel: '≥' },
		{ value: '<=', label: '≤  At most', triggerLabel: '≤' },
		{ value: '>', label: '>  More than', triggerLabel: '>' },
		{ value: '<', label: '<  Less than', triggerLabel: '<' },
		{ value: '=', label: '=  Equals', triggerLabel: '=' }
	];
	const SUMMARY_KINDS = Object.keys(SUMMARY_LABELS) as SummaryKind[];

	function summaryOptionsFor(scope: MetricScope): SelectOption[] {
		return SUMMARY_KINDS.map((kind) => ({
			value: kind,
			label: formatSummaryLabel(kind, scope)
		}));
	}
	let availableMeasureDefs = $derived.by(() => {
		const out: Record<string, MeasureDefinition> = { ...journal.data.measures };
		for (const [key, opt] of Object.entries(pickerMeasures)) {
			if (!out[key]) out[key] = opt.def;
		}
		return out;
	});

	let preview = $state.raw<import('$lib/journal/model').MeasuredMetric[] | null>(null);
	let liveMetrics = $derived(
		isViewingSnapshot
			? (snapshotWeek?.metrics ?? [])
			: (canEditDoc && (isNewDraft || isDirty) && preview) || week?.metrics || (canEditDoc && preview) || []
	);
	$effect(() => {
		if (!canEditDoc) { preview = null; return; }
		const existing = journal.data.weeks[isNewDraft ? normalizedDraftWeekId : weekId];
		const body = buildPreviewPayload(journal.data, draft.metrics, existing, appStore.streams, formulaEvals);
		const controller = new AbortController();
		const timer = setTimeout(() => {
			void appStore.api.previewJournal(body, controller.signal).then(result => {
				if (!controller.signal.aborted) preview = result.metrics;
			}).catch(() => { if (!controller.signal.aborted) preview = null; });
		}, 120);
		return () => { clearTimeout(timer); controller.abort(); };
	});

	// Live-evaluate any formula metrics against this week's actual stream records (debounced),
	// and keep re-evaluating on stream updates and live timer ticks.
	$effect(() => {
		if (!canEditDoc || !draftWeekValid) {
			formulaEvals = {};
			return;
		}
		const targetWeekId = normalizedDraftWeekId;
		void appStore.recordRefreshSignal;
		const hasAnyFormula = draft.metrics.some((m) => m.formula.trim().length > 0);
		if (!hasAnyFormula) {
			formulaEvals = {};
			formulaEvaluating = false;
			return;
		}
		const payload = buildEvaluationPayload(draft.metrics);
		const controller = new AbortController();
		formulaEvaluating = true;
		const timer = setTimeout(() => {
			void appStore.api
				.evaluateJournalMetrics(targetWeekId, payload, controller.signal)
				.then((res) => {
					if (controller.signal.aborted) return;
					const next: Record<string, LiveFormulaEval> = {};
					for (const r of res?.results ?? []) {
						next[r.key] = r;
					}
					formulaEvals = next;
				})
				.catch(() => {
					// Ignore abort / offline preview errors cleanly
				})
				.finally(() => {
					if (!controller.signal.aborted) formulaEvaluating = false;
				});
		}, 200);
		return () => {
			clearTimeout(timer);
			controller.abort();
		};
	});

	// While a timer is running, stream live formula evaluations continuously for open/draft formulas.
	$effect(() => {
		if (!canEditDoc || !draftWeekValid || !appStore.timeTracker.isRunning) return;
		const hasAnyFormula = draft.metrics.some((m) => m.formula.trim().length > 0);
		if (!hasAnyFormula || (!isNewDraft && !isDirty && !metricsEditorOpen)) return;
		const targetWeekId = normalizedDraftWeekId;
		const payload = buildEvaluationPayload(draft.metrics);
		let stopped = false;
		let timer: ReturnType<typeof setTimeout> | null = null;
		let ctrl: AbortController | null = null;
		const schedule = (delayMs: number) => {
			if (stopped) return;
			if (timer) clearTimeout(timer);
			timer = setTimeout(async () => {
				timer = null;
				if (stopped) return;
				if (typeof document !== 'undefined' && document.hidden) return;
				ctrl?.abort();
				ctrl = new AbortController();
				try {
					const res = await appStore.api.evaluateJournalMetrics(targetWeekId, payload, ctrl.signal);
					if (stopped || ctrl.signal.aborted) return;
					const next: Record<string, LiveFormulaEval> = {};
					for (const r of res?.results ?? []) {
						next[r.key] = r;
					}
					formulaEvals = next;
				} catch {
					// Ignore abort / transient offline errors cleanly
				}
				schedule(1000);
			}, delayMs);
		};
		const onWake = () => {
			if (stopped || (typeof document !== 'undefined' && document.hidden)) return;
			schedule(0);
		};
		schedule(1000);
		if (typeof document !== 'undefined') document.addEventListener('visibilitychange', onWake);
		if (typeof window !== 'undefined') window.addEventListener('focus', onWake);
		return () => {
			stopped = true;
			if (timer) clearTimeout(timer);
			ctrl?.abort();
			if (typeof document !== 'undefined') document.removeEventListener('visibilitychange', onWake);
			if (typeof window !== 'undefined') window.removeEventListener('focus', onWake);
		};
	});

	let records = $derived(week ? (journalStore.recordsByWeek[week.id] ?? null) : null);
	let displayRecords = $derived(isViewingSnapshot ? (historySnapshot?.records ?? null) : records);
	let timeline = $derived.by(() => {
		const targetWeek = displayWeek;
		if (!targetWeek) return null;
		const effectiveWeek = canEditDoc
			? {
					...targetWeek,
					metrics: liveMetrics,
					highlightedMetrics: draft.highlightedMetrics,
					allDataMetrics: draft.allDataMetrics
				}
			: targetWeek;
		const measureDefs = isViewingSnapshot
			? { ...availableMeasureDefs, ...displayJournal.data.measures }
			: availableMeasureDefs;
		return buildTimelineModel(
			effectiveWeek,
			displayJournal.data.days,
			displayRecords,
			displayJournal.today,
			measureDefs
		);
	});
	let canonicalUrl = $derived(`${journal.data.site}${weekId}/`);

	function exitSnapshot() {
		historyAbort?.abort();
		historyAbort = null;
		snapshotAt = '';
		historySnapshot = null;
	}

	async function loadWeekHistory(targetWeekId: string, at?: string) {
		historyAbort?.abort();
		const ctrl = new AbortController();
		historyAbort = ctrl;
		try {
			const res = await appStore.api.getWeekHistory(targetWeekId, at, ctrl.signal);
			if (ctrl.signal.aborted) return;
			historyEdits = res.edits ?? [];
			if (at) {
				historySnapshot = res.snapshot ?? null;
			}
		} catch {
			// History is progressive enhancement; keep current view untouched if offline/unavailable.
		}
	}

	function openSnapshotAt(at: string) {
		if (!at || !week) {
			exitSnapshot();
			return;
		}
		if (snapshotAt === at) return;
		const targetWeekId = week.id;
		guardLeave(() => {
			confirmDelete = false;
			snapshotAt = at;
			void loadWeekHistory(targetWeekId, at);
		});
	}

	$effect(() => {
		const id = !isNewDraft ? week?.id : undefined;
		const refresh = appStore.refreshSignal;
		const epoch = appStore.vaultEpoch;
		void refresh;
		void epoch;
		if (!id) return;
		untrack(() => {
			if (!snapshotAt) void loadWeekHistory(id);
		});
		return () => historyAbort?.abort();
	});

	function shiftDraftWeek(deltaWeeks: number) {
		const baseId = draftWeekValid
			? normalizedDraftWeekId
			: currentIsoWeekId(journal.data.timeZone);
		draft.weekId = formatWeekId(monday(baseId) + deltaWeeks * 7 * DAY_MS);
	}

	function toggleMeasure(key: string) {
		const exists = draft.metrics.some((m) => m.key === key);
		if (exists) {
			if (draft.metrics.length <= 1) return;
			draft.metrics = draft.metrics.filter((m) => m.key !== key);
		} else {
			const opt = availableMeasures[key];
			const def = opt?.def;
			const summary: SummaryKind = def?.summary ?? 'sum';
			const chart: ChartKind = def?.chart ?? defaultChartFor(summary, 'daily');
			draft.metrics = [
				...draft.metrics,
				{
					key,
					name: def?.name ?? key,
					unit: def?.unit ?? '',
					summary,
					chart,
					scope: 'daily',
					formula: '',
					...(opt?.stream ? { stream: opt.stream } : {}),
					targetMode: 'daily',
					targetOp: '>=',
					dailyTarget: '',
					target: '',
					value: '',
					values: Array(7).fill('')
				}
			];
		}
	}

	function addCustomMetric() {
		const firstSource = availableMeasureKeys[0];
		const created = createCustomMetricDraft(
			draft.metrics.map((m) => m.key),
			firstSource
		);
		draft.metrics = [...draft.metrics, created];
		formulaHelpKey = created.key;
	}

	function removeMetric(key: string) {
		if (draft.metrics.length <= 1) return;
		draft.metrics = draft.metrics.filter((m) => m.key !== key);
		if (formulaHelpKey === key) formulaHelpKey = null;
	}

	function setMetricScope(mi: number, scope: MetricScope) {
		const m = draft.metrics[mi];
		if (!m || m.scope === scope) return;
		m.scope = scope;
		if (scope === 'weekly') {
			m.chart = 'none';
			m.targetMode = 'weekly';
		} else if (m.chart === 'none') {
			m.chart = defaultChartFor(m.summary, 'daily');
		}
	}

	function insertFormulaText(mi: number, snippet: string) {
		const m = draft.metrics[mi];
		if (!m) return;
		const cur = m.formula.trim();
		m.formula = cur ? `${cur} + ${snippet}` : snippet;
	}

	function insertFormulaSource(mi: number, sourceKey: string) {
		const m = draft.metrics[mi];
		if (!m) return;
		const quoted = `"${sourceKey}"`;
		const cur = m.formula.trim();
		if (!cur) {
			const def = availableMeasures[sourceKey]?.def;
			if (def?.unit === 's') m.formula = `net_time(${quoted})`;
			else if (def?.summary === 'mean') m.formula = `mean(${quoted})`;
			else m.formula = `count(${quoted})`;
			if (!m.unit && def?.unit) m.unit = def.unit;
			return;
		}
		if (/\([^)]*$/.test(cur)) {
			m.formula = cur.endsWith('(') ? `${cur}${quoted})` : `${cur}, ${quoted})`;
		} else {
			m.formula = `${cur} ${quoted}`;
		}
	}

	function toggleKeyList(list: string[], fallback: string[], key: string): string[] {
		const base = list.length > 0 ? [...list] : [...fallback];
		const idx = base.indexOf(key);
		if (idx >= 0) {
			if (base.length <= 1) return base;
			base.splice(idx, 1);
			return base;
		}
		return [...base, key];
	}

	function toggleHighlightedMeasure(key: string) {
		draft.highlightedMetrics = toggleKeyList(
			draft.highlightedMetrics,
			draft.metrics.map((m) => m.key),
			key
		);
	}

	function toggleAllDataMeasure(key: string) {
		const defaultAll = [
			...new Set([
				...draft.metrics.map((m) => m.key),
				...draft.highlightedMetrics
			])
		];
		draft.allDataMetrics = toggleKeyList(draft.allDataMetrics, defaultAll, key);
	}

	async function openMetricsPicker() {
		metricsEditorOpen = true;
		await tick();
		document.getElementById('results')?.scrollIntoView({ behavior: 'smooth', block: 'start' });
	}

	function handleTitleKeydown(event: KeyboardEvent) {
		if (event.key === 'Enter' && !event.isComposing) {
			event.preventDefault();
			predictionInputEl?.focus();
		}
	}

	function handleDiscard() {
		if (saving) return;
		errorMsg = '';
		if (isNewDraft) {
			if (onCancelDraft) onCancelDraft();
			else onSelectWeek(null);
			return;
		}
		draft = cloneDraft(baselineDraft);
	}

	function guardLeave(proceed: () => void) {
		if (isDirty) {
			exitSheet?.requestExit(proceed);
			return;
		}
		proceed();
	}

	async function handleSave(navigateOnCreate = true): Promise<boolean> {
		if (saving) return false;
		errorMsg = '';
		saving = true;
		try {
			const res = await saveWeekDraft(draft, journal.data, formulaEvals);
			baselineDraft = cloneDraft(draft);
			if (isNewDraft && navigateOnCreate) {
				onSelectWeek(res.weekId);
			}
			return true;
		} catch (err) {
			const msg = appStore.describeError(err);
			errorMsg = msg;
			if (/target|number|metric|seconds/i.test(msg)) {
				metricsEditorOpen = true;
			}
			return false;
		} finally {
			saving = false;
		}
	}

	async function handleDelete() {
		if (!week || deleting) return;
		if (!confirmDelete) {
			confirmDelete = true;
			return;
		}
		deleting = true;
		try {
			await deleteWeekHypothesis(week.id);
			confirmDelete = false;
			onSelectWeek(null);
		} catch (err) {
			appStore.notify(appStore.describeError(err), 'error');
		} finally {
			deleting = false;
		}
	}

	async function copyText(text: string, message = 'Link copied') {
		if (await writeClipboard(text)) {
			appStore.notify(message, 'success');
		} else {
			dialog = { kind: 'copy-fallback', title: 'Copy text', text };
		}
	}

	async function handleCopyAi() {
		if (!week) return;
		await copyText(buildAiPrompt(journal.data, week, canonicalUrl), 'AI prompt copied');
	}

	async function handleCopyFormulaInstructions(metric?: MetricDraft) {
		const text = buildFormulaAgentInstructions({
			weekId: normalizedDraftWeekId || weekId,
			hypothesisTitle: draft.title.trim() || week?.title,
			prediction: draft.hypothesis.trim() || week?.hypothesis,
			sources: formulaSources,
			metric: metric
				? {
						key: metric.key,
						name: metric.name.trim() || availableMeasures[metric.key]?.def.name || metric.key,
						unit: metric.unit.trim(),
						scope: metric.scope,
						summary: metric.summary,
						formula: metric.formula
					}
				: undefined
		});
		await copyText(text, 'Formula instructions copied for agent');
	}

	function openFormulaHelp(metric?: MetricDraft) {
		dialog = {
			kind: 'formula-help',
			title: 'Formula help',
			sources: formulaSources,
			onCopyForAgent: () => void handleCopyFormulaInstructions(metric)
		};
	}

	async function handleShare() {
		if (typeof navigator !== 'undefined' && navigator.share) {
			try {
				await navigator.share({ title: document.title, url: canonicalUrl });
				return;
			} catch (err) {
				if (err instanceof Error && err.name === 'AbortError') return;
			}
		}
		await copyText(canonicalUrl);
	}

	function handlePreviewImage(event: MouseEvent) {
		if (!week || event.metaKey || event.ctrlKey || event.shiftKey || event.altKey || event.button !== 0) return;
		event.preventDefault();
		dialog = {
			kind: 'post-image',
			title: 'Image preview',
			imageUrl: `/posts/${week.id}.png?v=${Date.now()}`,
			downloadName: `${week.id}-summary.png`
		};
	}

	function openCell(cell: DailyCellModel, entryIndex?: number) {
		const entries = entryIndex == null ? cell.entries : cell.entries.slice(entryIndex, entryIndex + 1);
		dialog = {
			kind: 'records',
			title: `${cell.name ?? cell.metric?.name ?? 'Records'} · ${cell.date}`,
			entries,
			metric: cell.metric
		};
	}

	function followWeek(event: MouseEvent, id: string | null) {
		if (event.metaKey || event.ctrlKey || event.shiftKey || event.altKey || event.button !== 0) return;
		event.preventDefault();
		guardLeave(() => onSelectWeek(id));
	}
</script>

<div class="week-page">
	<nav class="back-nav" aria-label="Breadcrumb">
		<a class="back-link" href="/" onclick={(e) => followWeek(e, null)}>
			<Icon name="arrow-left" size={16} />
			<span>All hypotheses</span>
		</a>

		{#if appStore.canEdit && !isNewDraft}
			<div class="manage-bar">
				{#if onNewWeek}
					<button type="button" class="nav-chip tonal" onclick={() => guardLeave(() => onNewWeek?.())}>
						<Icon name="plus" size={16} />
						<span>New</span>
					</button>
				{/if}
				{#if week}
					{#if confirmDelete}
						<div class="delete-confirm" role="group" aria-label="Confirm delete">
							<button
								type="button"
								class="nav-chip danger"
								disabled={deleting}
								onclick={() => void handleDelete()}
							>
								<Icon name="trash" size={15} />
								<span>{deleting ? 'Deleting…' : 'Delete?'}</span>
							</button>
							<button
								type="button"
								class="nav-chip subtle"
								disabled={deleting}
								onclick={() => (confirmDelete = false)}
							>
								Cancel
							</button>
						</div>
					{:else}
						<button
							type="button"
							class="nav-chip subtle icon-chip"
							aria-label="Delete hypothesis {week.id}"
							title="Delete hypothesis"
							onclick={() => void handleDelete()}
						>
							<Icon name="trash" size={16} />
						</button>
					{/if}
				{/if}
			</div>
		{/if}
	</nav>

	{#if baselinePage}
		<article id="week" aria-labelledby="heading">
			<div class="period">
				<span class="week-meta">
					<span class="week-id-static">{baselinePage.id}</span>
					<time datetime={baselinePage.id.toUpperCase()}>{weekRange(baselinePage.start)}</time>
				</span>
			</div>
			<h1 id="heading">Baseline</h1>
			<p class="prediction">No hypothesis this week.</p>
			{#if appStore.canEdit && onNewWeek}
				<div class="study-actions">
					<button
						type="button"
						class="action-btn primary"
						onclick={() =>
							onNewWeek?.(baselinePage.id, {
								metrics: [{ key: baselinePage.metric.key, values: [...baselinePage.values] }]
							})}
					>
						<Icon name="plus" size={18} />
						<span>Add hypothesis for {baselinePage.id}</span>
					</button>
				</div>
			{/if}
			<div class="cards" style="margin-top: 24px;">
				<MetricCard metric={baselinePage.metric} days={journal.data.days} />
			</div>
		</article>
	{:else if week || isNewDraft}
		<article id="week" aria-labelledby="heading">
			<div class="period">
				<strong id="week-label">{isNewDraft ? 'New hypothesis' : 'Hypothesis'}</strong>
				{#if isNewDraft}
					<div class="week-stepper-group" class:is-invalid={!draftWeekValid && draft.weekId.trim().length > 0}>
						<button
							type="button"
							class="stepper-btn"
							aria-label="Previous week"
							onclick={() => shiftDraftWeek(-1)}
						>
							<Icon name="chevron-left" size={16} />
						</button>
						<input
							class="week-id-inline tabular"
							type="text"
							aria-label="ISO week ID"
							placeholder="2026-w52"
							bind:value={draft.weekId}
						/>
						<button
							type="button"
							class="stepper-btn"
							aria-label="Next week"
							onclick={() => shiftDraftWeek(1)}
						>
							<Icon name="chevron-right" size={16} />
						</button>
					</div>
					{#if draftWeekRange}
						<time class="draft-range" datetime={normalizedDraftWeekId.toUpperCase()}>{draftWeekRange}</time>
					{:else}
						<span class="range-hint">Format: YYYY-wWW</span>
					{/if}
					{#if existingTargetWeek}
						<span class="existing-pill">
							<span>Already exists</span>
							<button
								type="button"
								class="existing-open"
								onclick={() => guardLeave(() => onSelectWeek(normalizedDraftWeekId))}
							>
								Open
							</button>
						</span>
					{/if}
				{:else if week}
					<span class="week-meta">
						<button
							type="button"
							class="week-id"
							title="Copy link"
							aria-label="Copy link to hypothesis {week.id}"
							onclick={() => void copyText(week.url)}
						>
							<span>
								{week.id}
								<span class="copy-ico" aria-hidden="true"><Icon name="copy" size={14} /></span>
							</span>
						</button>
						<time datetime={week.id.toUpperCase()}>{weekRange(week.start)}</time>
					</span>
				{/if}
			</div>

			{#if !isNewDraft && week && historyEdits.length > 0}
				<VersionsBar
					class="week-versions-bar"
					label="Article versions"
					versions={olderVersionItems}
					activeAt={snapshotAt}
					liveAt={liveEdit?.editedAt}
					liveTitle={liveEdit?.changedFields?.length ? `Live · Edited ${liveEdit.changedFields.join(', ')}` : undefined}
					timeZone={journal.data.timeZone}
					onSelectLive={exitSnapshot}
					onSelectVersion={(item) => openSnapshotAt(item.at)}
				/>
			{/if}

			{#snippet inlineDiff(current: string, previous: string | undefined)}
				{#if showInlineDiff && previous !== undefined && previous.trim() !== current.trim()}
					{#each diffText(previous, current) as part, pi (pi)}
						{#if part.type === 'del'}<del class="diff-del">{part.text}</del>{:else if part.type === 'add'}<ins class="diff-add">{part.text}</ins>{:else}{part.text}{/if}
					{/each}
				{:else}
					{current}
				{/if}
			{/snippet}

			{#if canEditDoc}
				<div id="heading" class="editable-heading" class:long={draft.title.length > 96}>
					<textarea
						bind:this={titleInputEl}
						class="wysiwyg-input wysiwyg-title"
						rows="1"
						aria-label="Hypothesis title"
						placeholder="Hypothesis title"
						bind:value={draft.title}
						use:autosize={draft.title}
						onkeydown={handleTitleKeydown}
					></textarea>
				</div>
				<textarea
					bind:this={predictionInputEl}
					class="wysiwyg-input prediction"
					rows="1"
					aria-label="Prediction"
					placeholder="What do you predict will happen?"
					bind:value={draft.hypothesis}
					use:autosize={draft.hypothesis}
				></textarea>
			{:else if displayWeek}
				<h1 id="heading" class:long={displayWeek.title.length > 96}>
					{@render inlineDiff(displayWeek.title, prevText?.title)}
				</h1>
				<p class="prediction">
					{@render inlineDiff(displayWeek.hypothesis, prevText?.hypothesis)}
				</p>
			{/if}

			{#if !isNewDraft && week}
				<div class="study-actions">
					<button
						type="button"
						id="fork"
						class="action-btn primary"
						title="Copy an AI prompt with this experiment and the public archive"
						onclick={() => void handleCopyAi()}
					>
						<Icon name="copy" size={18} />
						<span>Copy for AI</span>
					</button>

					<a
						id="post"
						class="action-btn tinted icon-only"
						href="/posts/{week.id}.png"
						download="{week.id}-summary.png"
						aria-haspopup="dialog"
						aria-label="Preview image"
						title="Preview image"
						onclick={handlePreviewImage}
					>
						<Icon name="image" size={20} />
					</a>

					<button
						type="button"
						id="share"
						class="action-btn tinted"
						aria-label="Share"
						title="Share"
						onclick={() => void handleShare()}
					>
						<Icon name="share" size={18} />
						<span>Share</span>
					</button>
				</div>
			{/if}

			{#if canEditDoc || displayWeek?.background || (showInlineDiff && prevText?.background) || displayWeek?.baseline?.length}
				<div class="paper-row">
					{#if canEditDoc || displayWeek?.background || (showInlineDiff && prevText?.background)}
						<section class="reading">
							<h2>Background</h2>
							{#if canEditDoc}
								<textarea
									class="wysiwyg-input wysiwyg-body"
									rows="2"
									aria-label="Background"
									placeholder="Background…"
									bind:value={draft.background}
									use:autosize={draft.background}
								></textarea>
							{:else if showInlineDiff && prevText && (prevText.background ?? '').trim() !== (displayWeek?.background ?? '').trim()}
								<p class="diff-prose">{@render inlineDiff(displayWeek?.background ?? '', prevText.background ?? '')}</p>
							{:else if displayWeek?.background}
								{#each splitParagraphs(displayWeek.background) as para, i (i)}
									<p>{para}</p>
								{/each}
							{/if}
						</section>
					{/if}
					{#if displayWeek}
						<BaselineFigure week={displayWeek} days={displayJournal.data.days} onSelectWeek={(id) => guardLeave(() => onSelectWeek(id))} />
					{/if}
				</div>
			{/if}

			<div class="paper-row">
				<section class="reading">
					<h2>Method</h2>
					{#if canEditDoc}
						<textarea
							id="method"
							class="wysiwyg-input wysiwyg-body"
							rows="2"
							aria-label="Method"
							placeholder="Method…"
							bind:value={draft.method}
							use:autosize={draft.method}
						></textarea>
					{:else if showInlineDiff && prevText && (prevText.method ?? '').trim() !== (displayWeek?.method ?? '').trim()}
						<p id="method" class="diff-prose">{@render inlineDiff(displayWeek?.method ?? '', prevText.method ?? '')}</p>
					{:else if displayWeek}
						{#each splitParagraphs(displayWeek.method) as para, i (i)}
							<p id={i === 0 ? 'method' : undefined}>{para}</p>
						{/each}
					{/if}
				</section>
				{#if canEditDoc || displayWeek?.measurement || (showInlineDiff && prevText?.measurement)}
					<section class="reading">
						<h2>Measures</h2>
						{#if canEditDoc}
							<textarea
								class="wysiwyg-input wysiwyg-body"
								rows="2"
								aria-label="Measures"
								placeholder="Measures…"
								bind:value={draft.measurement}
								use:autosize={draft.measurement}
							></textarea>
						{:else if showInlineDiff && prevText && (prevText.measurement ?? '').trim() !== (displayWeek?.measurement ?? '').trim()}
							<p class="diff-prose">{@render inlineDiff(displayWeek?.measurement ?? '', prevText.measurement ?? '')}</p>
						{:else if displayWeek?.measurement}
							{#each splitParagraphs(displayWeek.measurement) as para, i (i)}
								<p>{para}</p>
							{/each}
						{/if}
					</section>
				{/if}
				{#if canEditDoc || displayWeek?.reviewPlan || (showInlineDiff && prevText?.reviewPlan)}
					<section class="reading">
						<h2>Review plan</h2>
						{#if canEditDoc}
							<textarea
								class="wysiwyg-input wysiwyg-body"
								rows="2"
								aria-label="Review plan"
								placeholder="Review plan…"
								bind:value={draft.reviewPlan}
								use:autosize={draft.reviewPlan}
							></textarea>
						{:else if showInlineDiff && prevText && (prevText.reviewPlan ?? '').trim() !== (displayWeek?.reviewPlan ?? '').trim()}
							<p class="diff-prose">{@render inlineDiff(displayWeek?.reviewPlan ?? '', prevText.reviewPlan ?? '')}</p>
						{:else if displayWeek?.reviewPlan}
							{#each splitParagraphs(displayWeek.reviewPlan) as para, i (i)}
								<p>{para}</p>
							{/each}
						{/if}
					</section>
				{/if}
			</div>

			<div class="results-heading">
				<h2 id="results">Results</h2>
				<div class="results-actions">
					{#if canEditDoc}
						<button
							type="button"
							class="tonal-btn"
							class:is-active={metricsEditorOpen}
							aria-expanded={metricsEditorOpen}
							onclick={() => (metricsEditorOpen = !metricsEditorOpen)}
						>
							<Icon name="sliders" size={17} />
							<span>{metricsEditorOpen ? 'Done' : 'Metrics'}</span>
						</button>
					{/if}
				</div>
			</div>

			{#if liveMetrics.every((m) => m.value == null)}
				<p class="awaiting">No readings yet.</p>
			{/if}

			<div class="cards" role="group" aria-label="Daily measurements">
				{#each liveMetrics as metric, idx (metric.key)}
					<MetricCard
						{metric}
						prior={priorMetrics.find((p) => p.key === metric.key)}
						days={displayJournal.data.days}
						secondary={idx > 0}
					/>
				{/each}
			</div>

			{#if canEditDoc && metricsEditorOpen}
				{#snippet measureChip(key: string, selected: boolean, disabled: boolean, onToggle: () => void)}
					{@const def = pickerMeasures[key]?.def ?? availableMeasures[key]?.def}
					<button
						type="button"
						class="filter-chip"
						class:is-selected={selected}
						aria-pressed={selected}
						{disabled}
						onclick={onToggle}
					>
						{#if selected}<Icon name="check" size={14} />{/if}
						<span>{def?.name ?? key}{#if def?.unit} ({def.unit}){/if}</span>
					</button>
				{/snippet}
				<section class="metrics-editor" aria-label="Metrics editor">
					<div class="measure-picker" role="group" aria-label="Tracked measures">
						<span class="picker-label">Results metrics</span>
						{#each availableMeasureKeys as key (key)}
							{@const selected = draft.metrics.some((m) => m.key === key)}
							{@render measureChip(key, selected, selected && draft.metrics.length <= 1, () => toggleMeasure(key))}
						{/each}
						<button
							type="button"
							class="filter-chip custom-metric-btn"
							onclick={addCustomMetric}
						>
							<Icon name="plus" size={14} />
							<span>Custom formula</span>
						</button>
					</div>

					{#if pickerMeasureKeys.length > 0}
						{@const activeHighlighted = draft.highlightedMetrics.length > 0 ? draft.highlightedMetrics : draft.metrics.map((m) => m.key)}
						{@const activeAllData = draft.allDataMetrics.length > 0 ? draft.allDataMetrics : [...new Set([...draft.metrics.map((m) => m.key), ...activeHighlighted])]}
						<div class="measure-picker" role="group" aria-label="Highlighted data metrics">
							<span class="picker-label">Highlighted data</span>
							{#each pickerMeasureKeys as key (key)}
								{@const selected = activeHighlighted.includes(key)}
								{@render measureChip(key, selected, selected && activeHighlighted.length <= 1, () => toggleHighlightedMeasure(key))}
							{/each}
						</div>

						<div class="measure-picker" role="group" aria-label="All data metrics">
							<span class="picker-label">All data</span>
							{#each pickerMeasureKeys as key (key)}
								{@const selected = activeAllData.includes(key)}
								{@render measureChip(key, selected, selected && activeAllData.length <= 1, () => toggleAllDataMeasure(key))}
							{/each}
						</div>
					{/if}

					<div class="metric-blocks">
						{#each draft.metrics as m, mi (m.key)}
							{@const def = availableMeasures[m.key]?.def ?? journal.data.measures[m.key]}
							{@const displayName = m.name.trim() || def?.name || m.key}
							{@const hasFormula = m.formula.trim().length > 0}
							{@const evalRes = formulaEvals[m.key]}
							<div class="metric-block">
								<div class="metric-block-head">
									<div class="metric-block-title-wrap">
										<input
											class="metric-name-input"
											type="text"
											aria-label="Metric name for {m.key}"
											placeholder="Metric name"
											bind:value={m.name}
										/>
										<input
											class="unit-input"
											type="text"
											aria-label="{displayName} unit"
											placeholder="unit"
											title="Unit (e.g. s, h, %, bpm)"
											bind:value={m.unit}
										/>
									</div>

									<div class="metric-config-controls">
										<SegmentedControl
											items={SCOPE_SEGMENTS}
											value={m.scope}
											label="{displayName} scope"
											size="xs"
											inline
											onchange={(next) => setMetricScope(mi, next as MetricScope)}
										/>

										<Select
											value={m.summary}
											label="{displayName} summary"
											size="compact"
											surface="card"
											menuMinWidth={152}
											options={summaryOptionsFor(m.scope)}
											onchange={(next) => (m.summary = next as SummaryKind)}
										/>

										{#if m.scope === 'daily'}
											<Select
												value={m.chart}
												label="{displayName} chart"
												size="compact"
												surface="card"
												menuMinWidth={144}
												options={CHART_OPTIONS}
												onchange={(next) => (m.chart = next as ChartKind)}
											/>
										{/if}

										{#if draft.metrics.length > 1}
											<button
												type="button"
												class="metric-remove-btn"
												aria-label="Remove {displayName}"
												title="Remove metric"
												onclick={() => removeMetric(m.key)}
											>
												<Icon name="x" size={16} />
											</button>
										{/if}
									</div>
								</div>

								<div class="formula-row">
									<div class="formula-input-wrap" class:has-error={Boolean(hasFormula && evalRes?.error)}>
										<span class="fx-badge" aria-hidden="true">fx</span>
										<input
											class="formula-input"
											type="text"
											spellcheck="false"
											autocomplete="off"
											aria-label="{displayName} formula"
											placeholder='Optional formula, e.g. net_time("time_entries") or count("observations")'
											bind:value={m.formula}
										/>
										{#if hasFormula}
											{#if evalRes?.error}
												<span class="formula-status is-error" title={evalRes.error}>Error</span>
											{:else if formulaEvaluating && !evalRes}
												<span class="formula-status">…</span>
											{:else if evalRes}
												<span class="formula-status is-ok tabular">
													= {formatValue(evalRes.value, { unit: m.unit.trim() })}
												</span>
											{/if}
										{/if}
										<div class="formula-bar-actions">
											<button
												type="button"
												class="formula-help-btn"
												class:is-active={formulaHelpKey === m.key}
												aria-expanded={formulaHelpKey === m.key}
												aria-label="Toggle formula helper for {displayName}"
												onclick={() => (formulaHelpKey = formulaHelpKey === m.key ? null : m.key)}
											>
												Functions
											</button>
											<button
												type="button"
												class="formula-icon-btn"
												aria-label="Formula help"
												title="Formula help"
												onclick={() => openFormulaHelp(m)}
											>
												<Icon name="help" size={16} />
											</button>
											<button
												type="button"
												class="formula-icon-btn"
												aria-label="Copy formula instructions for agent"
												title="Copy formula instructions for agent"
												onclick={() => void handleCopyFormulaInstructions(m)}
											>
												<Icon name="copy" size={16} />
											</button>
										</div>
									</div>

									{#if hasFormula && evalRes?.error}
										<p class="formula-error-msg" role="alert">{evalRes.error}</p>
									{/if}

									{#if formulaHelpKey === m.key}
										<div class="formula-helper">
											<div class="helper-row">
												<span class="helper-label">Functions</span>
												<div class="helper-chips">
													{#each FORMULA_SNIPPETS as item (item.label)}
														<button
															type="button"
															class="helper-chip"
															title={item.description}
															onclick={() => insertFormulaText(mi, item.snippet)}
														>
															<code>{item.label}</code>
														</button>
													{/each}
												</div>
											</div>
											{#if availableMeasureKeys.length > 0}
												<div class="helper-row">
													<span class="helper-label">Sources</span>
													<div class="helper-chips">
														{#each availableMeasureKeys as srcKey (srcKey)}
															<button
																type="button"
																class="helper-chip is-source"
																title="Insert &quot;{srcKey}&quot;"
																onclick={() => insertFormulaSource(mi, srcKey)}
															>
																<span>{availableMeasures[srcKey]?.def.name ?? srcKey}</span>
																<code>{srcKey}</code>
															</button>
														{/each}
													</div>
												</div>
											{/if}
										</div>
									{/if}
								</div>

								<div class="target-bar">
									<span class="target-bar-label">Target</span>
									{#if m.scope === 'daily'}
										<SegmentedControl
											items={SCOPE_SEGMENTS}
											value={m.targetMode}
											label="{displayName} target period"
											size="xs"
											inline
											onchange={(next) => (m.targetMode = next as MetricScope)}
										/>
									{:else}
										<span class="unit-chip">Weekly</span>
									{/if}

									<Select
										value={m.targetOp}
										label="{displayName} target comparison"
										size="compact"
										surface="card"
										menuMinWidth={152}
										options={TARGET_OP_OPTIONS}
										onchange={(next) => (m.targetOp = next as TargetOp)}
									/>

									{#if m.scope === 'daily' && m.targetMode === 'daily'}
										<input
											class="target-input tabular"
											type="text"
											placeholder={m.unit.trim() === 's' ? 'e.g. 6h or 7 values' : '1 or 7 values'}
											aria-label="{displayName} daily target"
											bind:value={m.dailyTarget}
										/>
									{:else}
										<input
											class="target-input tabular"
											type="text"
											placeholder={m.unit.trim() === 's' ? 'e.g. 36h or 129600' : 'Weekly target'}
											aria-label="{displayName} weekly target"
											bind:value={m.target}
										/>
									{/if}
								</div>

								{#if m.scope === 'weekly'}
									<div class="weekly-reading-row">
										<span class="day-label">Weekly reading</span>
										{#if hasFormula}
											<div class="weekly-computed tabular">
												{evalRes && !evalRes.error ? formatValue(evalRes.value, { unit: m.unit.trim() }) : '—'}
												<span class="computed-tag">from formula</span>
											</div>
										{:else}
											<input
												class="weekly-value-input tabular"
												type="text"
												inputmode="decimal"
												placeholder={m.unit.trim() === 's' ? 'e.g. 36h or —' : '—'}
												aria-label="{displayName} weekly value"
												bind:value={m.value}
											/>
										{/if}
									</div>
								{:else}
									<div class="days-grid">
										{#each journal.data.days as dayLabel, di (di)}
											{#if hasFormula}
												{@const computedDay = evalRes && !evalRes.error ? (evalRes.values?.[di] ?? null) : null}
												<div class="day-cell is-computed">
													<span class="day-label">{dayLabel}</span>
													<span class="day-computed tabular">
														{formatValue(computedDay, { unit: m.unit.trim() })}
													</span>
												</div>
											{:else}
												<label class="day-cell">
													<span class="day-label">{dayLabel}</span>
													<input
														class="tabular"
														type="text"
														inputmode="decimal"
														placeholder="—"
														aria-label="{displayName} {dayLabel}"
														bind:value={draft.metrics[mi].values[di]}
													/>
												</label>
											{/if}
										{/each}
									</div>
								{/if}
							</div>
						{/each}
					</div>
				</section>
			{/if}

			{#if !isNewDraft && timeline}
				<div id="observations">
					<HighlightedDataTable
						{timeline}
						onOpenCell={(cell) => openCell(cell)}
						onEditMetrics={canEditDoc ? () => void openMetricsPicker() : undefined}
					/>

					<div class="paper-row">
						<section class="reading">
							<h2 id="discussion-heading" tabindex="-1">Discussion</h2>
							{#if canEditDoc}
								<textarea
									id="discussion"
									class="wysiwyg-input wysiwyg-body"
									rows="2"
									aria-label="Discussion"
									placeholder="Write what happened…"
									bind:value={draft.discussion}
									use:autosize={draft.discussion}
								></textarea>
							{:else if showInlineDiff && prevText && (prevText.discussion ?? '').trim() !== (displayWeek?.discussion ?? '').trim()}
								<p id="discussion" class="diff-prose">{@render inlineDiff(displayWeek?.discussion ?? '', prevText.discussion ?? '')}</p>
							{:else if displayWeek}
								{#each splitParagraphs(displayWeek.discussion || 'Review pending.') as para, i (i)}
									<p id={i === 0 ? 'discussion' : undefined}>{para}</p>
								{/each}
							{/if}
						</section>
						{#if canEditDoc || displayWeek?.limitations || (showInlineDiff && prevText?.limitations)}
							<section class="reading">
								<h2>Limitations</h2>
								{#if canEditDoc}
									<textarea
										class="wysiwyg-input wysiwyg-body"
										rows="2"
										aria-label="Limitations"
										placeholder="Limitations…"
										bind:value={draft.limitations}
										use:autosize={draft.limitations}
									></textarea>
								{:else if showInlineDiff && prevText && (prevText.limitations ?? '').trim() !== (displayWeek?.limitations ?? '').trim()}
									<p class="diff-prose">{@render inlineDiff(displayWeek?.limitations ?? '', prevText.limitations ?? '')}</p>
								{:else if displayWeek?.limitations}
									{#each splitParagraphs(displayWeek.limitations) as para, i (i)}
										<p>{para}</p>
									{/each}
								{/if}
							</section>
						{/if}
					</div>

					{#if week}
						<WeekTimelineTable
							{timeline}
							onOpenEntry={(cell, idx) => openCell(cell, idx)}
							onEditMetrics={canEditDoc ? () => void openMetricsPicker() : undefined}
						/>
					{/if}
				</div>
			{:else if isNewDraft}
				<div class="paper-row">
					<section class="reading">
						<h2>Discussion</h2>
						<textarea
							id="discussion"
							class="wysiwyg-input wysiwyg-body"
							rows="2"
							aria-label="Discussion"
							placeholder="Write what happened…"
							bind:value={draft.discussion}
							use:autosize={draft.discussion}
						></textarea>
					</section>
					<section class="reading">
						<h2>Limitations</h2>
						<textarea
							class="wysiwyg-input wysiwyg-body"
							rows="2"
							aria-label="Limitations"
							placeholder="Limitations…"
							bind:value={draft.limitations}
							use:autosize={draft.limitations}
						></textarea>
					</section>
				</div>
			{/if}

			{#if !isNewDraft && (previousWeek || nextWeek)}
				<nav class="week-nav" aria-label="Other weeks">
					{#if previousWeek}
						<a
							id="previous"
							class="nav-pill"
							href="/{previousWeek.id}/"
							onclick={(e) => followWeek(e, previousWeek.id)}
						>
							<Icon name="arrow-left" size={18} />
							<span>Previous week</span>
						</a>
					{/if}
					{#if nextWeek}
						<a
							id="next"
							class="nav-pill next"
							href="/{nextWeek.id}/"
							onclick={(e) => followWeek(e, nextWeek.id)}
						>
							<span>Next week</span>
							<Icon name="arrow-right" size={18} />
						</a>
					{/if}
				</nav>
			{/if}
		</article>

		<FloatingSaveBar
			visible={isDirty}
			{saving}
			saveLabel={isNewDraft ? 'Create' : 'Save'}
			discardLabel="Discard"
			statusLabel={isNewDraft ? `New · ${normalizedDraftWeekId || 'draft'}` : 'Unsaved changes'}
			error={errorMsg}
			onSave={() => void handleSave()}
			onDiscard={handleDiscard}
		/>
	{:else}
		<div class="missing-week">
			<h1>Not found</h1>
			<p>Nothing found for <code>{weekId}</code>.</p>
			<div class="study-actions">
				<a class="action-btn primary" href="/" onclick={(e) => followWeek(e, null)}>
					Back
				</a>
				{#if appStore.canEdit && onNewWeek && isWeekId(weekId)}
					<button type="button" class="action-btn tinted" onclick={() => onNewWeek?.(weekId)}>
						<Icon name="plus" size={18} />
						<span>Create {weekId}</span>
					</button>
				{/if}
			</div>
		</div>
	{/if}
</div>

<SiteFooter email={journal.data.email} />

<ObservationDialog state={dialog} onClose={() => (dialog = null)} />

<ConfirmSheet
	bind:this={exitSheet}
	guardId="hypothesis"
	active={isDirty}
	title={isNewDraft ? 'Leave unsaved hypothesis?' : 'Unsaved hypothesis changes'}
	message={isNewDraft
		? 'This hypothesis draft has not been saved yet. Discard and leave?'
		: 'You have unsaved changes to this hypothesis. Discard and leave?'}
	dirty={true}
/>

<style>
	.week-page {
		width: min(var(--paper-max-w), 100%);
		min-width: 0;
		margin: 0 auto;
		padding: 24px 20px 40px;
		color: var(--text-primary);
	}

	@container journal (min-width: 600px) {
		.week-page {
			padding: 32px clamp(24px, 4cqi, 48px) 56px;
		}
	}

	.back-nav {
		display: flex;
		align-items: center;
		justify-content: space-between;
		flex-wrap: wrap;
		gap: 10px 12px;
		margin-bottom: 24px;
	}

	.back-link {
		display: inline-flex;
		align-items: center;
		gap: 8px;
		min-height: var(--btn-h-sm);
		padding: 0 16px 0 12px;
		border-radius: var(--radius-pill);
		background: var(--bg-card);
		color: var(--text-secondary);
		font-size: 0.9375rem;
		font-weight: 540;
		text-decoration: none;
		transition:
			background var(--motion-effect-fast),
			color var(--motion-effect-fast),
			border-radius var(--motion-shape),
			transform var(--motion-spatial-fast);
	}

	.back-link:hover {
		background: var(--bg-card-hover);
		color: var(--text-primary);
	}

	.back-link:active {
		background: var(--bg-card-active);
		border-radius: var(--radius-btn-pressed-xs);
		transform: scale(0.97);
	}

	.manage-bar {
		display: inline-flex;
		align-items: center;
		flex-wrap: wrap;
		gap: 6px;
	}

	.delete-confirm {
		display: inline-flex;
		align-items: center;
		gap: 6px;
	}

	.nav-chip {
		display: inline-flex;
		align-items: center;
		justify-content: center;
		gap: 6px;
		min-height: var(--btn-h-sm);
		padding: 0 16px;
		border: 0;
		border-radius: var(--radius-pill);
		font: inherit;
		font-size: 0.875rem;
		font-weight: 560;
		cursor: pointer;
		transition:
			background var(--motion-effect-fast),
			color var(--motion-effect-fast),
			border-radius var(--motion-shape),
			transform var(--motion-spatial-fast);
	}

	.nav-chip:active:not(:disabled) {
		border-radius: var(--radius-btn-pressed-xs);
		transform: scale(0.96);
	}

	.nav-chip.icon-chip {
		width: var(--btn-h-sm);
		padding: 0;
	}

	.nav-chip.tonal {
		background: var(--tonal-bg);
		color: var(--tonal-fg);
	}

	.nav-chip.tonal:hover:not(:disabled) {
		background: var(--tonal-bg-hover);
	}

	.nav-chip.subtle {
		background: var(--bg-card);
		color: var(--text-secondary);
	}

	.nav-chip.subtle:hover:not(:disabled) {
		background: var(--bg-card-hover);
		color: var(--text-primary);
	}

	.nav-chip.danger {
		background: var(--md-sys-color-error-container);
		color: var(--md-sys-color-on-error-container);
	}

	.nav-chip.danger:hover:not(:disabled) {
		background: var(--tone-danger-bg-hover);
	}

	.period,
	.week-meta {
		display: flex;
		align-items: center;
		flex-wrap: wrap;
		gap: 8px 14px;
	}

	.period {
		column-gap: 16px;
		font-size: clamp(0.875rem, 2.5cqi, 1.0625rem);
	}

	#week-label {
		color: var(--osl-primary, var(--tone-accent));
		font-size: 1.06em;
		font-weight: 630;
	}

	.week-meta time,
	.draft-range {
		color: var(--text-muted);
	}

	.range-hint {
		color: var(--tone-danger);
		font-size: 0.875rem;
	}

	.week-stepper-group {
		display: inline-flex;
		align-items: center;
		gap: 2px;
		padding: 4px;
		border: 0;
		border-radius: var(--radius-pill);
		background: var(--md-sys-color-primary-container);
		color: var(--md-sys-color-on-primary-container);
		transition: background var(--motion-effect-fast);
	}

	.week-stepper-group:focus-within {
		outline: var(--focus-ring-width) solid var(--focus-ring);
		outline-offset: var(--focus-ring-offset);
	}

	.week-stepper-group.is-invalid {
		background: var(--md-sys-color-error-container);
		color: var(--md-sys-color-on-error-container);
	}

	.stepper-btn {
		display: inline-flex;
		align-items: center;
		justify-content: center;
		width: var(--btn-h-xs);
		height: var(--btn-h-xs);
		border: 0;
		border-radius: var(--radius-pill);
		background: transparent;
		color: inherit;
		cursor: pointer;
		transition:
			background var(--motion-effect-fast),
			border-radius var(--motion-shape),
			transform var(--motion-spatial-fast);
	}

	.stepper-btn:hover {
		background: color-mix(in srgb, currentColor 10%, transparent);
	}

	.stepper-btn:active {
		border-radius: var(--radius-btn-pressed-xs);
		transform: scale(0.94);
	}

	.week-id-inline {
		width: 9ch;
		min-width: 0;
		padding: 4px 4px;
		border: 0;
		background: transparent;
		color: inherit;
		font: inherit;
		font-size: 0.875rem;
		font-weight: 620;
		text-align: center;
		outline: none;
	}

	.week-id-inline:focus-visible {
		outline: none;
	}

	.existing-pill {
		display: inline-flex;
		align-items: center;
		gap: 6px;
		padding: 3px 6px 3px 12px;
		border-radius: var(--radius-pill);
		background: var(--tone-warning-bg);
		color: var(--tone-warning-on-container);
		font-size: 0.8125rem;
		font-weight: 560;
	}

	.existing-open {
		padding: 2px 10px;
		border-radius: var(--radius-pill);
		background: color-mix(in srgb, currentColor 12%, transparent);
		color: inherit;
		font-size: 0.78125rem;
		font-weight: 620;
	}

	.existing-open:hover {
		background: color-mix(in srgb, currentColor 18%, transparent);
	}

	.week-id {
		display: inline-flex;
		padding: 0;
		border: 0;
		border-radius: 12px;
		background: transparent;
		color: var(--osl-primary, var(--tone-accent));
		font: inherit;
		font-size: 0.8125rem;
		font-weight: 580;
		font-variant-numeric: tabular-nums;
		cursor: pointer;
	}

	.week-id:hover > span {
		background: var(--tone-accent-bg-hover);
	}

	.week-id > span,
	.week-id-static {
		display: inline-flex;
		align-items: center;
		gap: 4px;
		min-height: 32px;
		padding: 4px 10px;
		border-radius: 12px;
		background: var(--md-sys-color-primary-container, var(--tone-accent-surface));
		color: var(--md-sys-color-on-primary-container, var(--tone-accent-on-container));
		font-size: 0.8125rem;
		font-weight: 580;
		font-variant-numeric: tabular-nums;
	}

	.copy-ico {
		display: none;
	}

	.week-id:hover .copy-ico,
	.week-id:focus-visible .copy-ico {
		display: inline-flex;
	}

	:global(.week-versions-bar) {
		margin-top: 12px;
	}

	.diff-prose {
		white-space: pre-wrap;
	}

	.diff-del {
		background: var(--tone-danger-bg);
		color: var(--tone-danger-on-container);
		text-decoration: line-through;
		border-radius: 4px;
		padding: 0 3px;
	}

	.diff-add {
		background: var(--tone-success-bg);
		color: var(--tone-success-on-container);
		text-decoration: none;
		border-radius: 4px;
		padding: 0 3px;
	}

	h1,
	.editable-heading {
		margin: 16px 0 0;
		max-width: 26ch;
		font-size: clamp(1.75rem, 1.25rem + 3cqi, 3.75rem);
		font-weight: 600;
		line-height: 1.1;
		letter-spacing: -0.035em;
		text-wrap: balance;
		user-select: text;
	}

	h1.long,
	.editable-heading.long {
		font-size: clamp(1.625rem, 1.15rem + 2cqi, 2.85rem);
		max-width: 42ch;
		line-height: 1.18;
	}

	.editable-heading {
		max-width: none;
	}

	h2 {
		margin: 0 0 12px;
		font-size: clamp(1.45rem, 1.2rem + 1.2cqi, 2rem);
		font-weight: 600;
		line-height: 1.2;
		letter-spacing: -0.025em;
	}

	/* Seamless WYSIWYG inline editable fields */
	.wysiwyg-input {
		display: block;
		width: 100%;
		margin-inline: -10px;
		width: calc(100% + 20px);
		padding: 4px 10px;
		border: 0;
		border-radius: var(--radius-sm);
		background: transparent;
		color: inherit;
		font: inherit;
		letter-spacing: inherit;
		line-height: inherit;
		resize: none;
		overflow: hidden;
		transition:
			background var(--motion-effect-fast),
			box-shadow var(--motion-effect-fast),
			border-radius var(--motion-shape);
	}

	.wysiwyg-input::placeholder {
		color: var(--text-faint);
		font-weight: 450;
	}

	.wysiwyg-input:hover {
		background: var(--state-hover);
	}

	.wysiwyg-input:focus {
		outline: none;
		background: var(--bg-card);
		border-radius: var(--radius-md);
		box-shadow: inset 0 0 0 2px var(--md-sys-color-primary);
	}

	.wysiwyg-title {
		max-width: calc(26ch + 20px);
	}

	.editable-heading.long .wysiwyg-title {
		max-width: calc(42ch + 20px);
	}

	.prediction {
		margin: 18px 0 0;
		max-width: 60ch;
		font-size: clamp(1rem, 0.92rem + 0.5cqi, 1.375rem);
		line-height: 1.5;
		color: var(--text-secondary);
		white-space: pre-line;
		user-select: text;
	}

	textarea.prediction {
		margin: 14px -10px 0;
		max-width: calc(60ch + 20px);
	}

	.wysiwyg-body {
		font-size: clamp(1.02rem, 0.98rem + 0.2cqi, 1.125rem);
		line-height: 1.62;
		color: var(--text-secondary);
	}

	.study-actions {
		display: flex;
		flex-wrap: wrap;
		gap: 10px;
		margin-top: 22px;
	}

	.action-btn {
		display: inline-flex;
		align-items: center;
		justify-content: center;
		gap: 8px;
		min-height: var(--btn-h-md);
		padding: 0 24px;
		border: 0;
		border-radius: var(--radius-pill);
		font: inherit;
		font-size: 0.96875rem;
		font-weight: 580;
		text-decoration: none;
		cursor: pointer;
		transition:
			background var(--motion-effect-fast),
			border-radius var(--motion-shape),
			transform var(--motion-spatial-fast);
	}

	.action-btn:active {
		border-radius: var(--radius-btn-pressed-md);
		transform: scale(0.97);
	}

	.action-btn.icon-only {
		width: var(--btn-h-md);
		padding: 0;
	}

	.action-btn.primary {
		background: var(--osl-primary, var(--btn-primary-bg));
		color: var(--osl-on-primary, var(--btn-primary-fg));
	}

	.action-btn.primary:hover {
		background: var(--btn-primary-hover);
	}

	.action-btn.tinted {
		background: var(--tonal-bg);
		color: var(--tonal-fg);
	}

	.action-btn.tinted:hover {
		background: var(--tonal-bg-hover);
	}

	.paper-row {
		display: grid;
		grid-template-columns: repeat(auto-fit, minmax(min(100%, 26rem), 1fr));
		gap: 36px 48px;
		margin-block: 52px;
	}

	.reading {
		max-width: 68ch;
		min-width: 0;
		user-select: text;
	}

	.reading p {
		margin: 0;
		font-size: clamp(1.02rem, 0.98rem + 0.2cqi, 1.125rem);
		line-height: 1.62;
		color: var(--text-secondary);
		white-space: pre-line;
		text-wrap: pretty;
	}

	.reading p + p {
		margin-top: 0.8em;
	}

	.results-heading {
		display: flex;
		align-items: center;
		justify-content: space-between;
		flex-wrap: wrap;
		gap: 12px;
		margin: 40px 0 16px;
	}

	.results-heading h2 {
		margin: 0;
	}

	.results-actions {
		display: inline-flex;
		align-items: center;
		flex-wrap: wrap;
		gap: 8px;
	}

	.tonal-btn {
		display: inline-flex;
		align-items: center;
		justify-content: center;
		gap: 8px;
		height: var(--btn-h-sm);
		padding: 0 16px;
		border: 0;
		border-radius: var(--radius-pill);
		background: var(--tonal-bg);
		color: var(--tonal-fg);
		font: inherit;
		font-size: 0.9375rem;
		font-weight: 560;
		text-decoration: none;
		cursor: pointer;
		transition:
			background var(--motion-effect-fast),
			color var(--motion-effect-fast),
			border-radius var(--motion-shape),
			transform var(--motion-spatial-fast);
	}

	.tonal-btn:hover {
		background: var(--tonal-bg-hover);
	}

	.tonal-btn:active {
		border-radius: var(--radius-btn-pressed-xs);
		transform: scale(0.97);
	}

	.tonal-btn.is-active {
		background: var(--md-sys-color-primary-container);
		color: var(--md-sys-color-on-primary-container);
		border-radius: var(--radius-btn-selected-sm);
	}

	.awaiting {
		margin: 0 0 16px;
		color: var(--text-muted);
	}

	.cards {
		display: flex;
		flex-wrap: wrap;
		gap: 20px;
	}

	/* Inline M3 Expressive Metrics Editor */
	.metrics-editor {
		margin-top: 20px;
		padding: 24px;
		border-radius: var(--radius-xl);
		background: var(--bg-card);
		display: flex;
		flex-direction: column;
		gap: 20px;
		animation: metrics-reveal var(--motion-spatial-fast);
	}

	@keyframes metrics-reveal {
		from {
			opacity: 0;
			transform: translateY(-6px);
		}
		to {
			opacity: 1;
			transform: translateY(0);
		}
	}

	.measure-picker {
		display: flex;
		align-items: center;
		flex-wrap: wrap;
		gap: 8px;
	}

	.picker-label {
		font-size: 0.8125rem;
		font-weight: 600;
		color: var(--text-muted);
		margin-right: 4px;
	}

	.filter-chip {
		display: inline-flex;
		align-items: center;
		gap: 6px;
		min-height: var(--btn-h-sm);
		padding: 0 16px;
		border: 0;
		border-radius: var(--radius-pill);
		background: var(--bg-surface);
		color: var(--text-secondary);
		font: inherit;
		font-size: 0.875rem;
		font-weight: 560;
		cursor: pointer;
		transition:
			background var(--motion-effect-fast),
			color var(--motion-effect-fast),
			border-radius var(--motion-shape),
			transform var(--motion-spatial-fast);
	}

	.filter-chip:hover:not(:disabled) {
		background: var(--bg-hover);
		color: var(--text-primary);
	}

	.filter-chip:active:not(:disabled) {
		border-radius: var(--radius-btn-pressed-xs);
		transform: scale(0.97);
	}

	.filter-chip.is-selected {
		border-radius: var(--radius-btn-selected-sm);
		background: var(--tonal-bg);
		color: var(--tonal-fg);
	}

	.filter-chip.custom-metric-btn {
		background: var(--md-sys-color-primary-container);
		color: var(--md-sys-color-on-primary-container);
	}

	.filter-chip.custom-metric-btn:hover {
		background: var(--tone-accent-bg-hover, var(--md-sys-color-primary-container));
	}

	.metric-blocks {
		display: flex;
		flex-direction: column;
		gap: 16px;
	}

	.metric-block {
		padding: 18px 20px;
		border-radius: var(--radius-lg);
		background: var(--bg-surface);
		display: flex;
		flex-direction: column;
		gap: 12px;
	}

	.metric-block-head {
		display: flex;
		align-items: center;
		justify-content: space-between;
		flex-wrap: wrap;
		gap: 10px 14px;
	}

	.metric-block-title-wrap {
		display: inline-flex;
		align-items: center;
		gap: 8px;
		flex: 1 1 13rem;
		min-width: 0;
	}

	.metric-name-input {
		flex: 1 1 9rem;
		min-width: 0;
		height: var(--btn-h-sm);
		padding: 0 14px;
		border: 0;
		border-radius: var(--radius-md);
		background: var(--bg-card);
		color: var(--text-primary);
		font: inherit;
		font-size: 0.96875rem;
		font-weight: 600;
		transition: background var(--motion-effect-fast);
	}

	.metric-name-input:hover:not(:focus) {
		background: var(--bg-card-hover);
	}

	.metric-name-input:focus,
	.metric-name-input:focus-visible {
		outline: var(--focus-ring-width) solid var(--focus-ring);
		outline-offset: var(--focus-ring-inset-offset);
	}

	.unit-input {
		width: 4.5rem;
		height: var(--btn-h-xs);
		padding: 0 10px;
		border: 0;
		border-radius: var(--radius-pill);
		background: var(--bg-control);
		color: var(--text-secondary);
		font: inherit;
		font-size: 0.8125rem;
		font-weight: 580;
		text-align: center;
		transition: background var(--motion-effect-fast), color var(--motion-effect-fast);
	}

	.unit-input:hover:not(:focus) {
		background: var(--bg-hover);
		color: var(--text-primary);
	}

	.unit-input:focus,
	.unit-input:focus-visible {
		outline: var(--focus-ring-width) solid var(--focus-ring);
		outline-offset: var(--focus-ring-inset-offset);
		color: var(--text-primary);
	}

	.metric-config-controls {
		display: inline-flex;
		align-items: center;
		flex-wrap: wrap;
		gap: 8px;
	}

	.metric-remove-btn {
		display: inline-flex;
		align-items: center;
		justify-content: center;
		width: var(--btn-h-xs);
		height: var(--btn-h-xs);
		border: 0;
		border-radius: var(--radius-pill);
		background: var(--bg-card);
		color: var(--text-muted);
		cursor: pointer;
		transition:
			background var(--motion-effect-fast),
			color var(--motion-effect-fast),
			border-radius var(--motion-shape),
			transform var(--motion-spatial-fast);
	}

	.metric-remove-btn:hover {
		background: var(--md-sys-color-error-container);
		color: var(--md-sys-color-on-error-container);
	}

	.metric-remove-btn:active {
		border-radius: var(--radius-btn-pressed-xs);
		transform: scale(0.95);
	}

	.formula-row {
		display: flex;
		flex-direction: column;
		gap: 10px;
	}

	.formula-input-wrap {
		display: flex;
		align-items: center;
		gap: 8px;
		min-height: var(--btn-h-sm);
		padding: 4px 6px 4px 10px;
		border: 0;
		border-radius: var(--radius-pill);
		background: var(--bg-card);
		transition:
			background var(--motion-effect-fast),
			color var(--motion-effect-fast);
	}

	.formula-input-wrap:hover:not(:focus-within) {
		background: var(--bg-card-hover);
	}

	.formula-input-wrap:focus-within {
		outline: var(--focus-ring-width) solid var(--focus-ring);
		outline-offset: var(--focus-ring-inset-offset);
	}

	.formula-input-wrap.has-error {
		background: var(--md-sys-color-error-container);
		color: var(--md-sys-color-on-error-container);
	}

	.fx-badge {
		flex: none;
		display: inline-flex;
		align-items: center;
		justify-content: center;
		height: 24px;
		padding: 0 9px;
		border-radius: var(--radius-pill);
		background: var(--tonal-bg);
		color: var(--tonal-fg);
		font-family: var(--font-mono);
		font-size: 0.78rem;
		font-weight: 700;
		font-style: italic;
	}

	.formula-input {
		flex: 1 1 auto;
		min-width: 0;
		height: var(--btn-h-xs);
		padding: 0 4px;
		border: 0;
		background: transparent;
		color: inherit;
		font-family: var(--font-mono);
		font-size: 0.84rem;
		outline: none;
	}

	.formula-input:focus-visible {
		outline: none;
	}

	.formula-status {
		flex: none;
		display: inline-flex;
		align-items: center;
		min-height: 24px;
		padding: 0 10px;
		border-radius: var(--radius-pill);
		background: var(--bg-control);
		color: var(--text-muted);
		font-size: 0.78rem;
		font-weight: 600;
		white-space: nowrap;
	}

	.formula-status.is-ok {
		background: var(--md-sys-color-primary-container);
		color: var(--md-sys-color-on-primary-container);
	}

	.formula-status.is-error {
		background: var(--md-sys-color-error);
		color: var(--md-sys-color-on-error);
	}

	.formula-bar-actions {
		flex: none;
		display: inline-flex;
		align-items: center;
		gap: 4px;
	}

	.formula-help-btn {
		flex: none;
		display: inline-flex;
		align-items: center;
		justify-content: center;
		height: var(--btn-h-xs);
		padding: 0 12px;
		border: 0;
		border-radius: var(--radius-pill);
		background: var(--bg-surface);
		color: var(--text-secondary);
		font: inherit;
		font-size: 0.8125rem;
		font-weight: 560;
		cursor: pointer;
		transition:
			background var(--motion-effect-fast),
			color var(--motion-effect-fast),
			border-radius var(--motion-shape),
			transform var(--motion-spatial-fast);
	}

	.formula-help-btn:hover {
		background: var(--bg-hover);
		color: var(--text-primary);
	}

	.formula-help-btn:active {
		border-radius: var(--radius-btn-pressed-xs);
		transform: scale(0.96);
	}

	.formula-help-btn.is-active {
		border-radius: var(--radius-btn-selected-sm);
		background: var(--tonal-bg);
		color: var(--tonal-fg);
	}

	.formula-icon-btn {
		flex: none;
		display: inline-flex;
		align-items: center;
		justify-content: center;
		width: var(--btn-h-xs);
		height: var(--btn-h-xs);
		padding: 0;
		border: 0;
		border-radius: var(--radius-pill);
		background: var(--bg-surface);
		color: var(--text-secondary);
		cursor: pointer;
		transition:
			background var(--motion-effect-fast),
			color var(--motion-effect-fast),
			border-radius var(--motion-shape),
			transform var(--motion-spatial-fast);
	}

	.formula-icon-btn:hover {
		background: var(--tonal-bg);
		color: var(--tonal-fg);
	}

	.formula-icon-btn:active {
		border-radius: var(--radius-btn-pressed-xs);
		transform: scale(0.94);
	}

	.formula-error-msg {
		margin: 0;
		padding: 0 6px;
		font-size: 0.8125rem;
		color: var(--md-sys-color-error);
	}

	.formula-helper {
		padding: 14px 16px;
		border: 0;
		border-radius: var(--radius-lg);
		background: var(--bg-card);
		display: flex;
		flex-direction: column;
		gap: 10px;
	}

	.helper-row {
		display: flex;
		align-items: center;
		gap: 10px;
		flex-wrap: wrap;
	}

	.helper-label {
		font-size: 0.78rem;
		font-weight: 600;
		color: var(--text-muted);
		min-width: 4.5rem;
	}

	.helper-chips {
		display: flex;
		flex-wrap: wrap;
		gap: 6px;
		flex: 1;
	}

	.helper-chip {
		display: inline-flex;
		align-items: center;
		gap: 6px;
		min-height: var(--btn-h-xs);
		padding: 0 12px;
		border: 0;
		border-radius: var(--radius-pill);
		background: var(--bg-surface);
		color: var(--text-primary);
		font: inherit;
		font-size: 0.8125rem;
		cursor: pointer;
		transition:
			background var(--motion-effect-fast),
			color var(--motion-effect-fast),
			border-radius var(--motion-shape),
			transform var(--motion-spatial-fast);
	}

	.helper-chip:hover {
		background: var(--tonal-bg);
		color: var(--tonal-fg);
	}

	.helper-chip:active {
		border-radius: var(--radius-btn-pressed-xs);
		transform: scale(0.96);
	}

	.helper-chip code {
		font-family: var(--font-mono);
		font-size: 0.78rem;
		opacity: 0.86;
	}

	.unit-chip {
		display: inline-flex;
		align-items: center;
		height: var(--btn-h-xs);
		padding: 0 12px;
		border-radius: var(--radius-pill);
		background: var(--bg-control);
		color: var(--text-secondary);
		font-size: 0.8125rem;
		font-weight: 560;
	}

	.target-bar {
		display: flex;
		align-items: center;
		flex-wrap: wrap;
		gap: 8px;
	}

	.target-bar-label {
		font-size: 0.8125rem;
		font-weight: 600;
		color: var(--text-muted);
	}

	.target-input {
		flex: 1 1 12rem;
		min-width: 8rem;
		max-width: 24rem;
		height: var(--btn-h-xs);
		padding: 0 14px;
		border: 0;
		border-radius: var(--radius-pill);
		background: var(--bg-card);
		color: var(--text-primary);
		font: inherit;
		font-size: 0.875rem;
		transition: background var(--motion-effect-fast);
	}

	.target-input:hover:not(:focus) {
		background: var(--bg-card-hover);
	}

	.target-input:focus,
	.target-input:focus-visible {
		outline: var(--focus-ring-width) solid var(--focus-ring);
		outline-offset: var(--focus-ring-inset-offset);
	}

	.weekly-reading-row {
		display: flex;
		align-items: center;
		justify-content: space-between;
		gap: 12px;
		padding: 10px 14px;
		border: 0;
		border-radius: var(--radius-md);
		background: var(--bg-card);
	}

	.weekly-value-input {
		width: min(14rem, 55vw);
		height: var(--btn-h-xs);
		padding: 0 12px;
		border: 0;
		border-radius: var(--radius-pill);
		background: var(--bg-surface);
		color: var(--text-primary);
		font: inherit;
		font-size: 0.9375rem;
		font-weight: 580;
		text-align: right;
		transition: background var(--motion-effect-fast);
	}

	.weekly-value-input:hover:not(:focus) {
		background: var(--bg-hover);
	}

	.weekly-value-input:focus,
	.weekly-value-input:focus-visible {
		outline: var(--focus-ring-width) solid var(--focus-ring);
		outline-offset: var(--focus-ring-inset-offset);
	}

	.weekly-computed {
		display: inline-flex;
		align-items: center;
		gap: 8px;
		font-size: 1rem;
		font-weight: 600;
		color: var(--text-primary);
	}

	.computed-tag {
		font-size: 0.72rem;
		font-weight: 540;
		color: var(--text-muted);
		padding: 2px 8px;
		border-radius: var(--radius-pill);
		background: var(--bg-surface);
	}

	.day-cell.is-computed {
		opacity: 0.92;
	}

	.day-computed {
		font-size: 0.875rem;
		font-weight: 580;
		color: var(--text-primary);
		padding: 2px 4px;
	}

	.days-grid {
		display: grid;
		grid-template-columns: repeat(7, minmax(0, 1fr));
		gap: 6px;
	}

	@container journal (max-width: 519px) {
		.days-grid {
			grid-template-columns: repeat(4, minmax(0, 1fr));
		}
	}

	.day-cell {
		display: flex;
		flex-direction: column;
		align-items: center;
		gap: 4px;
		padding: 10px 6px;
		border-radius: var(--radius-md);
		background: var(--bg-card);
		border: 0;
		transition: background var(--motion-effect-fast);
	}

	.day-cell:hover:not(:focus-within) {
		background: var(--bg-card-hover);
	}

	.day-cell:focus-within {
		outline: var(--focus-ring-width) solid var(--focus-ring);
		outline-offset: var(--focus-ring-inset-offset);
	}

	.day-label {
		font-size: 0.75rem;
		font-weight: 580;
		color: var(--text-muted);
	}

	.day-cell input {
		width: 100%;
		min-width: 0;
		padding: 2px 4px;
		border: 0;
		background: transparent;
		color: var(--text-primary);
		font-size: 0.9375rem;
		font-weight: 560;
		text-align: center;
		outline: none;
	}

	.day-cell input:focus-visible {
		outline: none;
	}

	.week-nav {
		display: flex;
		flex-wrap: wrap;
		gap: 12px;
		margin-top: 40px;
	}

	.nav-pill {
		display: inline-flex;
		align-items: center;
		gap: 8px;
		height: var(--btn-h-sm);
		padding: 0 16px;
		border-radius: var(--radius-pill);
		background: var(--bg-card);
		color: var(--text-primary);
		font-size: 0.875rem;
		font-weight: 550;
		text-decoration: none;
		transition:
			background var(--motion-effect-fast),
			border-radius var(--motion-shape),
			transform var(--motion-spatial-fast);
	}

	.nav-pill:hover {
		background: var(--bg-card-hover);
	}

	.nav-pill:active {
		background: var(--bg-card-active);
		border-radius: var(--radius-btn-pressed-xs);
		transform: scale(0.97);
	}

	.nav-pill.next {
		margin-inline-start: auto;
	}

	.missing-week {
		padding: 32px 0;
	}

	.missing-week p {
		margin: 12px 0 24px;
		color: var(--text-secondary);
	}
</style>
