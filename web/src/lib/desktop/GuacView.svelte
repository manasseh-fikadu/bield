<!--
	A Windows machine's desktop, through Remote Desktop and guacd, Apache
	Guacamole's proxy, which speaks RDP to the machine and the Guacamole
	protocol to guacamole-common-js here. Bield gives guacd the name and
	password the admin signs in with, and doesn't keep them, so each
	connection asks for them. With Fit, the desktop takes the size of the
	view, and is scaled down if Windows keeps it bigger.
-->
<script lang="ts">
	import { onMount } from 'svelte';
	import { ApiError, openGuacamole } from '#lib/api/client.js';
	import {
		closedMessage,
		guacFailure,
		guacURL,
		keysymsFor,
		type DesktopStatus
	} from '#lib/desktop.js';
	import Guacamole from './guacamole/guacamole-common.js';

	interface Props {
		deviceId: string;
		/** Fit the desktop to the view, or show it at its own size, scrolling. */
		scale: boolean;
		onstatus: (status: DesktopStatus) => void;
	}

	let { deviceId, scale, onstatus }: Props = $props();

	let host: HTMLDivElement;
	/** Guacamole's display, which it draws in itself. */
	let displayElement = $state.raw<HTMLElement>();
	let keyboardInput: HTMLTextAreaElement;
	let client = $state.raw<Guacamole.Client>();
	let keyboard: Guacamole.Keyboard | undefined;
	/** Counts connections, so one that a newer one replaced keeps quiet. */
	let attempt = 0;
	let left = false;
	let hostWidth = $state(0);
	let hostHeight = $state(0);
	let width = $state(0);
	let height = $state(0);

	const ctrlAltDelKeys = [0xffe3, 0xffe9, 0xffff];

	function end() {
		const c = client;
		client = undefined;
		keyboard?.reset();
		c?.disconnect();
	}

	/**
	 * Opens a new connection, closing the one there is. Without a name and
	 * password, it asks for them.
	 */
	export async function reconnect(credentials?: { username: string; password: string }) {
		end();
		const mine = ++attempt;
		left = false;
		if (!credentials) {
			onstatus({ state: 'signin' });
			return;
		}
		onstatus({ state: 'connecting' });
		let token: string;
		try {
			({ token } = await openGuacamole(deviceId, {
				username: credentials.username,
				password: credentials.password,
				width: Math.max(640, Math.round(hostWidth)),
				height: Math.max(480, Math.round(hostHeight)),
				dpi: 96,
				timezone: Intl.DateTimeFormat().resolvedOptions().timeZone ?? ''
			}));
		} catch (err) {
			if (attempt === mine) {
				onstatus({
					state: 'failed',
					message: err instanceof ApiError ? err.message : "Bield couldn't open the desktop."
				});
			}
			return;
		}
		if (attempt !== mine) {
			return;
		}
		const c = new Guacamole.Client(new Guacamole.WebSocketTunnel(guacURL(location, deviceId)));
		const display = c.getDisplay();
		const element = display.getElement();
		displayElement = element;
		// guacd sends a frame as soon as the browser joins, before Windows has
		// signed in, so the desktop is open once it has a size.
		let connected = false;
		const opened = () => {
			if (client === c && connected && display.getWidth() > 0) {
				connected = false;
				onstatus({ state: 'open' });
				host.focus();
			}
		};
		display.onresize = () => {
			width = display.getWidth();
			height = display.getHeight();
			opened();
		};
		const pointer = (e: Guacamole.Mouse.Event) => {
			if (client === c) {
				c.sendMouseState(e.state, true);
			}
		};
		new Guacamole.Mouse(element).onEach(['mousedown', 'mousemove', 'mouseup'], pointer);
		new Guacamole.Mouse.Touchscreen(element).onEach(['mousedown', 'mousemove', 'mouseup'], pointer);
		let failure: Guacamole.Status | undefined;
		c.onerror = (status) => {
			failure = status;
		};
		c.onrequired = () => {
			failure = new Guacamole.Status(0x0301, 'Windows asked for a name and password.');
			c.disconnect();
		};
		c.onstatechange = (state) => {
			if (client !== c) {
				return;
			}
			if (state === Guacamole.Client.State.CONNECTED) {
				connected = true;
				opened();
			} else if (state === Guacamole.Client.State.DISCONNECTED) {
				client = undefined;
				keyboard?.reset();
				if (left) {
					onstatus({ state: 'closed', message: 'You disconnected.' });
				} else if (failure) {
					onstatus({ state: 'failed', message: guacFailure(failure.code, failure.message) });
				} else {
					onstatus({ state: 'closed', message: closedMessage(true) });
				}
			}
		};
		client = c;
		c.connect(`token=${encodeURIComponent(token)}`);
	}

	export function disconnect() {
		left = true;
		const c = client;
		c?.disconnect();
		if (!c) {
			onstatus({ state: 'closed', message: 'You disconnected.' });
		}
	}

	function tap(keysym: number) {
		client?.sendKeyEvent(1, keysym);
		client?.sendKeyEvent(0, keysym);
	}

	export function ctrlAltDel() {
		for (const k of ctrlAltDelKeys) {
			client?.sendKeyEvent(1, k);
		}
		for (const k of ctrlAltDelKeys.toReversed()) {
			client?.sendKeyEvent(0, k);
		}
		host.focus();
	}

	/** Puts text on the desktop's clipboard, to paste there. */
	export function paste(text: string) {
		const c = client;
		if (c) {
			const writer = new Guacamole.StringWriter(c.createClipboardStream('text/plain'));
			writer.sendText(text);
			writer.sendEnd();
		}
		host.focus();
	}

	/** Types text on the desktop, a character at a time, for apps that don't read the clipboard. */
	export function type(text: string) {
		for (const k of keysymsFor(text)) {
			tap(k);
		}
		host.focus();
	}

	/** Sends one key, such as Esc, by its keysym. */
	export function key(keysym: number) {
		tap(keysym);
	}

	/** Gives the desktop the keyboard. */
	export function focus() {
		host.focus();
	}

	/** Brings up a phone's keyboard, whose keys go to the desktop. */
	export function showKeyboard() {
		keyboardInput.focus();
	}

	// A phone's keyboard gives text, not keys, so the hidden textarea takes it
	// and types it, and stays empty.
	function onbeforeinput(e: InputEvent) {
		e.preventDefault();
		if (e.inputType === 'deleteContentBackward') {
			tap(0xff08);
		} else if (e.inputType === 'insertLineBreak' || e.inputType === 'insertParagraph') {
			tap(0xff0d);
		} else if (e.data) {
			for (const k of keysymsFor(e.data)) {
				tap(k);
			}
		}
	}

	// The desktop takes the size of the view, a moment after it stops
	// changing, and is scaled down to fit until it does.
	$effect(() => {
		const c = client;
		const w = Math.round(hostWidth);
		const h = Math.round(hostHeight);
		if (!c || !scale || w < 1 || h < 1) {
			return;
		}
		const timer = setTimeout(() => c.sendSize(w, h), 300);
		return () => clearTimeout(timer);
	});

	$effect(() => {
		const c = client;
		if (!c || !width || !height) {
			return;
		}
		const s =
			scale && hostWidth && hostHeight ? Math.min(hostWidth / width, hostHeight / height, 1) : 1;
		c.getDisplay().scale(s);
	});

	onMount(() => {
		keyboard = new Guacamole.Keyboard(host);
		keyboard.onkeydown = (keysym) => {
			client?.sendKeyEvent(1, keysym);
			return false;
		};
		keyboard.onkeyup = (keysym) => {
			client?.sendKeyEvent(0, keysym);
		};
		const frame = requestAnimationFrame(() => void reconnect());
		return () => {
			cancelAnimationFrame(frame);
			attempt++;
			end();
			keyboard = undefined;
		};
	});
</script>

<!-- The desktop takes the keyboard like a text field, which Svelte doesn't count role="application" as. -->
<!-- svelte-ignore a11y_no_noninteractive_tabindex -->
<div
	bind:this={host}
	bind:clientWidth={hostWidth}
	bind:clientHeight={hostHeight}
	class={[
		'size-full outline-none',
		scale ? 'flex items-center justify-center overflow-hidden' : 'overflow-auto'
	]}
	tabindex="0"
	role="application"
	aria-label="The desktop"
	onblur={() => keyboard?.reset()}
	oncontextmenu={(e) => e.preventDefault()}
>
	<div
		class="touch-none select-none"
		{@attach (node) => {
			if (displayElement) {
				node.replaceChildren(displayElement);
			}
		}}
	></div>
</div>
<textarea
	bind:this={keyboardInput}
	class="pointer-events-none absolute bottom-0 left-0 size-px opacity-0"
	aria-label="Type on the desktop"
	autocapitalize="off"
	autocomplete="off"
	spellcheck="false"
	{onbeforeinput}></textarea>
