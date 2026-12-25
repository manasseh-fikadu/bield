import { expect, spyOn, test } from 'bun:test';
import { parsePulls, readNumbers, renderNumbers, renderStars, short } from './numbers';

const packagePage = `<span class="d-block">Total downloads</span>
            <h3 title="17211">17.2K</h3>`;

test('a package page that has changed is an error, and not a wrong number', () => {
	expect(parsePulls(packagePage)).toBe(17211);
	expect(() => parsePulls('<h3 title="9">9</h3>')).toThrow('no total downloads');
});

test('sends the token only to the API', async () => {
	const asked: [string, string | null][] = [];
	const numbers = await readNumbers('o/r', 'abc', async (url, init) => {
		asked.push([url, new Headers(init?.headers).get('authorization')]);
		if (url.includes('/pkgs/')) return new Response(packagePage);
		return Response.json({ stargazers_count: 464 });
	});
	expect(numbers).toEqual({ stars: 464, pulls: 17211 });
	expect(asked).toHaveLength(2);
	for (const [url, auth] of asked) {
		expect(auth).toBe(url.startsWith('https://api.github.com/') ? 'Bearer abc' : null);
	}
});

test('a number that cannot be read is left out, and the other stays', async () => {
	const warn = spyOn(console, 'warn').mockImplementation(() => {});
	const numbers = await readNumbers('o/r', '', async (url) => {
		if (url.includes('/pkgs/')) return new Response('', { status: 403 });
		return Response.json({ stargazers_count: 464 });
	});
	expect(numbers).toEqual({ stars: 464, pulls: null });
	expect(warn).toHaveBeenCalledTimes(1);
	warn.mockRestore();

	const html = renderNumbers(numbers, 'o/r');
	expect(html).toContain('GitHub stars');
	expect(html).not.toContain('Docker pulls');
	const none = { stars: null, pulls: null };
	expect(renderNumbers(none, 'o/r')).toBe('');
	expect(renderStars(none)).toBe('');
});

test.each([
	[464, '464'],
	[1000, '1K'],
	[17211, '17.2K']
])('%d is shown as %s', (n, text) => {
	expect(short(n)).toBe(text);
});
