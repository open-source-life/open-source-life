import { SvelteMap } from 'svelte/reactivity';

export type ExitGuardId = 'wiki' | 'item-editor' | 'hypothesis';

export interface ExitGuard {
	isDirty: () => boolean;
	requestExit: (proceed: () => void) => void;
}

export class ExitGuards {
	private exitGuards = new SvelteMap<ExitGuardId, ExitGuard>();

	registerExitGuard(id: ExitGuardId, guard: ExitGuard): () => void {
		this.exitGuards.set(id, guard);
		return () => {
			if (this.exitGuards.get(id) === guard) {
				this.exitGuards.delete(id);
			}
		};
	}

	hasExitGuard(id?: ExitGuardId): boolean {
		return id ? this.exitGuards.has(id) : this.exitGuards.size > 0;
	}

	hasUnsavedExitGuard(): boolean {
		for (const guard of this.exitGuards.values()) {
			if (guard.isDirty()) return true;
		}
		return false;
	}

	guardExit(id: ExitGuardId, proceed: () => void): boolean {
		const guard = this.exitGuards.get(id);
		if (!guard) {
			proceed();
			return false;
		}
		guard.requestExit(proceed);
		return true;
	}

}
