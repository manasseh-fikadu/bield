export const repo = 'manasseh-fikadu/bield';

export type Fetch = (url: string, init?: RequestInit) => Promise<Response>;

export function short(n: number): string {
	return new Intl.NumberFormat('en-US', { notation: 'compact', maximumFractionDigits: 1 }).format(
		n
	);
}

export async function readStars(repo: string, token = '', get: Fetch = fetch): Promise<number> {
	const url = `https://api.github.com/repos/${repo}`;
	const res = await get(url, {
		headers: token ? { authorization: `Bearer ${token}` } : {},
		signal: AbortSignal.timeout(10_000)
	});
	if (!res.ok) {
		throw new Error(`${url} answered ${res.status}`);
	}
	const { stargazers_count: stars } = (await res.json()) as { stargazers_count?: unknown };
	if (typeof stars !== 'number') {
		throw new Error(`${url} has no star count`);
	}
	return stars;
}

/**
 * Brings the star counts in the page up to date. They hold the count from when the site was built,
 * which stays if GitHub can't be reached or has had its 60 requests an hour from this address.
 */
export async function liveStars(page: ParentNode = document, get: Fetch = fetch) {
	const shown = page.querySelectorAll<HTMLElement>('[data-stars]');
	if (shown.length === 0) {
		return;
	}
	try {
		const stars = short(await readStars(repo, '', get));
		for (const el of shown) {
			el.textContent = stars;
		}
	} catch {
		return;
	}
}
