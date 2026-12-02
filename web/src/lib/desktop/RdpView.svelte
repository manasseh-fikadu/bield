<!--
	A device's desktop over RDP: GNOME's Desktop Sharing, or KRdp, on Wayland.
	IronRDP, compiled to WebAssembly, speaks RDP in the browser, through a
	WebSocket to the hub, which makes the TLS connection to the desktop in its
	place. The browser signs in with the user name and password POST
	/desktop/rdp answers. Keys that type a character go as that character, so
	the desktop types what the browser's layout says. On a touch screen a tap
	clicks, a long press right-clicks and two fingers scroll.
-->
<script module lang="ts">
	type IronRdp = typeof import('./ironrdp/ironrdp_web.js');

	let loading: Promise<IronRdp> | undefined;

	/** Loads IronRDP the first time an RDP desktop opens: it's 6 MB. */
	function ironRdp(): Promise<IronRdp> {
		loading ??= import('./ironrdp/ironrdp_web.js')
			.then(async (m) => {
				await m.default();
				m.setup('WARN');
				return m;
			})
			.catch((err: unknown) => {
				loading = undefined;
				throw err;
			});
		return loading;
	}

	/** Whether the browser decodes H.264, which KRdp only sends, and GNOME sends best. */
	async function decodesH264(): Promise<boolean> {
		if (typeof VideoDecoder === 'undefined') {
			return false;
		}
		try {
			const { supported } = await VideoDecoder.isConfigSupported({ codec: 'avc1.42E01E' });
			return supported === true;
		} catch {
			return false;
		}
	}
</script>

