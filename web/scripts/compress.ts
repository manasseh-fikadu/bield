// Compresses a finished build in place: bun scripts/compress.ts build
//
// Each file that gets smaller is replaced by one with .gz after its name, which is how the Go
// binary holds and serves it (internal/api/ui.go). The build is a third of its size then.
import { readdirSync, readFileSync, rmSync, writeFileSync } from 'node:fs';
import { join } from 'node:path';
import { gzipSync } from 'node:zlib';

const root = process.argv[2];
if (!root) {
	throw new Error('Say which directory: bun scripts/compress.ts build');
}
let before = 0;
let after = 0;
for (const entry of readdirSync(root, { recursive: true, withFileTypes: true })) {
	if (!entry.isFile() || entry.name.endsWith('.gz')) {
		continue;
	}
	const file = join(entry.parentPath, entry.name);
	const plain = readFileSync(file);
	const packed = gzipSync(plain, { level: 9 });
	before += plain.length;
	// Fonts and pictures are compressed already.
	if (packed.length > plain.length * 0.95) {
		after += plain.length;
		continue;
	}
	after += packed.length;
	writeFileSync(`${file}.gz`, packed);
	rmSync(file);
}
console.log(
	`Compressed ${root} from ${(before / 1e6).toFixed(1)} to ${(after / 1e6).toFixed(1)} MB`
);
