// What a desktop that comes as video needs besides the connection
// (video-session.ts): what the browser, the hub and bield-desktop on the
// machine say to each other, the queue that keys and the mouse go through,
// and how big the video is. The view is VideoView.svelte.

/** Message, View, Candidate and Relay in internal/screen/wire/wire.go. */
export interface VideoMessage {
	type: 'ready' | 'offer' | 'answer' | 'candidate' | 'connected' | 'input' | 'error';
	sdp?: string;
	view?: VideoSize;
	candidate?: RTCIceCandidateInit;
	width?: number;
	height?: number;
	relayed?: boolean;
	message?: string;
	relay?: { url: string; username: string; password: string };
}

/** The room there is for the video, in pixels. With 0, it's as big as the screen. */
export interface VideoSize {
	width: number;
	height: number;
	/** Have a virtual desktop take this size. */
	resize?: boolean;
}

/** What the program says on the control channel. */
export type VideoControl =
	| { type: 'cursor'; png?: string; x?: number; y?: number }
	| { type: 'screen'; width: number; height: number };

/** A key by its keysym, a move to a point from 0 to 1 over the screen, or a mouse button. */
export type InputEvent =
	| ['k', keysym: number, down: boolean]
	| ['m', x: number, y: number]
	| ['b', button: number, down: boolean];

/** The mouse buttons, as X numbers them. */
export const buttons = {
	left: 1,
	middle: 2,
	right: 3,
	up: 4,
	down: 5,
	scrollLeft: 6,
	scrollRight: 7
};

/** The most a packet takes, so it stays in one piece on a tailnet. */
const maxPacket = 1000;

/** When what isn't confirmed goes again, in ms after the last time something new did. */
const again = [15, 45, 120];
const againLater = 200;

/** The least time between two moves. */
const moveEvery = 10;

/**
 * InputQueue gets keys and the mouse to the machine over a data channel that
 * loses packets. A channel that doesn't would hold back every key after a
 * lost one for a round trip or more. So each packet has all events the
 * machine hasn't confirmed, in order, and goes again until it does. The
 * machine does each once.
 */
export class InputQueue {
	#send: ((packet: string) => void) | undefined;
	/** The events that aren't confirmed, or 0 for a move that a later one made pointless. */
	#events: (InputEvent | 0)[] = [];
	/** The number of the first of them. */
	#first = 1;
	/** How many of them went out at least once. */
	#sent = 0;
	#tries = 0;
	#timer: ReturnType<typeof setTimeout> | undefined;
	#moveTimer: ReturnType<typeof setTimeout> | undefined;
	#movedAt = -Infinity;
	#closed = false;

	/** Says where packets go. What was pushed before goes then. */
	connect(send: (packet: string) => void) {
		this.#send = send;
		if (this.#events.length > 0) {
			this.#flush();
		}
	}

	/** How many events the machine hasn't confirmed. */
	get waiting(): number {
		return this.#events.length;
	}

	push(...events: InputEvent[]) {
		if (this.#closed) {
			return;
		}
		let urgent = false;
		for (const e of events) {
			const last = this.#events.length - 1;
			if (e[0] !== 'm') {
				urgent = true;
			} else if (last >= 0 && this.#isMove(last)) {
				if (last >= this.#sent) {
					this.#events[last] = e;
					continue;
				}
				this.#events[last] = 0;
			}
			this.#events.push(e);
		}
		const wait = this.#movedAt + moveEvery - performance.now();
		if (urgent || wait <= 0) {
			this.#flush();
		} else {
			this.#moveTimer ??= setTimeout(() => this.#flush(), wait);
		}
	}

