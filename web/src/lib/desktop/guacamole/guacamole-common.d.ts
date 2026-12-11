// The parts of guacamole-common-js that GuacView uses. Apache ships no types
// for it, and this file isn't built by web/scripts/guacamole.sh.

declare namespace Guacamole {
	class Status {
		constructor(code: number, message?: string);
		code: number;
		message?: string;
		isError(): boolean;
	}

	interface Tunnel {
		onerror: ((status: Status) => void) | null;
		onstatechange: ((state: number) => void) | null;
	}

	class WebSocketTunnel implements Tunnel {
		constructor(url: string);
		onerror: ((status: Status) => void) | null;
		onstatechange: ((state: number) => void) | null;
	}

	class OutputStream {}

	class StringWriter {
		constructor(stream: OutputStream);
		sendText(text: string): void;
		sendEnd(): void;
	}

	class Display {
		getElement(): HTMLElement;
		getWidth(): number;
		getHeight(): number;
		scale(scale: number): void;
		getScale(): number;
		showCursor(shown: boolean): void;
		onresize: ((width: number, height: number) => void) | null;
	}

	class Client {
		constructor(tunnel: Tunnel);
		static State: {
			IDLE: 0;
			CONNECTING: 1;
			WAITING: 2;
			CONNECTED: 3;
			DISCONNECTING: 4;
			DISCONNECTED: 5;
		};
		getDisplay(): Display;
		connect(data?: string): void;
		disconnect(): void;
		sendKeyEvent(pressed: boolean | 0 | 1, keysym: number): void;
		sendMouseState(state: Mouse.State, applyDisplayScale?: boolean): void;
		sendSize(width: number, height: number): void;
		createClipboardStream(mimetype: string): OutputStream;
		onstatechange: ((state: number) => void) | null;
		onerror: ((status: Status) => void) | null;
		onrequired: ((parameters: string[]) => void) | null;
	}

	class Keyboard {
		constructor(element?: Element | Document);
		onkeydown: ((keysym: number) => boolean | void) | null;
		onkeyup: ((keysym: number) => void) | null;
		reset(): void;
	}

	namespace Mouse {
		class State {
			constructor(template: {
				x?: number;
				y?: number;
				left?: boolean;
				middle?: boolean;
				right?: boolean;
				up?: boolean;
				down?: boolean;
			});
			x: number;
			y: number;
			left: boolean;
			middle: boolean;
			right: boolean;
			up: boolean;
			down: boolean;
		}

		class Event {
			state: State;
		}

		interface Target {
			onEach(types: string[], listener: (e: Event) => void): void;
		}

		class Touchscreen implements Target {
			constructor(element: Element);
			onEach(types: string[], listener: (e: Event) => void): void;
		}
	}

	class Mouse implements Mouse.Target {
		constructor(element: Element);
		onEach(types: string[], listener: (e: Mouse.Event) => void): void;
	}
}

export default Guacamole;
