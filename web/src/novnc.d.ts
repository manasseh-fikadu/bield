// The part of noVNC's API that Bield uses (docs/API.md in @novnc/novnc),
// which ships no types.
declare module '@novnc/novnc' {
	export interface RFBOptions {
		shared?: boolean;
		credentials?: { username?: string; password?: string; target?: string };
		repeaterID?: string;
		wsProtocols?: string[];
	}

	export interface RFBEventMap {
		connect: CustomEvent<Record<string, never>>;
		disconnect: CustomEvent<{ clean: boolean }>;
		securityfailure: CustomEvent<{ status: number; reason?: string }>;
		credentialsrequired: CustomEvent<{ types: string[] }>;
		clipboard: CustomEvent<{ text: string }>;
		desktopname: CustomEvent<{ name: string }>;
	}

	export default class RFB extends EventTarget {
		constructor(target: HTMLElement, urlOrChannel: string | WebSocket, options?: RFBOptions);
		viewOnly: boolean;
		focusOnClick: boolean;
		clipViewport: boolean;
		dragViewport: boolean;
		scaleViewport: boolean;
		resizeSession: boolean;
		showDotCursor: boolean;
		background: string;
		qualityLevel: number;
		compressionLevel: number;
		disconnect(): void;
		sendCtrlAltDel(): void;
		sendKey(keysym: number, code: string | null, down?: boolean): void;
		focus(options?: FocusOptions): void;
		blur(): void;
		clipboardPasteFrom(text: string): void;
		addEventListener<K extends keyof RFBEventMap>(
			type: K,
			listener: (ev: RFBEventMap[K]) => void,
			options?: boolean | AddEventListenerOptions
		): void;
		removeEventListener<K extends keyof RFBEventMap>(
			type: K,
			listener: (ev: RFBEventMap[K]) => void,
			options?: boolean | EventListenerOptions
		): void;
	}
}
