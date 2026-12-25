import { cbc } from '@noble/ciphers/aes.js';

/**
 * Gives c the AES-CBC of crypto.subtle if the browser leaves subtle out, as
 * they do on a page over plain HTTP. noVNC signs in to a Mac with it, and
 * Bield is on plain HTTP on a NetBird network without a certificate.
 */
export function fillSubtle(c: Crypto) {
	if (c.subtle) {
		return;
	}
	const only = (format: string, algorithm: { name: string }) => {
		if (format !== 'raw' || algorithm.name !== 'AES-CBC') {
			throw new DOMException(`${algorithm.name} needs HTTPS`, 'NotSupportedError');
		}
	};
	const subtle = {
		importKey: async (format: string, key: Uint8Array, algorithm: { name: string }) => {
			only(format, algorithm);
			return Uint8Array.from(key);
		},
		encrypt: async (
			algorithm: { name: string; iv: Uint8Array },
			key: Uint8Array,
			data: Uint8Array
		) => {
			only('raw', algorithm);
			return cbc(key, algorithm.iv).encrypt(data).slice().buffer;
		}
	};
	Object.defineProperty(c, 'subtle', { value: subtle, configurable: true });
}
