<!--
	A device's desktop: noVNC on a WebSocket to the hub, which carries VNC to
	x11vnc on the device. Why the hub couldn't open it comes as a VNC security
	failure, with the reason. noVNC handles the mouse, the keyboard while the
	screen has focus, and touch: a tap clicks, a long press right-clicks and
	two fingers scroll. Call reconnect() to open it again.
-->
<script lang="ts">
	import { onMount } from 'svelte';
	import RFB from '@novnc/novnc';
	import {
		closedMessage,
		desktopURL,
		keysymFor,
		keysymsFor,
		type DesktopStatus
	} from '#lib/desktop.js';

	interface Props {
		deviceId: string;
		/** Scale the screen to fit, or show it at its own size, scrolling. */
		scale: boolean;
		onstatus: (status: DesktopStatus) => void;
	}

	let { deviceId, scale, onstatus }: Props = $props();

	let host: HTMLDivElement;
	let keyboard: HTMLTextAreaElement;
	let rfb = $state.raw<RFB>();
	/** Whether the admin disconnected, rather than the hub or the network. */
	let left = false;
	/** The connections noVNC closed, which it won't disconnect again. */
	const ended = new WeakSet<RFB>();

	function end(r: RFB | undefined) {
		if (r && !ended.has(r)) {
			r.disconnect();
		}
	}

	/** Opens a new connection, closing the one there is. */
	export function reconnect() {
		const old = rfb;
		rfb = undefined;
		end(old);
		onstatus({ state: 'connecting' });
		const r = new RFB(host, desktopURL(location, deviceId), { wsProtocols: ['binary'] });
		r.scaleViewport = scale;
		r.background = 'var(--color-canvas, #0b0c0d)';
		r.qualityLevel = 6;
		r.compressionLevel = 2;
		let failed = false;
		left = false;
		r.addEventListener('connect', () => {
			if (rfb === r) {
				onstatus({ state: 'open' });
				r.focus();
			}
		});
		r.addEventListener('securityfailure', (e) => {
			failed = true;
			if (rfb === r) {
				onstatus({
					state: 'failed',
					message: e.detail.reason ?? "Bield couldn't open the desktop."
				});
			}
		});
		r.addEventListener('disconnect', (e) => {
			ended.add(r);
			if (rfb === r && !failed) {
				onstatus({
					state: 'closed',
					message: left ? 'You disconnected.' : closedMessage(e.detail.clean)
				});
			}
		});
		rfb = r;
	}

	export function disconnect() {
		left = true;
		end(rfb);
	}

	export function ctrlAltDel() {
		rfb?.sendCtrlAltDel();
		rfb?.focus();
	}

	/** Puts text on the desktop's clipboard, to paste there. */
	export function paste(text: string) {
		rfb?.clipboardPasteFrom(text);
		rfb?.focus();
	}

	/** Types text on the desktop, a key at a time, for apps that don't read the clipboard. */
	export function type(text: string) {
		for (const sym of keysymsFor(text)) {
			rfb?.sendKey(sym, null);
		}
		rfb?.focus();
	}

	/** Sends one key, such as Esc, and keeps the phone keyboard up if it is. */
	export function key(keysym: number) {
		rfb?.sendKey(keysym, null);
	}

	/** Brings up a phone's keyboard, whose keys go to the desktop. */
	export function showKeyboard() {
		keyboard.focus();
	}

	// A phone's keyboard gives text, not key codes, so the hidden textarea
	// takes it and sends keysyms, and stays empty.
	function onbeforeinput(e: InputEvent) {
		e.preventDefault();
		if (!rfb) {
			return;
		}
		if (e.inputType === 'deleteContentBackward') {
			rfb.sendKey(0xff08, 'Backspace');
		} else if (e.inputType === 'insertLineBreak' || e.inputType === 'insertParagraph') {
			rfb.sendKey(0xff0d, 'Enter');
		} else if (e.data) {
			for (const sym of keysymsFor(e.data)) {
				rfb.sendKey(sym, null);
			}
		}
	}

	// Keys that make no text, such as the arrows on a tablet's keyboard.
	function onkeydown(e: KeyboardEvent) {
		if (e.key.length > 1 && e.key !== 'Unidentified') {
			const sym = keysymFor(e.key);
			if (sym !== null && rfb) {
				e.preventDefault();
				rfb.sendKey(sym, e.code || null);
			}
		}
	}

	$effect(() => {
		if (rfb) {
			rfb.scaleViewport = scale;
		}
	});

	onMount(() => {
		reconnect();
		return () => {
			const r = rfb;
			rfb = undefined;
			end(r);
		};
	});
</script>

<div bind:this={host} class="size-full"></div>
<textarea
	bind:this={keyboard}
	class="pointer-events-none absolute bottom-0 left-0 size-px opacity-0"
	aria-label="Type on the desktop"
	autocapitalize="off"
	autocomplete="off"
	spellcheck="false"
	{onbeforeinput}
	{onkeydown}></textarea>