<script lang="ts">
	import { onMount } from 'svelte';
	import { ApiError, openRdp } from '#lib/api/client.js';
	import { closedMessage, rdpURL, type DesktopStatus } from '#lib/desktop.js';
	import {
		ctrlAltDel as ctrlAltDelKeys,
		desktopPoint,
		keysFor,
		rdpButton,
		rdpFailure,
		rdpKey,
		sameKey,
		type RdpKey
	} from '#lib/rdp.js';
	import type { DesktopRDP } from '#lib/api/types.js';
	import type { DeviceEvent, IronError, Session } from './ironrdp/ironrdp_web.js';

	interface Props {
		deviceId: string;
		/** Scale the screen to fit, or show it at its own size, scrolling. */
		scale: boolean;
		onstatus: (status: DesktopStatus) => void;
	}

	let { deviceId, scale, onstatus }: Props = $props();

	let canvas: HTMLCanvasElement;
	let keyboard: HTMLTextAreaElement;
	let rdp: IronRdp | undefined;
	let session = $state.raw<Session>();
	/** Counts connections, so one that a newer one replaced keeps quiet. */
	let attempt = 0;
	let left = false;
	let hostWidth = $state(0);
	let hostHeight = $state(0);
	let width = $state(0);
	let height = $state(0);
	/** What each key held down sent, to release the same. */
	const held = new Map<string, RdpKey>();

	const shown = $derived.by(() => {
		if (!width || !height) {
			return { width: 0, height: 0 };
		}
		const s =
			scale && hostWidth && hostHeight ? Math.min(hostWidth / width, hostHeight / height) : 1;
		return { width: Math.round(width * s), height: Math.round(height * s) };
	});

	function end() {
		const s = session;
		session = undefined;
		held.clear();
		try {
			s?.shutdown();
		} catch {
			// It ended already.
		}
	}

	/** Opens a new connection, closing the one there is. */
	export async function reconnect() {
		end();
		const mine = ++attempt;
		left = false;
		onstatus({ state: 'connecting' });
		const fail = (message: string) => {
			if (attempt === mine) {
				onstatus({ state: 'failed', message });
			}
		};
		const [loaded, opened] = await Promise.allSettled([ironRdp(), openRdp(deviceId)]);
		if (attempt !== mine) {
			return;
		}
		if (loaded.status === 'rejected') {
			fail("The browser couldn't load Bield's RDP client. Reload the page to try again.");
			return;
		}
		if (opened.status === 'rejected') {
			const err = opened.reason;
			fail(err instanceof ApiError ? err.message : "Bield couldn't open the desktop.");
			return;
		}
		rdp = loaded.value;
		const creds: DesktopRDP = opened.value;
		let builder = new rdp.SessionBuilder()
			.username(creds.username)
			.password(creds.password)
			.destination(deviceId)
			.proxyAddress(rdpURL(location, deviceId))
			.authToken(creds.token)
			.webSocketProtocols(['binary'])
			.desktopSize(
				new rdp.DesktopSize(
					Math.max(640, Math.round(hostWidth)),
					Math.max(480, Math.round(hostHeight))
				)
			)
			.renderCanvas(canvas)
			.setCursorStyleCallbackContext({})
			.setCursorStyleCallback(setCursor)
			.canvasResizedCallback(() => {
				width = canvas.width;
				height = canvas.height;
			})
			// IronRDP only opens the clipboard channel, which pasting needs, with a
			// callback for the desktop's clipboard. Bield doesn't read it.
			.remoteClipboardChangedCallback(() => {})
			.forceClipboardUpdateCallback(() => {});
		if (await decodesH264()) {
			builder = builder.extension(new rdp.Extension('gfx_h264', true));
		}
		let s: Session;
		try {
			s = await builder.connect();
		} catch (err) {
			fail(failure(err));
			return;
		}
		if (attempt !== mine) {
			s.shutdown();
			return;
		}
		session = s;
		width = canvas.width;
		height = canvas.height;
		onstatus({ state: 'open' });
		canvas.focus();
		s.run().then(
			() => {
				if (attempt === mine) {
					session = undefined;
					onstatus({ state: 'closed', message: left ? 'You disconnected.' : closedMessage(true) });
				}
			},
			(err: unknown) => {
				if (attempt === mine) {
					session = undefined;
					onstatus(
						left
							? { state: 'closed', message: 'You disconnected.' }
							: { state: 'closed', message: failure(err) }
					);
				}
			}
		);
	}

	function failure(err: unknown): string {
		const e = err as Partial<IronError> | undefined;
		if (e && typeof e.kind === 'function') {
			const details = e.rdcleanpathDetails?.();
			const detail = (e.backtrace?.() ?? '').split('\n')[0];
			return rdpFailure(e.kind(), details?.httpStatusCode, detail);
		}
		return err instanceof Error ? err.message : closedMessage(false);
	}

	function setCursor(style: string, url?: string, x?: number, y?: number) {
		if (style === 'hidden') {
			canvas.style.cursor = 'none';
		} else if (style === 'url' && url && x !== undefined && y !== undefined) {
			canvas.style.cursor = `url(${url}) ${Math.round(x)} ${Math.round(y)}, default`;
		} else {
			canvas.style.cursor = 'default';
		}
	}

	export function disconnect() {
		left = true;
		end();
		onstatus({ state: 'closed', message: 'You disconnected.' });
	}

	function send(events: (r: IronRdp) => DeviceEvent[]) {
		const s = session;
		if (!s || !rdp) {
			return;
		}
		const tx = new rdp.InputTransaction();
		for (const ev of events(rdp)) {
			tx.addEvent(ev);
		}
		s.applyInputs(tx);
	}

	function press(key: RdpKey, down: boolean) {
		send((r) => [
			'scancode' in key
				? down
					? r.DeviceEvent.keyPressed(key.scancode)
					: r.DeviceEvent.keyReleased(key.scancode)
				: down
					? r.DeviceEvent.unicodePressed(key.unicode)
					: r.DeviceEvent.unicodeReleased(key.unicode)
		]);
	}

	function tap(key: RdpKey) {
		press(key, true);
		press(key, false);
	}

	export function ctrlAltDel() {
		send((r) => [
			...ctrlAltDelKeys.map((k) => r.DeviceEvent.keyPressed(k)),
			...ctrlAltDelKeys.toReversed().map((k) => r.DeviceEvent.keyReleased(k))
		]);
		canvas.focus();
	}

	/** Puts text on the desktop's clipboard, to paste there. */
	export function paste(text: string) {
		const s = session;
		if (s && rdp) {
			const data = new rdp.ClipboardData();
			data.addText('text/plain', text);
			void s.onClipboardPaste(data).catch(() => {});
		}
		canvas.focus();
	}

	/** Types text on the desktop, a character at a time, for apps that don't read the clipboard. */
	export function type(text: string) {
		for (const k of keysFor(text)) {
			tap(k);
		}
		canvas.focus();
	}

	/** Sends one key, such as Esc, by its scancode. */
	export function key(scancode: number) {
		tap({ scancode });
	}

	/** Gives the desktop the keyboard. */
	export function focus() {
		canvas.focus();
	}

	/** Brings up a phone's keyboard, whose keys go to the desktop. */
	export function showKeyboard() {
		keyboard.focus();
	}

	function onkeydown(e: KeyboardEvent) {
		if (!session || e.isComposing) {
			return;
		}
		const k = rdpKey(e);
		if (!k) {
			return;
		}
		e.preventDefault();
		const before = held.get(e.code);
		if (before && !sameKey(before, k)) {
			press(before, false);
		}
		held.set(e.code, k);
		press(k, true);
	}

	function onkeyup(e: KeyboardEvent) {
		if (!session) {
			return;
		}
		const k = held.get(e.code) ?? rdpKey(e);
		held.delete(e.code);
		if (k) {
			e.preventDefault();
			press(k, false);
		}
	}

	function onblur() {
		held.clear();
		session?.releaseAllInputs();
	}

	function point(e: { clientX: number; clientY: number }) {
		return desktopPoint(e.clientX, e.clientY, canvas.getBoundingClientRect(), { width, height });
	}

	function move(e: { clientX: number; clientY: number }) {
		const { x, y } = point(e);
		send((r) => [r.DeviceEvent.mouseMove(x, y)]);
	}

	function button(b: number, down: boolean) {
		send((r) => [
			down ? r.DeviceEvent.mouseButtonPressed(b) : r.DeviceEvent.mouseButtonReleased(b)
		]);
	}

	// Touch: one finger moves the pointer and holds the left button once it
	// moves, a tap clicks, a long press right-clicks, and two fingers scroll.
	const touches = new Map<number, { x: number; y: number }>();
	let touchHold: ReturnType<typeof setTimeout> | undefined;
	let touchStart: { x: number; y: number } | undefined;
	let touchDragging = false;
	let touchScrollY: number | undefined;

	function touchMidY() {
		let sum = 0;
		for (const t of touches.values()) {
			sum += t.y;
		}
		return sum / touches.size;
	}

	function onpointerdown(e: PointerEvent) {
		if (!session) {
			return;
		}
		canvas.focus();
		canvas.setPointerCapture(e.pointerId);
		if (e.pointerType === 'touch') {
			e.preventDefault();
			touches.set(e.pointerId, { x: e.clientX, y: e.clientY });
			clearTimeout(touchHold);
			if (touches.size === 1) {
				touchStart = { x: e.clientX, y: e.clientY };
				touchDragging = false;
				move(e);
				touchHold = setTimeout(() => {
					touchStart = undefined;
					button(2, true);
					button(2, false);
				}, 500);
			} else {
				if (touchDragging) {
					button(0, false);
				}
				touchStart = undefined;
				touchDragging = false;
				touchScrollY = touchMidY();
			}
			return;
		}
		const b = rdpButton(e.button);
		if (b !== null) {
			e.preventDefault();
			move(e);
			button(b, true);
		}
	}

	function onpointermove(e: PointerEvent) {
		if (!session) {
			return;
		}
		if (e.pointerType !== 'touch') {
			move(e);
			return;
		}
		if (!touches.has(e.pointerId)) {
			return;
		}
		touches.set(e.pointerId, { x: e.clientX, y: e.clientY });
		if (touches.size >= 2 && touchScrollY !== undefined) {
			const y = touchMidY();
			const dy = Math.round(y - touchScrollY);
			if (Math.abs(dy) >= 4) {
				touchScrollY = y;
				send((r) => [r.DeviceEvent.wheelRotations(true, dy, r.RotationUnit.Pixel)]);
			}
			return;
		}
		if (touchStart && Math.hypot(e.clientX - touchStart.x, e.clientY - touchStart.y) > 8) {
			clearTimeout(touchHold);
			touchStart = undefined;
			touchDragging = true;
			button(0, true);
		}
		move(e);
	}

	function onpointerup(e: PointerEvent) {
		if (!session) {
			return;
		}
		if (e.pointerType === 'touch') {
			if (!touches.delete(e.pointerId)) {
				return;
			}
			clearTimeout(touchHold);
			if (touchStart) {
				button(0, true);
				button(0, false);
			} else if (touchDragging) {
				button(0, false);
			}
			touchStart = undefined;
			touchDragging = false;
			if (touches.size < 2) {
				touchScrollY = undefined;
			}
			return;
		}
		const b = rdpButton(e.button);
		if (b !== null) {
			move(e);
			button(b, false);
		}
	}

	function onwheel(e: WheelEvent) {
		if (!session) {
			return;
		}
		e.preventDefault();
		const vertical = e.deltaY !== 0;
		const delta = vertical ? e.deltaY : e.deltaX;
		send((r) => [
			r.DeviceEvent.wheelRotations(
				vertical,
				-Math.round(delta),
				e.deltaMode === WheelEvent.DOM_DELTA_LINE
					? r.RotationUnit.Line
					: e.deltaMode === WheelEvent.DOM_DELTA_PAGE
						? r.RotationUnit.Page
						: r.RotationUnit.Pixel
			)
		]);
	}

	// A phone's keyboard gives text, not key codes, so the hidden textarea
	// takes it and types it, and stays empty.
	function onbeforeinput(e: InputEvent) {
		e.preventDefault();
		if (e.inputType === 'deleteContentBackward') {
			key(0x0e);
		} else if (e.inputType === 'insertLineBreak' || e.inputType === 'insertParagraph') {
			key(0x1c);
		} else if (e.data) {
			for (const k of keysFor(e.data)) {
				tap(k);
			}
		}
	}

	// Keys that make no text, such as the arrows on a tablet's keyboard.
	function onkeyboardkeydown(e: KeyboardEvent) {
		if (e.key.length > 1 && e.key !== 'Unidentified') {
			const k = rdpKey(e);
			if (k && 'scancode' in k) {
				e.preventDefault();
				tap(k);
			}
		}
	}

	onMount(() => {
		const frame = requestAnimationFrame(() => void reconnect());
		return () => {
			cancelAnimationFrame(frame);
			clearTimeout(touchHold);
			attempt++;
			end();
		};
	});
</script>

<div
	bind:clientWidth={hostWidth}
	bind:clientHeight={hostHeight}
	class={[
		'size-full',
		scale ? 'flex items-center justify-center overflow-hidden' : 'overflow-auto'
	]}
>
	<canvas
		bind:this={canvas}
		class="block touch-none outline-none select-none"
		style:width={shown.width ? `${shown.width}px` : undefined}
		style:height={shown.height ? `${shown.height}px` : undefined}
		tabindex="0"
		aria-label="The desktop"
		{onkeydown}
		{onkeyup}
		{onblur}
		{onpointerdown}
		{onpointermove}
		{onpointerup}
		{onwheel}
		onpointercancel={onpointerup}
		oncontextmenu={(e) => e.preventDefault()}
	></canvas>
</div>
<textarea
	bind:this={keyboard}
	class="pointer-events-none absolute bottom-0 left-0 size-px opacity-0"
	aria-label="Type on the desktop"
	autocapitalize="off"
	autocomplete="off"
	spellcheck="false"
	{onbeforeinput}
	onkeydown={onkeyboardkeydown}></textarea>
