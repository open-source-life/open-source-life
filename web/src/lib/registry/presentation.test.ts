import { describe, expect, it } from 'vitest';
import { FIXTURE_RECORDS, FIXTURE_STREAMS } from '../api/fixtures';
import {
	currencySymbol,
	currencyText,
	displayAmounts,
	displayUnit,
	formatMoneyAmount
} from './currency';
import { recordPresentation } from './presentation';
import { extractRecordTitle, extractRecordUnit } from './stream';

describe('currency symbols and type-aware presentation', () => {
	it('formats ISO currency codes into display symbols while preserving non-currency units', () => {
		expect(currencySymbol('RUB')).toBe('₽');
		expect(currencySymbol('USD')).toBe('$');
		expect(currencySymbol('EUR')).toBe('€');
		expect(currencySymbol('GBP')).toBe('£');
		expect(displayUnit('RUB')).toBe('₽');
		expect(displayUnit('bpm')).toBe('bpm');
		expect(displayUnit('kcal')).toBe('kcal');
		expect(currencyText('−27000 RUB · 50 USD')).toBe('−27000 ₽ · 50 $');
		expect(displayAmounts('Spent 1500 RUB on coffee')).toBe('Spent 1500 ₽ on coffee');
		expect(formatMoneyAmount(-27000, 'RUB')).toBe('−27,000 ₽');
		expect(formatMoneyAmount(50000, 'RUB')).toBe('+50,000 ₽');
	});

	it('formats ZenMoney and Bank Statements transactions cleanly with symbols and flow', () => {
		const outgoing = {
			...FIXTURE_RECORDS[0],
			id: 'record:tx-out',
			stream_id: 'archive.zenmoney',
			payload: {
				source: 'ZenMoney',
				money: { amount: -27000, currency: 'RUB' },
				presentation: {
					kind: 'transaction',
					primary: '−27000 RUB',
					secondary: 'Business · Максим К. · (Платинум)'
				}
			}
		};
		const pOut = recordPresentation(outgoing);
		expect(pOut.kind).toBe('transaction');
		expect(pOut.primary).toBe('−27,000 ₽');
		expect(pOut.secondary).toBe('Business · Максим К. · (Платинум)');
		expect(pOut.flow).toBe('out');
		expect(extractRecordTitle(outgoing, undefined)).toBe('−27,000 ₽');

		const incoming = {
			...FIXTURE_RECORDS[0],
			id: 'record:tx-in',
			stream_id: 'archive.zenmoney',
			payload: {
				source: 'ZenMoney',
				money: { amount: 125000, currency: 'RUB' },
				presentation: {
					kind: 'transaction',
					primary: '+125000 RUB',
					secondary: 'Salary'
				}
			}
		};
		const pIn = recordPresentation(incoming);
		expect(pIn.primary).toBe('+125,000 ₽');
		expect(pIn.flow).toBe('in');

		const bank = {
			...FIXTURE_RECORDS[0],
			id: 'record:bank-1',
			stream_id: 'archive.bank',
			payload: {
				source: 'Bank Statements',
				presentation: {
					kind: 'transaction',
					primary: '-1148 RUB',
					secondary: 'DODO PIZZA               MOSCOW       RUS · Кафе'
				}
			}
		};
		const pBank = recordPresentation(bank);
		expect(pBank.primary).toBe('−1,148 ₽');
		expect(pBank.secondary).toBe('DODO PIZZA MOSCOW RUS · Кафе');
		expect(pBank.flow).toBe('out');
	});

	it('resolves authored event note titles instead of falling back to raw event IDs', () => {
		const notesDef = FIXTURE_STREAMS.find((s) => s.id === 'notes')!;
		const noteEvent = {
			...FIXTURE_RECORDS[0],
			id: 'event:sa98123456',
			stream_id: 'notes',
			payload: {
				fields: { title: 'Evening video journal' },
				body: '# Evening video journal\nRecorded summary'
			},
			media: [{ id: 'm1', name: 'clip.mp4', mime: 'video/mp4', local: true, remote: false }]
		};
		expect(extractRecordTitle(noteEvent, notesDef)).toBe('Evening video journal');
		expect(extractRecordTitle(noteEvent, notesDef)).not.toContain('event:sa');

		const mediaOnlyEvent = {
			...noteEvent,
			payload: { fields: {}, body: '' }
		};
		expect(extractRecordTitle(mediaOnlyEvent, notesDef)).toBe('clip.mp4');
	});

	it('uses generic payload.presentation and currency metric units cleanly', () => {
		const webRec = {
			...FIXTURE_RECORDS[0],
			id: 'record:web-1',
			stream_id: 'archive.web',
			payload: {
				presentation: {
					kind: 'web',
					primary: 'Example Docs',
					secondary: 'Reference',
					preview: {
						url: 'https://example.com/docs',
						artwork: 'https://example.com/thumb.png'
					}
				}
			}
		};
		const pWeb = recordPresentation(webRec);
		expect(pWeb.kind).toBe('web');
		expect(pWeb.preview?.domain).toBe('example.com');
		expect(pWeb.preview?.artwork).toBe('https://example.com/thumb.png');

		const taskRec = {
			...FIXTURE_RECORDS[0],
			id: 'record:task-1',
			stream_id: 'archive.tasks',
			payload: {
				presentation: { kind: 'task', primary: 'Plan sprint' },
				status: 'done'
			}
		};
		const pTask = recordPresentation(taskRec);
		expect(pTask.kind).toBe('task');
		expect(pTask.primary).toBe('Plan sprint');
		expect(pTask.status).toBe('completed');

		const spendingRec = {
			...FIXTURE_RECORDS[0],
			payload: { value: 27000, unit: 'RUB' }
		};
		expect(extractRecordUnit(spendingRec, undefined)).toBe('₽');
	});

	it('renders live elapsed duration for running time_entries and updates with nowMs', () => {
		const running = {
			...FIXTURE_RECORDS[0],
			id: 'item:time_entries:live-1',
			stream_id: 'time_entries',
			event_time: '2026-12-27T10:00:00Z',
			end_time: null,
			payload: {
				title: 'Deep work',
				project: 'Study',
				status: 'running',
				fields: {
					title: 'Deep work',
					project: 'Study',
					start_time: '2026-12-27T10:00:00Z',
					end_time: null
				}
			}
		};
		const p1 = recordPresentation(running, undefined, Date.parse('2026-12-27T10:05:10Z'));
		expect(p1.primary).toBe('Deep work');
		expect(p1.secondary).toBe('Study · Running · 0:05:10');

		const p2 = recordPresentation(running, undefined, Date.parse('2026-12-27T10:05:15Z'));
		expect(p2.secondary).toBe('Study · Running · 0:05:15');
	});

	it('formats Gloria Willcox emotion snapshots with title and optional text note', () => {
		const moodRec = {
			...FIXTURE_RECORDS[0],
			id: 'item:mood-1',
			stream_id: 'mood',
			event_time: '2026-12-27T10:00:00Z',
			end_time: null,
			payload: {
				emotion: 'relaxed',
				core: 'peaceful',
				secondary: 'content',
				ring: 3,
				valence: 0.75,
				arousal: -0.6,
				value: 0.75,
				title: 'Relaxed',
				body: 'Morning sun',
				fields: {
					emotion: 'relaxed',
					core: 'peaceful',
					secondary: 'content',
					ring: 3,
					title: 'Relaxed',
					recorded_at: '2026-12-27T10:00:00Z'
				}
			}
		};
		const p = recordPresentation(moodRec);
		expect(p.primary).toBe('Relaxed');
		expect(p.secondary).toBe('Morning sun');
	});
});
