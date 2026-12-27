/** Display symbols only; ISO codes remain untouched in records and aggregation keys. */

const FALLBACK_CURRENCIES = [
	'AED', 'AMD', 'ARS', 'AUD', 'AZN', 'BGN', 'BRL', 'BYN', 'CAD', 'CHF',
	'CNY', 'CZK', 'DKK', 'EUR', 'GBP', 'GEL', 'HKD', 'HUF', 'IDR', 'ILS',
	'INR', 'JPY', 'KGS', 'KRW', 'KZT', 'MDL', 'MXN', 'MYR', 'NOK', 'NZD',
	'PHP', 'PLN', 'RON', 'RSD', 'RUB', 'SAR', 'SEK', 'SGD', 'THB', 'TRY',
	'TWD', 'UAH', 'USD', 'UZS', 'VND', 'ZAR'
];

const symbols = new Map<string, string>();
const currencies: Set<string> = (() => {
	try {
		const supported = (
			Intl as typeof Intl & { supportedValuesOf?: (key: string) => string[] }
		).supportedValuesOf?.('currency');
		if (Array.isArray(supported) && supported.length > 0) {
			return new Set<string>(supported);
		}
	} catch {
		// Fallback below
	}
	return new Set<string>(FALLBACK_CURRENCIES);
})();

export function currencySymbol(code: string): string {
	const key = code.toUpperCase();
	if (!symbols.has(key)) {
		let symbol = '¤';
		try {
			symbol =
				new Intl.NumberFormat('en-US', {
					style: 'currency',
					currency: key,
					currencyDisplay: 'narrowSymbol'
				})
					.formatToParts(0)
					.find((p) => p.type === 'currency')?.value || symbol;
		} catch {
			// Unknown codes retain a neutral currency symbol.
		}
		// Some currencies have no Unicode symbol; do not fall back to alphabetic codes.
		symbols.set(key, /\p{L}/u.test(symbol) ? '¤' : symbol);
	}
	return symbols.get(key)!;
}

export function displayUnit(unit: string): string {
	const trimmed = unit.trim();
	return currencies.has(trimmed) ? currencySymbol(trimmed) : trimmed;
}

export function currencyText(text: string): string {
	return text.replace(/\b[A-Z]{3}\b/g, (code) =>
		currencies.has(code) ? currencySymbol(code) : code
	);
}

export function displayAmounts(text: string): string {
	return text.replace(
		/(\d[\d.,\s]*)([A-Z]{3})\b/g,
		(_match, amount: string, code: string) => amount + displayUnit(code)
	);
}

export function formatMoneyAmount(amount: number, currency: string): string {
	const abs = Math.abs(amount);
	const sign = amount > 0 ? '+' : amount < 0 ? '−' : '';
	const maxFrac = abs > 0 && abs < 0.01 ? 8 : 2;
	const formatted = abs.toLocaleString('en-GB', { maximumFractionDigits: maxFrac });
	return `${sign}${formatted} ${currencySymbol(currency)}`;
}

/** Formats a transaction primary label with Unicode minus, grouping, and currency symbol. */
export function formatTransactionPrimary(
	raw: string,
	money?: { amount: number; currency: string } | null
): string {
	if (money && typeof money.amount === 'number' && Number.isFinite(money.amount) && money.currency) {
		return formatMoneyAmount(money.amount, money.currency);
	}
	const trimmed = raw.trim();
	const bareMatch = trimmed.match(/^([+\-−]?)\s*(\d[\d\s,.]*?)\s*([A-Z]{3})$/);
	if (bareMatch && currencies.has(bareMatch[3])) {
		const num = Number(bareMatch[2].replace(/\s+/g, '').replace(',', '.'));
		if (Number.isFinite(num)) {
			const signed = bareMatch[1] === '-' || bareMatch[1] === '−' ? -Math.abs(num) : bareMatch[1] === '+' ? Math.abs(num) : num;
			return formatMoneyAmount(signed, bareMatch[3]);
		}
	}
	return currencyText(trimmed.replace(/^-(\d)/, '−$1'));
}
