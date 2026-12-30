<!--
	A device's desktop as H.264 video over WebRTC, from bield-desktop on the
	device (see video-session.ts). It has the same methods as DesktopView, whose
	place it takes. If the video can't get here, it calls onfallback, and the
	page shows the desktop through VNC instead. The browser draws the mouse
	pointer, so it moves at once. noVNC's own code reads the keyboard and
	touches, so both views take them the same way.
-->
<script lang="ts">
	import { onMount } from 'svelte';
	import GestureHandler from 'novnc-input/gesturehandler.js';
	import Keyboard from 'novnc-input/keyboard.js';
	import {
		desktopVideoURL,
		keysymFor,
		keysymsFor,
		type DesktopQuality,
		type DesktopStatus
	} from '#lib/desktop.js';
	import { toast } from '#lib/toast.svelte.js';
	import { VideoSession } from './video-session.js';
	import {
		cursorStyle,
		Gestures,
		moveTo,
		press,
		shownSize,
		Wheel,
		type GestureDetail,
		type InputEvent as DesktopInput,
		type VideoControl,
		type VideoSize
	} from './video.js';

	interface Props {
		deviceId: string;
		/** Scale the screen to fit, or show it at its own size, scrolling. */
		scale: boolean;
		/** Ask the desktop to take the view's size, which only a virtual one does. */
		resize?: boolean;
		/** Fast sends the screen at the size it shows at, and sharp at its own. */
		quality: DesktopQuality;
		onstatus: (status: DesktopStatus) => void;
		/** How fast the video comes in, in bytes a second. */
		onrate?: (bytesPerSecond: number) => void;
		/** Whether the video goes through Bield, or straight from the device. */
		onrelayed?: (relayed: boolean) => void;
		/** Called when the desktop can't come as video, with why. */
		onfallback: (reason: string) => void;
	}

	let {
		deviceId,
		scale,
		resize = false,
		quality,
		onstatus,
		onrate,
		onrelayed,
		onfallback
	}: Props = $props();

	let host: HTMLDivElement;
	let video: HTMLVideoElement;
	let keyboardInput: HTMLTextAreaElement;
	let hostWidth = $state(0);
	let hostHeight = $state(0);
	let screen = $state.raw<VideoSize>({ width: 0, height: 0 });
	let cursor = $state.raw<Extract<VideoControl, { type: 'cursor' }>>();
	let session: VideoSession | undefined;
	/** The keys that are down, by their code. The device repeats them itself. */
	const held = new Set<string>();
	/** The mouse buttons that are down, as the browser numbers them. */
	const pressed = new Set<number>();
	const wheel = new Wheel();
	const gestures = new Gestures();

	const shown = $derived(shownSize(screen, { width: hostWidth, height: hostHeight }, scale));
	const view = $derived.by((): VideoSize => {
		const room = { width: Math.round(hostWidth), height: Math.round(hostHeight) };
		if (resize) {
			return { ...room, resize: true };
		}
		return scale && quality === 'fast' ? room : { width: 0, height: 0 };
	});

	/** Opens a new connection, closing the one there is. */
	export function reconnect() {
		session?.close();
		held.clear();
		pressed.clear();
		cursor = undefined;
		onstatus({ state: 'connecting' });
		const s: VideoSession = new VideoSession(
			desktopVideoURL(location, deviceId, resize ? view : undefined),
			video,
			view,
			{
				ready: (size) => (screen = size),
				open() {
					onstatus({ state: 'open' });
					focus();
				},
				end(reason, opened) {
					if (opened) {
						onstatus({ state: 'closed', message: reason });
					} else {
						onfallback(reason);
					}
				},
				control(m) {
					if (m.type === 'cursor') {
						cursor = m;
					} else if (m.type === 'screen') {
						screen = m;
					}
				},
				reached: (relayed) => onrelayed?.(relayed),
				stats(bytesPerSecond, relayed) {
					onrate?.(bytesPerSecond);
					onrelayed?.(relayed);
				}
			}
		);
		session = s;
	}

	export function disconnect() {
		session?.close();
		session = undefined;
		onstatus({ state: 'closed', message: 'You disconnected.' });
	}

	function send(...events: DesktopInput[]) {
		session?.input.push(...events);
	}

	export function ctrlAltDel() {
		const keys = [0xffe3, 0xffe9, 0xffff];
		send(
			...keys.map((k): DesktopInput => ['k', k, true]),
			...keys.reverse().map((k): DesktopInput => ['k', k, false])
		);
		focus();
	}

	/** Puts text on the desktop's clipboard, to paste there. */
	export function paste(text: string) {
		if (session && !session.setClipboard(text)) {
			toast("That's too much text for the desktop's clipboard. Paste it in parts.", 'error');
		}
		focus();
	}

	/** Types text on the desktop, a key at a time, for apps that don't read the clipboard. */
	export function type(text: string) {
		send(...keysymsFor(text).flatMap(press));
		focus();
	}

	/** Sends one key, such as Esc, and keeps the phone keyboard up if it is. */
	export function key(keysym: number) {
		send(...press(keysym));
	}

	/** Gives the desktop the keyboard. */
	export function focus() {
		host.focus({ preventScroll: true });
	}

	/** Brings up a phone's keyboard, whose keys go to the desktop. */
	export function showKeyboard() {
		keyboardInput.focus();
	}

	// A phone's keyboard gives text, not key codes, so the hidden textarea
	// takes it and sends keysyms, and stays empty.
	function onbeforeinput(e: InputEvent) {
		e.preventDefault();
		if (e.inputType === 'deleteContentBackward') {
			key(0xff08);
		} else if (e.inputType === 'insertLineBreak' || e.inputType === 'insertParagraph') {
			key(0xff0d);
		} else if (e.data) {
			send(...keysymsFor(e.data).flatMap(press));
		}
	}

	// Keys that make no text, such as the arrows on a tablet's keyboard.
	function onkeydown(e: KeyboardEvent) {
		const sym = e.key.length > 1 && e.key !== 'Unidentified' ? keysymFor(e.key) : null;
		if (sym !== null) {
			e.preventDefault();
			key(sym);
		}
	}

	const pointAt = (x: number, y: number) => moveTo(x, y, video.getBoundingClientRect());

	function onmousedown(e: MouseEvent) {
		// The browser would move the focus, or start to drag the picture.
		e.preventDefault();
		focus();
		if (e.button <= 2) {
			pressed.add(e.button);
			send(pointAt(e.clientX, e.clientY), ['b', e.button + 1, true]);
		}
	}

	function onmousemove(e: MouseEvent) {
		// While a button is down, the window's own listener has it.
		if (pressed.size === 0) {
			send(pointAt(e.clientX, e.clientY));
		}
	}

	function onwheel(e: WheelEvent) {
		e.preventDefault();
		const turned = wheel.turn(e);
		if (turned.length > 0) {
			send(pointAt(e.clientX, e.clientY), ...turned);
		}
	}

	function ongesture(e: Event) {
		send(...gestures.turn(e.type, (e as CustomEvent<GestureDetail>).detail, pointAt, e.timeStamp));
	}

	// A drag that leaves the picture goes on until the button is up.
	function onwindowmove(e: MouseEvent) {
		if (pressed.size > 0) {
			send(pointAt(e.clientX, e.clientY));
		}
	}

	function onwindowup(e: MouseEvent) {
		if (pressed.delete(e.button)) {
			send(pointAt(e.clientX, e.clientY), ['b', e.button + 1, false]);
		}
	}

	function onblur() {
		for (const button of pressed) {
			send(['b', button + 1, false]);
		}
		pressed.clear();
	}

	$effect(() => {
		const next = view;
		// The view changes with every pixel the window does.
		const timer = setTimeout(() => session?.setView(next), 150);
		return () => clearTimeout(timer);
	});

	$effect(() => {
		if (!cursor) {
			video.style.cursor = '';
			return;
		}
		const [scaled, plain] = cursorStyle(cursor, screen.width ? shown.width / screen.width : 1);
		video.style.cursor = plain;
		video.style.cursor = scaled;
	});

	onMount(() => {
		const keyboard = new Keyboard(host);
		keyboard.onkeyevent = (keysym, code, down) => {
			if (down && held.has(code)) {
				return;
			}
			if (down) {
				held.add(code);
			} else {
				held.delete(code);
			}
			send(['k', keysym, down]);
		};
		keyboard.grab();
		const touches = new GestureHandler();
		touches.attach(video);
		const phases = ['gesturestart', 'gesturemove', 'gestureend'];
		for (const phase of phases) {
			video.addEventListener(phase, ongesture);
		}
		// The page sizes the view after this mounts, and the video is as big.
		const frame = requestAnimationFrame(() => reconnect());
		return () => {
			cancelAnimationFrame(frame);
			keyboard.ungrab();
			touches.detach();
			for (const phase of phases) {
				video.removeEventListener(phase, ongesture);
			}
			session?.close();
			session = undefined;
		};
	});
</script>

<svelte:window onmousemove={onwindowmove} onmouseup={onwindowup} {onblur} />

<!-- svelte-ignore a11y_no_noninteractive_tabindex -->
<div
	bind:this={host}
	bind:clientWidth={hostWidth}
	bind:clientHeight={hostHeight}
	class={[
		'size-full outline-none',
		scale ? 'grid place-items-center overflow-hidden' : 'overflow-auto'
	]}
	tabindex="0"
	role="application"
	aria-label="The desktop"
	oncontextmenu={(e) => e.preventDefault()}
>
	<video
		bind:this={video}
		class="block max-w-none touch-none object-fill select-none"
		style:width="{shown.width}px"
		style:height="{shown.height}px"
		muted
		playsinline
		disablepictureinpicture
		{onmousedown}
		{onmousemove}
		{onwheel}
	></video>
</div>
<textarea
	bind:this={keyboardInput}
	class="pointer-events-none absolute bottom-0 left-0 size-px opacity-0"
	aria-label="Type on the desktop"
	autocapitalize="off"
	autocomplete="off"
	spellcheck="false"
	{onbeforeinput}
	{onkeydown}></textarea>
