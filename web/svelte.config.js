import adapter from '@sveltejs/adapter-static';
import { vitePreprocess } from '@sveltejs/vite-plugin-svelte';

// Server, client, and fallback generation must share the same bootstrap ID,
// including when Vite reloads this config in a child process.
const buildVersion = process.env.OSL_BUILD_VERSION ||= Date.now().toString();

/** @type {import('@sveltejs/kit').Config} */
const config = {
	preprocess: vitePreprocess(),
	kit: {
		version: { name: buildVersion },
		// Register in the browser layout so the native Mac shell stays network-backed.
		serviceWorker: { register: false },
		adapter: adapter({
			pages: 'build',
			assets: 'build',
			fallback: 'index.html',
			precompress: false,
			strict: false
		}),
		paths: {
			relative: false
		}
	}
};

export default config;
