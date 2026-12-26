/**
 * How many stars and image pulls Bield has, read when the site is built. The pages then ask GitHub
 * for the stars again (src/stars.ts), and keep these if it doesn't answer.
 */
import { readStars, short, type Fetch } from '../src/stars';

/** Each is null when GitHub couldn't be asked, and the page leaves it out. */
export interface Numbers {
	stars: number | null;
	pulls: number | null;
}

/** GitHub's API has no count for container images, so this reads the package's page. */
export function parsePulls(html: string): number {
	const found = /Total downloads<\/span>\s*<h3 title="(\d+)"/.exec(html);
	if (!found) {
		throw new Error('the package page has no total downloads');
	}
	return Number(found[1]);
}

export async function readNumbers(repo: string, token = '', get: Fetch = fetch): Promise<Numbers> {
	const pulls = async () => {
		const url = `https://github.com/${repo}/pkgs/container/${repo.split('/')[1]}`;
		const res = await get(url, { signal: AbortSignal.timeout(10_000) });
		if (!res.ok) {
			throw new Error(`${url} answered ${res.status}`);
		}
		return parsePulls(await res.text());
	};

	const orNull = async (what: string, read: () => Promise<number>) => {
		try {
			return await read();
		} catch (err) {
			console.warn(`The page goes without its ${what}: ${err}`);
			return null;
		}
	};
	const [s, p] = await Promise.all([
		orNull('stars', () => readStars(repo, token, get)),
		orNull('image pulls', pulls)
	]);
	return { stars: s, pulls: p };
}

export function renderStars({ stars }: Numbers): string {
	return stars
		? `<span class="tabular-nums max-[359px]:hidden"><span class="max-sm:hidden" aria-hidden="true">★ </span><span data-stars>${short(stars)}</span><span class="sr-only"> stars</span></span>`
		: '';
}

export function renderNumbers({ stars, pulls }: Numbers, repo: string): string {
	const url = `https://github.com/${repo}`;
	const items: [string, number | null, string][] = [
		['GitHub stars', stars, `${url}/stargazers`],
		['Docker pulls', pulls, `${url}/pkgs/container/${repo.split('/')[1]}`]
	];
	const shown = items.filter(([, n]) => n);
	if (shown.length === 0) {
		return '';
	}
	return `<dl class="flex flex-wrap gap-x-12 gap-y-5">${shown
		.map(
			([name, n, href]) => `
									<div class="flex flex-col-reverse gap-1">
										<dt class="text-[14px] leading-5.5 text-fg-faint">${name}</dt>
										<dd class="text-[32px] leading-9 font-medium tracking-[-0.035em] tabular-nums"><a href="${href}" class="text-fg transition-colors hover:text-fg-muted"${name === 'GitHub stars' ? ' data-stars' : ''}>${short(n!)}</a></dd>
									</div>`
		)
		.join('')}
								</dl>`;
}
