import { expect, test } from 'bun:test';
import { liveStars, readStars, short } from './stars';

test('asks GitHub without a token from the page', async () => {
	let auth: string | null = '';
	const stars = await readStars('o/r', '', async (url, init) => {
		expect(url).toBe('https://api.github.com/repos/o/r');
		auth = new Headers(init?.headers).get('authorization');
		return Response.json({ stargazers_count: 567 });
	});
	expect(stars).toBe(567);
	expect(auth).toBeNull();
});

test.each([
	['too many requests', new Response('{}', { status: 403 }), 'answered 403'],
	['an answer with no count', Response.json({}), 'no star count']
])('%s is an error', async (_, res, message) => {
	await expect(readStars('o/r', '', async () => res)).rejects.toThrow(message);
});

/** Enough of a page for liveStars: the elements it looks for, with the count from the build. */
function builtPage(count: number) {
	const shown = Array.from({ length: count }, () => ({ textContent: '464' }));
	const querySelectorAll = (selector: string) => (selector === '[data-stars]' ? shown : []);
	return { shown, page: { querySelectorAll } as unknown as ParentNode };
}

test('every count in the page is brought up to date', async () => {
	const { shown, page } = builtPage(2);
	await liveStars(page, async () => Response.json({ stargazers_count: 1234 }));
	expect(shown.map((el) => el.textContent)).toEqual(['1.2K', '1.2K']);
});

test.each([
	['GitHub refuses', async () => new Response('{}', { status: 403 })],
	['GitHub cannot be reached', () => Promise.reject(new TypeError('Failed to fetch'))]
])('the built counts stay when %s', async (_, get) => {
	const { shown, page } = builtPage(2);
	await liveStars(page, get);
	expect(shown.map((el) => el.textContent)).toEqual(['464', '464']);
});

test('a page without a count does not ask GitHub', async () => {
	let asked = false;
	await liveStars(builtPage(0).page, async () => {
		asked = true;
		return Response.json({ stargazers_count: 567 });
	});
	expect(asked).toBe(false);
});

test.each([
	[464, '464'],
	[1000, '1K'],
	[17211, '17.2K']
])('%d is shown as %s', (n, text) => {
	expect(short(n)).toBe(text);
});
