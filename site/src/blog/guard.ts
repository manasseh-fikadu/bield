/** What Bield checks about a request, in the order it does. */
export const CHECKS = [
	{ id: 'host', name: 'Host is Bield’s own name', why: 'stops DNS rebinding' },
	{
		id: 'origin',
		name: 'A WebSocket comes from Bield’s pages',
		why: 'browsers let any page open one'
	},
	{ id: 'header', name: 'A change has an X-Bield header', why: 'stops cross-site requests' },
	{ id: 'who', name: 'Who is on the other end', why: 'WhoIs on the address, or the token' },
	{ id: 'role', name: 'Their role allows this route', why: 'viewer or admin' }
] as const;
type Check = (typeof CHECKS)[number]['id'];

export interface Case {
	name: string;
	/** The request, with the line that decides it marked with a *. */
	lines: string[];
	who: string;
	stop?: Check;
	status: string;
	says: string;
}

const RESTART = 'POST /api/devices/nas/docker/containers/3f1c/restart';
const HOST = 'Host: bield.tail1234.ts.net';

export const CASES: Case[] = [
	{
		name: 'Alex, from a laptop',
		lines: [RESTART, HOST, 'X-Bield: 1'],
		who: 'macbook, alex, admin',
		status: '200 OK',
		says: 'Alex is an admin, so the container restarts, and the activity log says who did it.'
	},
	{
		name: 'Sam, from a phone',
		lines: [RESTART, HOST, 'X-Bield: 1'],
		who: 'iphone, sam, viewer',
		stop: 'role',
		status: '403 Forbidden',
		says: 'Bield knows it’s Sam. A viewer can look at containers but not restart them.'
	},
	{
		name: 'Another site, in Alex’s browser',
		lines: [RESTART, HOST, '*Origin: https://evil.example'],
		who: '',
		stop: 'header',
		status: '403 Forbidden',
		says: 'The request does come from Alex’s laptop, so WhoIs alone would let it in. A page can’t add X-Bield to a request to another origin unless that origin allows it, and Bield never does.'
	},
	{
		name: 'A rebound DNS name',
		lines: [RESTART, '*Host: evil.example', 'Origin: https://evil.example', 'X-Bield: 1'],
		who: '',
		stop: 'host',
		status: '421 Misdirected Request',
		says: 'evil.example now resolves to Bield’s address, so to the browser this is the same origin and the header is allowed. The Host header still has the wrong name in it.'
	},
	{
		name: 'Another site opens a terminal',
		lines: [
			'GET /api/devices/nas/terminal',
			HOST,
			'Upgrade: websocket',
			'*Origin: https://evil.example'
		],
		who: '',
		stop: 'origin',
		status: '403 Forbidden',
		says: 'The same-origin policy doesn’t cover WebSockets, so the server has to look at where the page came from.'
	},
	{
		name: 'curl on a tagged server',
		lines: [RESTART, HOST, 'X-Bield: 1', '*Tailscale-User-Login: alex@example.com'],
		who: 'nas, tag:server, no one',
		stop: 'role',
		status: '403 Forbidden',
		says: 'Bield doesn’t read that header. Tailscale says the machine is tagged, and a tagged machine belongs to no one, so the caller is anonymous.'
	},
	{
		name: 'The same server, with a token',
		lines: [RESTART, HOST, 'X-Bield: 1', '*Authorization: Bearer bield_…'],
		who: 'the token “deploy”, admin',
		status: '200 OK',
		says: 'A request that names a token is the token’s. Bield keeps a SHA-256 hash of it, and an unknown or expired one is refused instead of falling back to WhoIs.'
	}
];

export function guard(root: HTMLElement) {
	const list = root.querySelector<HTMLElement>('[data-cases]')!;
	const request = root.querySelector<HTMLElement>('[data-request]')!;
	const checks = root.querySelector<HTMLElement>('[data-checks]')!;
	const status = root.querySelector<HTMLElement>('[data-status]')!;
	const says = root.querySelector<HTMLElement>('[data-says]')!;

	const pick = (c: Case) => {
		request.replaceChildren(
			...c.lines.map((l) => {
				const row = document.createElement('span');
				row.textContent = l.replace(/^\*/, '');
				row.className = l.startsWith('*') ? (c.stop ? 'bad' : 'key') : '';
				return row;
			})
		);
		const stop = c.stop ? CHECKS.findIndex((x) => x.id === c.stop) : CHECKS.length;
		checks.replaceChildren(
			...CHECKS.map((check, i) => {
				const li = document.createElement('li');
				const state = i < stop ? 'passed' : i === stop ? 'refused' : 'not reached';
				li.dataset.state = state;
				li.style.setProperty('--i', String(i));
				const name = document.createElement('b');
				name.textContent = check.name;
				const why = document.createElement('span');
				why.textContent = check.id === 'who' && i <= stop && c.who ? c.who : check.why;
				const word = document.createElement('i');
				word.textContent = state;
				li.append(name, why, word);
				return li;
			})
		);
		const row = document.createElement('b');
		row.textContent = c.status;
		status.replaceChildren(row);
		status.dataset.ok = String(!c.stop);
		status.style.setProperty('--i', String(Math.min(stop, CHECKS.length)));
		says.textContent = c.says;
	};
	CASES.forEach((c, i) => {
		const label = document.createElement('label');
		const input = document.createElement('input');
		input.type = 'radio';
		input.name = 'case';
		input.checked = i === 2;
		input.addEventListener('change', () => pick(c));
		const name = document.createElement('span');
		name.textContent = c.name;
		label.append(input, name);
		list.append(label);
	});
	pick(CASES[2]!);
}
