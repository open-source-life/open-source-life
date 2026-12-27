import type { OslApiClient } from '../api/client';
import type { SSEInvalidation } from '../api/types';

export class EventConnection {
	private cleanup?: () => void;

	close() {
		this.cleanup?.();
		this.cleanup = undefined;
	}

	open(api: OslApiClient, cursor: string | undefined, callbacks: {
		reconnect(): void;
		invalidate(event: SSEInvalidation): void;
		reset(): void;
	}) {
		this.close();
		let disconnected = false;
		this.cleanup = api.connectEvents({
			cursor,
			onStatusChange(connected) {
				if (connected && disconnected) callbacks.reconnect();
				disconnected = !connected;
			},
			onInvalidate: callbacks.invalidate,
			onReset() {
				callbacks.reconnect();
				callbacks.reset();
			}
		});
	}
}
