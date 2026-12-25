import { expect, test } from 'bun:test';
import { fillSubtle } from './subtle';

/** A browser's crypto on a page over plain HTTP. */
const insecure = () => ({ getRandomValues: crypto.getRandomValues.bind(crypto) }) as Crypto;

async function encrypt(c: Crypto, key: Uint8Array<ArrayBuffer>, data: Uint8Array<ArrayBuffer>) {
	const k = await c.subtle.importKey('raw', key, { name: 'AES-CBC' }, false, ['encrypt']);
	const iv = new Uint8Array(16);
	return new Uint8Array(await c.subtle.encrypt({ name: 'AES-CBC', iv }, k, data));
}

test('it encrypts as the browser does', async () => {
	const c = insecure();
	fillSubtle(c);
	for (const size of [0, 1, 16, 128]) {
		const key = crypto.getRandomValues(new Uint8Array(16));
		const data = crypto.getRandomValues(new Uint8Array(size));
		expect(await encrypt(c, key, data)).toEqual(await encrypt(crypto, key, data));
	}
});

test("it leaves the browser's own alone", () => {
	const { subtle } = crypto;
	fillSubtle(crypto);
	expect(crypto.subtle).toBe(subtle);
});

test('it refuses other algorithms', async () => {
	const c = insecure();
	fillSubtle(c);
	const key = new Uint8Array(16);
	expect(c.subtle.importKey('raw', key, { name: 'AES-GCM' }, false, ['encrypt'])).rejects.toThrow(
		'AES-GCM needs HTTPS'
	);
});
