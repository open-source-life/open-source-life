import { sveltekit } from '@sveltejs/kit/vite';
import { defineConfig } from 'vitest/config';

const apiTarget = process.env.OSL_API_TARGET || 'http://127.0.0.1:8080';

export default defineConfig({
	plugins: [sveltekit()],
	// Component tests mount the client runtime in a DOM; production resolution is unchanged.
	...(process.env.VITEST ? { resolve: { conditions: ['browser'] } } : {}),
	server: {
		proxy: {
			'/api': {
				target: apiTarget,
				changeOrigin: true
			},
			'/auth': {
				target: apiTarget,
				changeOrigin: true
			}
		}
	},
	test: {
		globalSetup: ['./scripts/journal-fixtures.ts'],
		include: ['src/**/*.{test,spec}.{js,ts}']
	}
});
