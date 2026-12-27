/** Share one import across prefetch and first render. Retrying never reloads
 * the whole app, so a failed chunk cannot discard an edit or a recording. */
export function lazyView<T>(importView: () => Promise<{ default: T }>) {
	let component = $state.raw<T>();
	let failed = $state(false);
	let requested = false;

	async function load() {
		if (requested) return;
		requested = true;
		failed = false;
		try {
			component = (await importView()).default;
		} catch {
			failed = true;
		}
	}

	function retry() {
		if (!failed) return;
		requested = false;
		void load();
	}

	return {
		load, retry,
		get component() { return component; },
		get failed() { return failed; }
	};
}
