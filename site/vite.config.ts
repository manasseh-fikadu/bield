import { readFileSync } from 'node:fs';
import { extname, resolve } from 'node:path';
import tailwindcss from '@tailwindcss/vite';
import { defineConfig, type Plugin } from 'vite';
import { latestReleases, renderIndex, renderReleases } from './scripts/changelog';
import { readNumbers, renderNumbers, renderStars, type Numbers } from './scripts/numbers';
import { repo } from './src/stars';

/**
 * Puts the mockups into the page, where it says <!-- @mock name -->. They're long and generated
 * from the design, so the page stays readable without them.
 */
function mockups(): Plugin {
	const dir = resolve(import.meta.dirname, 'src/mock');
	return {
		name: 'bield-mockups',
		transformIndexHtml: {
			order: 'pre',
			handler: (html) =>
				html.replace(/<!-- @mock (\w+) -->/g, (_, name: string) =>
					readFileSync(resolve(dir, `${name}.html`), 'utf8')
				)
		},
		handleHotUpdate({ file, server }) {
			if (file.startsWith(dir)) {
				server.ws.send({ type: 'full-reload' });
				return [];
			}
		}
	};
}

/**
 * Puts every release into the changelog page, where it says <!-- @changelog all -->, and a list of
 * them where it says <!-- @changelog-index -->. They come from CHANGELOG.md, so a release is written
 * down once. A changelog that can't be read fails the build, and not the page that's already out.
 */
function changelog(): Plugin {
	const file = resolve(import.meta.dirname, '../CHANGELOG.md');
	return {
		name: 'bield-changelog',
		transformIndexHtml: {
			order: 'pre',
			handler: (html) => {
				if (!html.includes('<!-- @changelog')) {
					return html;
				}
				const releases = latestReleases(readFileSync(file, 'utf8'));
				return html
					.replace('<!-- @changelog all -->', () => renderReleases(releases, repo))
					.replace('<!-- @changelog-index -->', () => renderIndex(releases));
			}
		},
		configureServer(server) {
			// It's outside the folder that Vite watches.
			server.watcher.add(file);
			server.watcher.on('change', (changed) => {
				if (changed === file) {
					server.ws.send({ type: 'full-reload' });
				}
			});
		}
	};
}

/** Puts what GitHub counts into the page, at <!-- @numbers --> and <!-- @stars -->. */
function numbers(): Plugin {
	let read: Promise<Numbers> | undefined;
	return {
		name: 'bield-numbers',
		transformIndexHtml: {
			order: 'pre',
			handler: async (html) => {
				if (!/<!-- @(numbers|stars) -->/.test(html)) {
					return html;
				}
				const found = await (read ??= readNumbers(repo, process.env.GITHUB_TOKEN));
				return html
					.replace('<!-- @numbers -->', () => renderNumbers(found, repo))
					.replace('<!-- @stars -->', () => renderStars(found));
			}
		}
	};
}

/**
 * Serves the demo's pages in development as GitHub Pages does: a folder is its index.html. Vite
 * would answer with the landing page, which would then show itself in its own frame.
 */
function demoPages(): Plugin {
	return {
		name: 'bield-demo-pages',
		configureServer(server) {
			server.middlewares.use((req, _res, next) => {
				const [path, query] = (req.url ?? '').split('?');
				if (/^\/demo(\/|$)/.test(path) && !extname(path)) {
					const index = `${path.replace(/\/$/, '')}/index.html`;
					req.url = query ? `${index}?${query}` : index;
				}
				next();
			});
		}
	};
}

/**
 * Where the page is served from, which the few addresses that have to be absolute need: the
 * canonical link, and the pictures shown when the page is shared. The build gets it from the
 * environment (BIELD_SITE_URL, in the Pages workflow), and development from its own port.
 */
const siteUrl = (process.env.BIELD_SITE_URL ?? 'http://127.0.0.1:4701/').replace(/\/?$/, '/');

/**
 * Where the waitlist form posts: the Worker in the private bield-cloud repo. It only takes posts from
 * the published site, so `make site` needs BIELD_WAITLIST_URL pointed at `wrangler dev` to try it.
 */
const waitlistUrl =
	process.env.BIELD_WAITLIST_URL ?? 'https://bield-cloud.ds-minasefikadu.workers.dev/waitlist';

/** Who sells Bield Cloud, as the terms, the privacy policy and the footers name them. */
const seller = 'Tinkerloft';
const contact = 'hello@tinkerloft.app';

/**
 * Puts the site's address into the page, where it says @site, the waitlist's at @waitlist, and who
 * sells Bield Cloud at @seller and @contact.
 */
function site(): Plugin {
	return {
		name: 'bield-site',
		transformIndexHtml: {
			order: 'pre',
			handler: (html) =>
				html
					.replaceAll('@site/', siteUrl)
					.replaceAll('@waitlist', waitlistUrl)
					.replaceAll('@seller', seller)
					.replaceAll('@contact', contact)
		}
	};
}

// A static page, with relative links so it works from any path, such as on GitHub Pages.
export default defineConfig({
	base: './',
	plugins: [tailwindcss(), mockups(), changelog(), numbers(), demoPages(), site()],
	build: {
		outDir: 'build',
		rollupOptions: {
			input: {
				main: resolve(import.meta.dirname, 'index.html'),
				changelog: resolve(import.meta.dirname, 'changelog/index.html'),
				blog: resolve(import.meta.dirname, 'blog/how-bield-works/index.html'),
				pricing: resolve(import.meta.dirname, 'pricing/index.html'),
				terms: resolve(import.meta.dirname, 'terms/index.html'),
				privacy: resolve(import.meta.dirname, 'privacy/index.html'),
				refunds: resolve(import.meta.dirname, 'refunds/index.html')
			}
		}
	},
	server: {
		host: '127.0.0.1',
		port: 4701,
		strictPort: true,
		// The documentation is its own site (docs-site/, `make docs`), which this page links to.
		proxy: { '/docs': 'http://127.0.0.1:4702' }
	}
});
