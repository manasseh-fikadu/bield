// The connection of a desktop that comes as video. The browser speaks to
// bield-desktop on the machine through a WebSocket to the hub to set up
// WebRTC, and then the video comes straight from the machine, or through the
// hub's relay if they can't reach each other.
import { InputQueue, type VideoControl, type VideoMessage, type VideoSize } from './video.js';

export interface VideoEvents {
	/** The machine has its screen, which is this big. */
	ready(screen: VideoSize): void;
	/** The first picture is there. */
	open(): void;
	/**
	 * The desktop can't come as video, before there was a picture, or the
	 * connection ended after.
	 */
	end(reason: string, opened: boolean): void;
	control(message: VideoControl): void;
	/** The machine and the browser found a way to each other, through the hub or not. */
	reached(relayed: boolean): void;
	/** How fast the video comes in, in bytes a second, and whether it goes through the hub. */
	stats(bytesPerSecond: number, relayed: boolean): void;
}

/**
 * How long the machine has to start the program, the two sides to find a way
 * to each other, and then the video to come.
 */
const startTimeout = 20_000;
const reachTimeout = 7_000;
const videoTimeout = 8_000;

/** The most bytes the machine takes for its clipboard. */
const maxClipboard = 200 * 1024;

/** Whether this browser plays H.264 over WebRTC. */
export function playsVideo(): boolean {
	if (typeof RTCPeerConnection === 'undefined' || typeof RTCRtpReceiver === 'undefined') {
		return false;
	}
	return (
		RTCRtpReceiver.getCapabilities?.('video')?.codecs.some((c) => /h264/i.test(c.mimeType)) ?? false
	);
}

export class VideoSession {
	readonly input = new InputQueue();
	readonly #ws: WebSocket;
	readonly #video: HTMLVideoElement;
	readonly #on: VideoEvents;
	#view: VideoSize;
	#pc: RTCPeerConnection | undefined;
	#control: RTCDataChannel | undefined;
	#early: RTCIceCandidateInit[] = [];
	#opened = false;
	#reached = false;
	#closed = false;
	#timer: ReturnType<typeof setTimeout>;
	#statsTimer: ReturnType<typeof setInterval> | undefined;
	#bytes: { count: number; at: number } | undefined;

