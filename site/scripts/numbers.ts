/**
 * How many stars and image pulls Bield has. They're read when the site is built, and not by its
 * pages, so that a visitor's browser never has to call GitHub.
 */

/** Each is null when GitHub couldn't be asked, and the page leaves it out. */
export interface Numbers {
	stars: number | null;
	pulls: number | null;
}

type Fetch = (url: string, init?: RequestInit) => Promise<Response>;

/** GitHub's API has no count for container images, so this reads the package's page. */
export function parsePulls(html: string): number {
	const found = /Total downloads<\/span>\s*<h3 title="(\d+)"/.exec(html);
	if (!found) {
		throw new Error('the package page has no total downloads');
	}
	return Number(found[1]);
}

export async function readNumbers(repo: string, token = '', get: Fetch = fetch): Promise<Numbers> {
	const ask = async (url: string, headers: Record<string, string> = {}) => {
		const res = await get(url, { headers, signal: AbortSignal.timeout(10_000) });
		if (!res.ok) {
			throw new Error(`${url} answered ${res.status}`);
		}
		return res;
	};

	const stars = async () => {
		const res = await ask(
			`https://api.github.com/repos/${repo}`,
			token ? { authorization: `Bearer ${token}` } : {}
		);
		return ((await res.json()) as { stargazers_count: number }).stargazers_count;
	};
	const pulls = async () => {
		const name = repo.split('/')[1];
		const res = await ask(`https://github.com/${repo}/pkgs/container/${name}`);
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
	const [s, p] = await Promise.all([orNull('stars', stars), orNull('image pulls', pulls)]);
	return { stars: s, pulls: p };
}

export function short(n: number): string {
	return new Intl.NumberFormat('en-US', { notation: 'compact', maximumFractionDigits: 1 }).format(
		n
	);
}

export function renderStars({ stars }: Numbers): string {
	return stars
		? `<span class="tabular-nums max-[359px]:hidden"><span class="max-sm:hidden" aria-hidden="true">★ </span>${short(stars)}<span class="sr-only"> stars</span></span>`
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
										<dd class="text-[32px] leading-9 font-medium tracking-[-0.035em] tabular-nums"><a href="${href}" class="text-fg transition-colors hover:text-fg-muted">${short(n!)}</a></dd>
									</div>`
		)
		.join('')}
								</dl>`;
}
