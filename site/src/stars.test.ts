import { expect, test } from 'bun:test';
import { readStars, short } from './stars';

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
])('%s is an error, so the built count stays', async (_, res, message) => {
	await expect(readStars('o/r', '', async () => res)).rejects.toThrow(message);
});

test.each([
	[464, '464'],
	[1000, '1K'],
	[17211, '17.2K']
])('%d is shown as %s', (n, text) => {
	expect(short(n)).toBe(text);
});