	constructor(url: string, video: HTMLVideoElement, view: VideoSize, on: VideoEvents) {
		this.#video = video;
		this.#view = view;
		this.#on = on;
		this.#timer = setTimeout(
			() => this.#end("The machine didn't start sending in time."),
			startTimeout
		);
		this.#ws = new WebSocket(url);
		this.#ws.addEventListener('message', (e: MessageEvent<string>) => {
			this.#hear(JSON.parse(e.data) as VideoMessage).catch((err: unknown) => {
				this.#end(err instanceof Error ? err.message : String(err));
			});
		});
		this.#ws.addEventListener('close', (e) => {
			this.#end(e.reason || 'The connection to Bield ended.');
		});
	}

	/** Asks for the video at another size. */
	setView(view: VideoSize) {
		const old = this.#view;
		this.#view = view;
		if (old.width !== view.width || old.height !== view.height || old.resize !== view.resize) {
			this.#tell({ type: 'view', view });
		}
	}

	/** Puts text on the desktop's clipboard, and returns whether it isn't too long for that. */
	setClipboard(text: string): boolean {
		const message = JSON.stringify({ type: 'clipboard', text });
		const max = Math.min(this.#pc?.sctp?.maxMessageSize ?? maxClipboard, maxClipboard);
		if (new TextEncoder().encode(message).length > max) {
			return false;
		}
		if (this.#control?.readyState === 'open') {
			this.#control.send(message);
		}
		return true;
	}

	close() {
		if (this.#closed) {
			return;
		}
		this.#closed = true;
		clearTimeout(this.#timer);
		clearInterval(this.#statsTimer);
		this.input.close();
		this.#pc?.close();
		this.#ws.close();
		this.#video.srcObject = null;
	}

	#end(reason: string) {
		if (!this.#closed) {
			this.close();
			this.#on.end(reason, this.#opened);
		}
	}

	#tell(message: object) {
		if (this.#control?.readyState === 'open') {
			this.#control.send(JSON.stringify(message));
		}
	}

	#say(message: VideoMessage) {
		if (this.#ws.readyState === WebSocket.OPEN) {
			this.#ws.send(JSON.stringify(message));
		}
	}

	async #hear(m: VideoMessage) {
		if (this.#closed) {
			return;
		}
		switch (m.type) {
			case 'ready':
				this.#on.ready({ width: m.width ?? 0, height: m.height ?? 0 });
				await this.#offer(m.relay);
				break;
			case 'answer':
				await this.#pc?.setRemoteDescription({ type: 'answer', sdp: m.sdp });
				for (const c of this.#early.splice(0)) {
					await this.#pc?.addIceCandidate(c).catch(() => {});
				}
				break;
			case 'candidate':
				if (!m.candidate) {
					break;
				}
				if (this.#pc?.remoteDescription) {
					await this.#pc.addIceCandidate(m.candidate).catch(() => {});
				} else {
					this.#early.push(m.candidate);
				}
				break;
			case 'connected':
				this.#on.reached(m.relayed ?? false);
				break;
			case 'error':
				this.#end(m.message ?? 'The desktop ended.');
		}
	}

	async #offer(relay: VideoMessage['relay']) {
		clearTimeout(this.#timer);
		this.#timer = setTimeout(
			() => this.#end("This browser and the machine can't reach each other over UDP."),
			reachTimeout
		);
		const pc = new RTCPeerConnection({
			iceServers: relay
				? [{ urls: relay.url, username: relay.username, credential: relay.password }]
				: [],
			bundlePolicy: 'max-bundle'
		});
		this.#pc = pc;
		pc.addEventListener('icecandidate', (e) => {
			if (e.candidate?.candidate) {
				this.#say({ type: 'candidate', candidate: e.candidate.toJSON() });
			}
		});
		pc.addEventListener('iceconnectionstatechange', () => {
			if (
				/^(connected|completed)$/.test(pc.iceConnectionState) &&
				!this.#opened &&
				!this.#reached
			) {
				this.#reached = true;
				clearTimeout(this.#timer);
				this.#timer = setTimeout(
					() => this.#end("The desktop's video didn't come in time."),
					videoTimeout
				);
			}
		});
		pc.addEventListener('connectionstatechange', () => {
			if (pc.connectionState === 'failed') {
				this.#end('The connection to the machine dropped.');
			}
		});
		pc.addEventListener('track', (e) => {
			// Show each frame as it comes, rather than keep some back for a
			// smoother video.
			e.receiver.jitterBufferTarget = 0;
			this.#video.srcObject = new MediaStream([e.track]);
			this.#video.play().catch(() => {});
		});
		this.#firstPicture();

		const input = pc.createDataChannel('input', { ordered: false, maxRetransmits: 0 });
		input.addEventListener('message', (e: MessageEvent<string>) => this.input.confirm(e.data));
		this.input.connect((packet) => {
			// What a full channel leaves out goes again later.
			if (input.readyState === 'open' && input.bufferedAmount < 16_000) {
				input.send(packet);
			}
		});
		const control = pc.createDataChannel('control');
		this.#control = control;
		control.addEventListener('message', (e: MessageEvent<string>) =>
			this.#on.control(JSON.parse(e.data) as VideoControl)
		);
		const offered = this.#view;
		control.addEventListener('open', () => {
			if (this.#view !== offered) {
				this.#tell({ type: 'view', view: this.#view });
			}
		});

		const video = pc.addTransceiver('video', { direction: 'recvonly' });
		const codecs = RTCRtpReceiver.getCapabilities('video')?.codecs.filter((c) =>
			/\/(h264|rtx)$/i.test(c.mimeType)
		);
		if (codecs?.length) {
			video.setCodecPreferences(codecs);
		}
		await pc.setLocalDescription();
		this.#say({ type: 'offer', sdp: pc.localDescription?.sdp, view: offered });
	}

	/** Waits for the video's first picture. */
	#firstPicture() {
		const video = this.#video;
		const shown = () => {
			if (this.#closed || this.#opened) {
				return;
			}
			this.#opened = true;
			clearTimeout(this.#timer);
			this.#statsTimer = setInterval(() => void this.#measure(), 1000);
			this.#on.open();
		};
		if ('requestVideoFrameCallback' in video) {
			video.requestVideoFrameCallback(shown);
		} else {
			(video as HTMLVideoElement).addEventListener('loadeddata', shown, { once: true });
		}
	}

	async #measure() {
		const stats = await this.#pc?.getStats();
		if (!stats || this.#closed) {
			return;
		}
		let bytes = 0;
		let at = 0;
		let pair: string | undefined;
		stats.forEach((s: RTCStats & Record<string, unknown>) => {
			if (s.type === 'inbound-rtp' && s.kind === 'video') {
				bytes = s.bytesReceived as number;
				at = s.timestamp;
			} else if (s.type === 'transport') {
				pair = (s.selectedCandidatePairId as string | undefined) ?? pair;
			} else if (s.type === 'candidate-pair' && s.selected) {
				pair = s.id;
			}
		});
		const chosen = pair ? (stats.get(pair) as RTCIceCandidatePairStats | undefined) : undefined;
		const local = chosen
			? (stats.get(chosen.localCandidateId) as { candidateType?: string } | undefined)
			: undefined;
		const last = this.#bytes;
		if (last && at > last.at) {
			this.#on.stats(
				((bytes - last.count) * 1000) / (at - last.at),
				local?.candidateType === 'relay'
			);
		}
		this.#bytes = { count: bytes, at };
	}
}
