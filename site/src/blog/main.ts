import '../style.css';
import './blog.css';
import { liveStars } from '../stars';
import { beats } from './beats';
import { fleet } from './fleet';
import { guard } from './guard';
import { STEPS, nat, type Step } from './nat';
import { pipe, type Screen } from './pipe';
import { MS, PATHS, pong } from './pong';
import { signal, type Preset } from './signal';
import { reads, type Range, type Route } from './sim';
import { tiers } from './tiers';

void liveStars();

const figure = (name: string) => {
	const root = document.querySelector<HTMLElement>(`[data-fig="${name}"]`)!;
	const find = <T extends HTMLElement>(what: string) => root.querySelector<T>(`[data-${what}]`)!;
	return {
		root,
		find,
		canvas: root.querySelector('canvas')!,
		all: (s: string) => [...root.querySelectorAll<HTMLElement>(s)]
	};
};
/** Calls back with the value of a group of radio buttons when it changes. */
const choose = (root: HTMLElement, name: string, then: (value: string) => void) => {
	for (const input of root.querySelectorAll<HTMLInputElement>(`input[name="${name}"]`)) {
		input.addEventListener('change', () => then(input.value));
	}
};

fleet(figure('fleet').canvas);

{
	const f = figure('nat');
	const said = {
		relay: [
			'Each side keeps a TCP connection open to the relay, from the inside out, so its router lets the replies in. The first packets go this way.'
		],
		endpoints: [
			'Over the relay, the two tell each other the address that a STUN server saw them at.'
		],
		punch: [
			'The first UDP packet opens a mapping at home and is dropped by the other router. It has done its job: when the macbook sends, its packet matches that mapping.',
			'This router picks a new port for each peer, so the macbook sends from :61007 instead of :52811. Neither side’s packets match a mapping.'
		],
		direct: [
			'Both mappings are there, and the traffic moves to the direct path.',
			'With no way through, the connection stays on the relay.'
		],
		idle: [
			'Nobody used the path for a while, so Tailscale has to check it again. The next ping is answered over the relay before the direct path is back.',
			'Every ping is answered over the relay, however many there are.'
		]
	} satisfies Record<Step, string[]>;
	let at = 0;
	/** Whether it goes on to the next step by itself. Otherwise the one that was picked repeats. */
	let tour = true;
	let moving = true;
	let hard = false;
	const tabs = f.all('[data-step]') as HTMLButtonElement[];
	const play = f.find<HTMLButtonElement>('play');
	const go = (i: number) => {
		at = (i + STEPS.length) % STEPS.length;
		const step = STEPS[at]!;
		scene.go(step);
		tabs.forEach((t, k) => t.setAttribute('aria-pressed', String(k === at)));
		const words: string[] = said[step];
		f.find('says').textContent = words[hard ? words.length - 1 : 0]!;
	};
	const scene = nat(f.canvas, () => tour && go(at + 1));
	const run = (on: boolean) => {
		moving = on;
		scene.freeze(!on);
		play.textContent = on ? 'Pause' : 'Play';
	};
	const pick = (i: number) => {
		tour = false;
		run(true);
		go(i);
	};
	tabs.forEach((t, i) => t.addEventListener('click', () => pick(i)));
	f.find('back').addEventListener('click', () => pick(at - 1));
	f.find('next').addEventListener('click', () => pick(at + 1));
	play.addEventListener('click', () => {
		tour = !moving;
		run(!moving);
	});
	f.find<HTMLInputElement>('hard').addEventListener('change', (e) => {
		hard = (e.target as HTMLInputElement).checked;
		scene.hard(hard);
		pick(2);
	});
	go(0);
}

{
	const f = figure('pong');
	const word = { direct: 'direct', peer: 'through a peer relay', derp: 'relayed through DERP' };
	const short = { direct: 'direct', peer: 'peer relay', derp: 'derp' };
	const tries = f.all('[data-try]');
	const scene = pong(f.canvas, 'peer', (got: Route[], back: number) => {
		const last = got[got.length - 1]!;
		const done = back === got.length;
		tries.forEach((li, i) => {
			const route = i < back ? got[i]! : null;
			li.dataset.route = route ?? (done ? 'none' : i === back ? 'next' : '');
			li.querySelector('b')!.textContent = route ? short[route] : done ? 'not needed' : '…';
			li.querySelector('i')!.textContent = route ? `${MS[route]} ms` : '';
		});
		f.find('first').textContent = back ? word[got[0]!] : 'waiting';
		f.find('first').dataset.state = back ? (got[0] === last ? 'right' : 'wrong') : 'wait';
		f.find('bield').textContent = done ? word[last] : back ? 'asking again' : 'waiting';
		f.find('bield').dataset.state = done ? 'right' : 'wait';
	});
	choose(f.root, 'path', (v) => scene.path(v as keyof typeof PATHS));
	f.find('again').addEventListener('click', () => scene.again());
}

{
	const f = figure('beats');
	const buttons = f.all('[data-row]') as HTMLButtonElement[];
	const set = beats(f.canvas, (rows) => {
		for (const b of buttons) {
			b.setAttribute(
				'aria-pressed',
				String(rows[Number(b.dataset.row)]!.trouble === b.dataset.trouble)
			);
		}
	});
	for (const b of buttons) {
		b.addEventListener('click', () =>
			set(Number(b.dataset.row), b.dataset.trouble as 'agent' | 'power')
		);
	}
}

{
	const f = figure('signal');
	const presets = f.all('input[name="signal"]') as HTMLInputElement[];
	const scene = signal(f.canvas, (r, mine) => {
		if (mine) {
			presets.forEach((p) => (p.checked = false));
		}
		const n = (k: number) => `${k} ${k === 1 ? 'alert' : 'alerts'}`;
		f.find('says').textContent =
			`A rule on each sample opens ${n(r.naive.length)}. Bield opens ${n(r.alerts.length)}.`;
	});
	choose(f.root, 'signal', (v) => scene.preset(v as Preset));
	choose(f.root, 'pen', (v) => scene.erase(v === 'erase'));
}

{
	const f = figure('tiers');
	const set = tiers(f.canvas);
	const show = (range: Range) => {
		const r = reads(range);
		set(r.tier);
		f.find('rows').textContent = r.rows.toLocaleString('en-US');
		f.find('raw').textContent = r.raw.toLocaleString('en-US');
		f.find('after').textContent = `${r.after} ms`;
		f.find('before').textContent = `${r.before} ms`;
		f.find('bar-rows').style.setProperty('--k', String(r.rows / r.raw));
		f.find('bar-ms').style.setProperty('--k', String(r.after / r.before));
	};
	choose(f.root, 'range', (v) => show(v as Range));
	show('90 days');
}

{
	const f = figure('pipe');
	const scene = pipe(f.canvas);
	const stop = f.find<HTMLButtonElement>('stop');
	choose(f.root, 'screen', (v) => scene.screen(v as Screen));
	stop.addEventListener('click', () =>
		scene.interrupt(() => (stop.textContent = scene.running ? 'Press ^C' : 'Run yes again'))
	);
}

guard(figure('guard').root);