	#isMove(i: number): boolean {
		const e = this.#events[i];
		return e !== 0 && e[0] === 'm';
	}

	/** Takes the machine's answer to a packet. */
	confirm(answer: string) {
		const { n } = JSON.parse(answer) as { n: number };
		const done = n - this.#first + 1;
		if (this.#closed || done <= 0) {
			return;
		}
		this.#events.splice(0, done);
		this.#first += done;
		this.#sent = Math.max(0, this.#sent - done);
		if (this.#events.length === 0) {
			this.#stop();
		} else if (this.#sent === 0 && this.#moveTimer === undefined) {
			// There was more than one packet takes.
			this.#flush();
		}
	}

	/** Sends what's new. */
	#flush() {
		clearTimeout(this.#moveTimer);
		this.#moveTimer = undefined;
		this.#movedAt = performance.now();
		this.#tries = 0;
		this.#transmit();
	}

	#transmit() {
		clearTimeout(this.#timer);
		if (this.#events.length === 0 || !this.#send) {
			return;
		}
		let packet = '';
		let n = 0;
		for (const e of this.#events) {
			const s = JSON.stringify(e);
			if (packet.length + s.length > maxPacket) {
				break;
			}
			packet += (n > 0 ? ',' : '') + s;
			n++;
		}
		this.#sent = Math.max(this.#sent, n);
		this.#send(`{"n":${this.#first},"e":[${packet}]}`);
		const due = again[this.#tries];
		const wait = due === undefined ? againLater : due - (again[this.#tries - 1] ?? 0);
		this.#tries++;
		this.#timer = setTimeout(() => this.#transmit(), wait);
	}

	#stop() {
		clearTimeout(this.#timer);
		clearTimeout(this.#moveTimer);
		this.#moveTimer = undefined;
	}

	close() {
		this.#closed = true;
		this.#stop();
	}
}

/** A move event for a point on the video, whose box is on the page at rect. */
export function moveTo(
	x: number,
	y: number,
	rect: { left: number; top: number; width: number; height: number }
): InputEvent {
	const at = (v: number, size: number) =>
		size > 0 ? Math.round(Math.min(1, Math.max(0, v / size)) * 1e5) / 1e5 : 0;
	return ['m', at(x - rect.left, rect.width), at(y - rect.top, rect.height)];
}

/** How far a wheel turns, in pixels, to scroll one step, and how far a line is. */
const wheelStep = 50;
const wheelLine = 19;
/** The most steps one event scrolls, so that a page doesn't go on after a hard swipe. */
const wheelMost = 10;

/** Wheel turns a wheel's or touchpad's movement into X's scroll buttons, a click a step. */
export class Wheel {
	#x = 0;
	#y = 0;

	turn(e: { deltaX: number; deltaY: number; deltaMode: number }): InputEvent[] {
		const unit = e.deltaMode === 0 ? 1 : wheelLine;
		this.#x += e.deltaX * unit;
		this.#y += e.deltaY * unit;
		const x = Math.trunc(this.#x / wheelStep);
		const y = Math.trunc(this.#y / wheelStep);
		this.#x -= x * wheelStep;
		this.#y -= y * wheelStep;
		return [
			...clicks(x < 0 ? buttons.scrollLeft : buttons.scrollRight, x),
			...clicks(y < 0 ? buttons.up : buttons.down, y)
		];
	}
}

function clicks(button: number, steps: number): InputEvent[] {
	return Array.from({ length: Math.min(Math.abs(steps), wheelMost) }, () => click(button)).flat();
}

export function click(button: number): InputEvent[] {
	return [
		['b', button, true],
		['b', button, false]
	];
}

export function press(keysym: number): InputEvent[] {
	return [
		['k', keysym, true],
		['k', keysym, false]
	];
}

/** The detail of the events of noVNC's GestureHandler. */
export interface GestureDetail {
	type: 'onetap' | 'twotap' | 'threetap' | 'drag' | 'longpress' | 'twodrag' | 'pinch';
	clientX: number;
	clientY: number;
	/** How far the fingers moved, or are apart. */
	magnitudeX?: number;
	magnitudeY?: number;
}

/** How far two fingers move for one step of scrolling, and of zooming, in pixels. */
const scrollStep = 50;
const zoomStep = 75;

/** Two taps this close in time, in ms, and place, in pixels, are at the same point. */
const doubleTapTime = 1000;
const doubleTapDistance = 50;

const controlKey = 0xffe3;

/**
 * Gestures turns touches into the mouse, as noVNC does for VNC: a tap clicks,
 * a long press right-clicks, one finger drags, two scroll, and a pinch zooms
 * with Ctrl and the wheel.
 */
export class Gestures {
	#x = 0;
	#y = 0;
	#tap: { type: string; x: number; y: number; at: number } | undefined;

	/** The mouse events for a gesture event, with move for one at a point of the page. */
	turn(
		phase: string,
		g: GestureDetail,
		move: (x: number, y: number) => InputEvent,
		now: number
	): InputEvent[] {
		const at = move(g.clientX, g.clientY);
		const held = g.type === 'drag' ? buttons.left : buttons.right;
		const mx = g.magnitudeX ?? 0;
		const my = g.magnitudeY ?? 0;
		switch (g.type) {
			case 'onetap':
				return phase === 'gesturestart' ? this.#click(g, buttons.left, move, now) : [];
			case 'twotap':
				return phase === 'gesturestart' ? this.#click(g, buttons.right, move, now) : [];
			case 'threetap':
				return phase === 'gesturestart' ? this.#click(g, buttons.middle, move, now) : [];
			case 'drag':
			case 'longpress':
				if (phase === 'gesturemove') {
					return [at];
				}
				return [at, ['b', held, phase === 'gesturestart']];
			case 'twodrag':
				if (phase === 'gesturestart') {
					[this.#x, this.#y] = [mx, my];
					return [at];
				}
				return phase === 'gesturemove' ? [at, ...this.#scroll(mx, my)] : [];
			case 'pinch': {
				const apart = Math.hypot(mx, my);
				if (phase === 'gesturestart') {
					[this.#x, this.#y] = [0, apart];
					return [at];
				}
				const steps = phase === 'gesturemove' ? this.#scroll(0, apart, zoomStep) : [];
				return steps.length > 0
					? [at, ['k', controlKey, true], ...steps, ['k', controlKey, false]]
					: [];
			}
		}
	}

	/** Has the second tap of two be where the first was, since fingers miss. */
	#click(
		g: GestureDetail,
		button: number,
		move: (x: number, y: number) => InputEvent,
		now: number
	): InputEvent[] {
		const last = this.#tap;
		const again =
			last !== undefined &&
			last.type === g.type &&
			now - last.at < doubleTapTime &&
			Math.hypot(last.x - g.clientX, last.y - g.clientY) < doubleTapDistance;
		const { x, y } = again ? last : { x: g.clientX, y: g.clientY };
		this.#tap = { type: g.type, x, y, at: now };
		return [move(x, y), ...click(button)];
	}

	#scroll(x: number, y: number, step = scrollStep): InputEvent[] {
		const out: InputEvent[] = [];
		const across = Math.trunc((x - this.#x) / step);
		const down = Math.trunc((y - this.#y) / step);
		this.#x += across * step;
		this.#y += down * step;
		// The page follows the fingers, so moving them down scrolls up.
		for (let i = Math.abs(down); i > 0; i--) {
			out.push(...click(down > 0 ? buttons.up : buttons.down));
		}
		for (let i = Math.abs(across); i > 0; i--) {
			out.push(...click(across > 0 ? buttons.scrollLeft : buttons.scrollRight));
		}
		return out;
	}
}

/**
 * How big a screen shows: scaled down or up to fit in the view, or at its own
 * size.
 */
export function shownSize(
	screen: { width: number; height: number },
	view: { width: number; height: number },
	fit: boolean
): { width: number; height: number } {
	if (!screen.width || !screen.height) {
		return { width: 0, height: 0 };
	}
	const s =
		fit && view.width && view.height
			? Math.min(view.width / screen.width, view.height / screen.height)
			: 1;
	return { width: Math.round(screen.width * s), height: Math.round(screen.height * s) };
}

/**
 * The pointer's picture as a CSS cursor, smaller if the screen is shown
 * smaller, so it fits what's under it. The second is for browsers that don't
 * scale one.
 */
export function cursorStyle(
	c: { png?: string; x?: number; y?: number },
	scale: number
): [scaled: string, plain: string] {
	const url = `url("data:image/png;base64,${c.png ?? ''}")`;
	const x = c.x ?? 0;
	const y = c.y ?? 0;
	const plain = `${url} ${x} ${y}, default`;
	if (scale >= 0.9 || scale <= 0) {
		return [plain, plain];
	}
	const s = Math.max(scale, 0.25);
	return [
		`image-set(${url} ${(1 / s).toFixed(2)}x) ${Math.round(x * s)} ${Math.round(y * s)}, default`,
		plain
	];
}
