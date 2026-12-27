// @vitest-environment happy-dom
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { flushSync, mount, unmount } from 'svelte';
import { FIXTURE_BOOTSTRAP } from '../api/fixtures';
import type { VaultsState } from '../api/types';
import { appStore } from '../state/store.svelte';
import VaultsView from './VaultsView.svelte';

let component: ReturnType<typeof mount> | undefined;

const twoVaults: VaultsState = {
	active_id: 'default',
	vaults: [
		{ id: 'default', name: 'Main', created_at: '2026-12-27T10:00:00Z', active: true, default: true, size_bytes: 2 * 1024 * 1024 },
		{ id: 'work', name: 'Work', created_at: '2026-12-27T11:00:00Z', active: false, size_bytes: 4096 }
	]
};

const singleVault: VaultsState = {
	active_id: 'default',
	vaults: [twoVaults.vaults[0]]
};

async function settle() {
	flushSync();
	await Promise.resolve();
	await Promise.resolve();
	flushSync();
}

beforeEach(() => {
	appStore.bootstrap = { ...FIXTURE_BOOTSTRAP };
	vi.spyOn(appStore, 'notify').mockImplementation(() => {});
	vi.spyOn(appStore, 'reloadWorkspace').mockResolvedValue();
	vi.spyOn(appStore.api, 'getVaults').mockResolvedValue(twoVaults);
	vi.spyOn(appStore.api, 'createVault').mockResolvedValue({
		active_id: 'lab',
		vaults: [
			{ ...twoVaults.vaults[0], active: false },
			twoVaults.vaults[1],
			{ id: 'lab', name: 'Lab', created_at: '2026-12-27T12:00:00Z', active: true, size_bytes: 0 }
		]
	});
	vi.spyOn(appStore.api, 'activateVault').mockResolvedValue({
		active_id: 'work',
		vaults: [
			{ ...twoVaults.vaults[0], active: false },
			{ ...twoVaults.vaults[1], active: true }
		]
	});
	vi.spyOn(appStore.api, 'renameVault').mockResolvedValue({
		active_id: 'default',
		vaults: [twoVaults.vaults[0], { ...twoVaults.vaults[1], name: 'Personal' }]
	});
	vi.spyOn(appStore.api, 'deleteVault').mockResolvedValue(singleVault);
});

afterEach(async () => {
	if (component) await unmount(component);
	component = undefined;
	vi.restoreAllMocks();
	document.body.replaceChildren();
});

describe('VaultsView', () => {
	it('lists vaults, creates a new vault, switches, renames, and deletes with inline confirmation', async () => {
		const onSwitched = vi.fn();
		component = mount(VaultsView, { target: document.body, props: { onSwitched } });
		await settle();

		expect(document.body.textContent).toContain('Main');
		expect(document.body.textContent).toContain('2.0 MB');
		expect(document.body.textContent).toContain('Work');
		expect(document.body.textContent).toContain('4 KB');

		// Switch to Work vault.
		const selectButtons = document.querySelectorAll<HTMLButtonElement>('.vault-select');
		expect(selectButtons[0].disabled).toBe(true);
		expect(selectButtons[1].disabled).toBe(false);
		selectButtons[1].click();
		await vi.waitFor(() => {
			expect(onSwitched).toHaveBeenCalled();
		});
		expect(appStore.api.activateVault).toHaveBeenCalledWith('work');
		expect(appStore.reloadWorkspace).toHaveBeenCalled();

		// Rename Work vault inline.
		document.querySelector<HTMLButtonElement>('[aria-label="Rename Work"]')!.click();
		flushSync();
		const renameInput = document.querySelector<HTMLInputElement>('[aria-label="Rename Work"]')!;
		renameInput.value = 'Personal';
		renameInput.dispatchEvent(new Event('input', { bubbles: true }));
		flushSync();
		renameInput.closest('form')!.dispatchEvent(new Event('submit', { bubbles: true, cancelable: true }));
		await vi.waitFor(() => {
			expect(document.querySelector('[aria-label="Delete Personal"]')).not.toBeNull();
		});
		expect(appStore.api.renameVault).toHaveBeenCalledWith('work', 'Personal');

		// Delete Personal vault via inline M3 confirmation bar.
		document.querySelector<HTMLButtonElement>('[aria-label="Delete Personal"]')!.click();
		flushSync();
		expect(document.body.textContent).toContain('Delete "Personal"?');
		document.querySelector<HTMLButtonElement>('.vault-confirm .btn-danger')!.click();
		await vi.waitFor(() => {
			expect(appStore.api.deleteVault).toHaveBeenCalledWith('work');
		});
		// Only 1 vault left -> delete button disabled.
		await settle();
		expect(document.querySelector<HTMLButtonElement>('[aria-label="Delete Main"]')!.disabled).toBe(true);

		// Create new vault "Lab".
		const createInput = document.querySelector<HTMLInputElement>('[aria-label="New vault name"]')!;
		createInput.value = 'Lab';
		createInput.dispatchEvent(new Event('input', { bubbles: true }));
		flushSync();
		createInput.closest('form')!.dispatchEvent(new Event('submit', { bubbles: true, cancelable: true }));
		await vi.waitFor(() => {
			expect(appStore.notify).toHaveBeenCalledWith('Created & switched to "Lab"', 'success');
		});
		expect(appStore.api.createVault).toHaveBeenCalledWith('Lab', true);
	});

	it('hides vault management for non-owners', async () => {
		appStore.bootstrap = { ...FIXTURE_BOOTSTRAP, owner: false };
		component = mount(VaultsView, { target: document.body });
		await settle();
		expect(document.querySelector('.vaults-card')).toBeNull();
		expect(appStore.api.getVaults).not.toHaveBeenCalled();
	});
});
