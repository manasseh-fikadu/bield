// How the UI describes the tailnet: the path to each device, and how the hub
// reaches the internet.

import {
	NetworkNetBird,
	type Device,
	type Network,
	type Status,
	type Uplink
} from './api/types.js';
import { onHub } from './alerts.js';
import { latency } from './format.js';

/** What the software that connects the machines is called. Without one, it's Tailscale. */
export function networkName(network: Network | undefined): string {
	return network === NetworkNetBird ? 'NetBird' : 'Tailscale';
}

/** The machines' network in a sentence, such as "on the tailnet" or "on NetBird". */
export function networkPlace(network: Network | undefined): string {
	return network === NetworkNetBird ? 'NetBird' : 'the tailnet';
}

/** A round trip slow enough to point out, in milliseconds. */
export const slowRTT = 400;

/** The path to a device on the network map, such as "direct · 5.2 ms" or "via fra · 41 ms". */
export function routeLabel(d: Device): string {
	const p = d.path;
	if (onHub(d)) {
		return 'this hub';
	}
	const rtt = p.rttMs === undefined ? '' : ` · ${latency(p.rttMs)}`;
	switch (p.kind) {
		case 'self':
			return 'this hub';
		case 'direct':
			return `direct${rtt}`;
		case 'derp':
			return `via ${p.derp ?? 'relay'}${rtt}`;
		case 'peer-relay':
			return `via peer${rtt}`;
		case 'relay':
			return `via relay${rtt}`;
		case 'none':
			return 'no connection';
		case 'offline':
			return 'not observed';
	}
}

/** The path to a device in a table, such as "Direct" or "Relay fra". */
export function routeName(d: Device): string {
	const p = d.path;
	if (onHub(d)) {
		return 'This hub';
	}
	switch (p.kind) {
		case 'self':
			return 'This hub';
		case 'direct':
			return 'Direct';
		case 'derp':
			return p.derp ? `Relay ${p.derp}` : 'Relay';
		case 'peer-relay':
			return 'Peer relay';
		case 'relay':
			return 'Relay';
		case 'none':
			return 'No connection';
		case 'offline':
			return 'Not observed';
	}
}

/**
 * Machines by how close they are to the hub: the shortest round trip first,
 * then the online ones with none yet, and then the offline ones. Machines
 * that tie stay in the order they came.
 */
export function nearestFirst(devices: Device[]): Device[] {
	const rank = (d: Device) => (!d.online ? Infinity : (d.path.rttMs ?? Number.MAX_VALUE));
	return devices.toSorted((a, b) => (rank(a) === rank(b) ? 0 : rank(a) - rank(b)));
}

/** Whether the link to a device is slow, or didn't answer its last ping. */
export function slowLink(d: Device): boolean {
	return d.online && (d.path.unanswered === true || (d.path.rttMs ?? 0) > slowRTT);
}

/** A device's IPv4 address on the tailnet, or else its first address. */
export function tailnetIP(d: Device): string | undefined {
	return d.ips.find((ip) => !ip.includes(':')) ?? d.ips[0];
}

/** Whether the hub reaches the internet, from the latest connectivity check. */
export function uplinkStatus(u: Uplink): Status {
	if (!u.checkedAt) {
		return 'unknown';
	}
	if (!u.ipv4 && !u.ipv6) {
		return 'offline';
	}
	// Without UDP, every connection is relayed.
	return u.udp ? 'online' : 'attention';
}

/** Whether the hub reaches one of Tailscale's DERP relays, or of NetBird's relay servers. */
export function relayStatus(u: Uplink): Status {
	if (u.derp || u.relays?.up) {
		return 'online';
	}
	return u.checkedAt ? 'offline' : 'unknown';
}
