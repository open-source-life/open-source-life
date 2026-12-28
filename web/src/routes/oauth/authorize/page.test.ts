// @vitest-environment happy-dom
import { afterEach, describe, expect, it, vi } from 'vitest';
import { flushSync, mount, unmount } from 'svelte';
import { appStore } from '$lib/state/store.svelte';
import OAuthAuthorizePage from './+page.svelte';

let component: ReturnType<typeof mount> | undefined;

function injectConsent(payload: unknown) {
	const script = document.createElement('script');
	script.id = 'osl-oauth-consent';
	script.type = 'application/json';
	script.textContent = JSON.stringify(payload);
	document.head.appendChild(script);
}

afterEach(async () => {
	if (component) await unmount(component);
	component = undefined;
	document.head.querySelector('#osl-oauth-consent')?.remove();
	document.body.replaceChildren();
	vi.restoreAllMocks();
});

describe('OAuth Authorize page (M3 Expressive)', () => {
	it('renders existing M3 Expressive switches, surface card, pill, and buttons when authenticated', () => {
		injectConsent({
			authenticated: true,
			client_id: 'osl_client_123',
			client_name: 'ChatGPT',
			redirect_uri: 'https://chatgpt.com/connector_platform_oauth_redirect',
			redirect_host: 'chatgpt.com',
			code_challenge: 'challenge-abc',
			state: 'st-42',
			scope: 'default',
			csrf_token: 'csrf-secret',
			permissions: [
				{
					field: 'perm',
					value: 'wiki:read',
					label: 'Read Wiki & authored streams',
					description: 'Search & read your Wiki folder.',
					checked: true,
					locked: true
				},
				{
					field: 'perm',
					value: 'wiki:write',
					label: 'Write Wiki knowledge base',
					description: 'Save Memories and Documents.',
					checked: true
				},
				{
					field: 'stream',
					value: 'time_entries',
					label: 'Edit Time Entries & Timer',
					description: 'Start/stop timers and log entries.',
					checked: false
				}
			]
		});

		component = mount(OAuthAuthorizePage, { target: document.body });
		flushSync();

		expect(document.querySelector('.gate-shell .surface-card.gate-card.oauth-card')).not.toBeNull();
		expect(document.querySelector('.pill')?.textContent).toContain('chatgpt.com');

		const form = document.querySelector<HTMLFormElement>('form[method="POST"][action="/oauth/authorize"]')!;
		expect(form).not.toBeNull();
		expect(form.querySelector<HTMLInputElement>('input[name="csrf_token"]')?.value).toBe('csrf-secret');
		expect(form.querySelector<HTMLInputElement>('input[name="client_id"]')?.value).toBe('osl_client_123');
		expect(form.querySelector<HTMLInputElement>('input[name="state"]')?.value).toBe('st-42');

		const switches = [...form.querySelectorAll<HTMLInputElement>('input[role="switch"]')];
		expect(switches).toHaveLength(3);
		expect(switches[0].name).toBe('perm');
		expect(switches[0].value).toBe('wiki:read');
		expect(switches[0].checked).toBe(true);
		expect(switches[0].disabled).toBe(true);
		expect(switches[1].checked).toBe(true);
		expect(switches[2].name).toBe('stream');
		expect(switches[2].value).toBe('time_entries');
		expect(switches[2].checked).toBe(false);

		switches[2].click();
		flushSync();
		expect(switches[2].checked).toBe(true);

		const approve = form.querySelector<HTMLButtonElement>('button.btn.btn-primary[name="decision"][value="approve"]');
		const deny = form.querySelector<HTMLButtonElement>('button.btn.btn-subtle[name="decision"][value="deny"]');
		expect(approve?.textContent?.trim()).toBe('Approve');
		expect(deny?.textContent?.trim()).toBe('Deny');
	});

	it('reuses OwnerSignIn with preserved return_to when unauthenticated', () => {
		vi.spyOn(appStore, 'init').mockResolvedValue(undefined);
		appStore.ready = true;
		appStore.bootstrapError = null;
		appStore.bootstrap = {
			mode: 'hosted',
			owner: false,
			public: false,
			device_id: 'private',
			registry_version: '',
			event_cursor: '',
			capabilities: { google_auth: true, key_auth: true }
		} as unknown as typeof appStore.bootstrap;

		injectConsent({
			authenticated: false,
			client_id: 'osl_client_123',
			client_name: 'ChatGPT',
			redirect_uri: 'https://chatgpt.com/connector_platform_oauth_redirect',
			redirect_host: 'chatgpt.com',
			code_challenge: 'challenge-abc',
			state: 'st-42',
			scope: 'default',
			return_to: '/oauth/authorize?client_id=osl_client_123&state=st-42',
			sign_in_url: '/auth/login?return_to=%2Foauth%2Fauthorize%3Fclient_id%3Dosl_client_123%26state%3Dst-42'
		});

		component = mount(OAuthAuthorizePage, { target: document.body });
		flushSync();

		expect(document.body.textContent).toContain('Sign in required');
		expect(document.body.textContent).toContain('ChatGPT');
		const googleLink = document.querySelector<HTMLAnchorElement>('a.btn.btn-primary.signin-google');
		expect(googleLink?.getAttribute('href')).toBe(
			'/auth/login?return_to=%2Foauth%2Fauthorize%3Fclient_id%3Dosl_client_123%26state%3Dst-42'
		);
	});
});
