import tailwindcss from '@tailwindcss/vite';
import adapter from '@sveltejs/adapter-static';
import { sveltekit } from '@sveltejs/kit/vite';
import { fileURLToPath } from 'node:url';
import { defineConfig } from 'vite';

// The landing page's demo is this app, built to live under a path (site/demo/build.ts).
const base = (process.env.BIELD_BASE ?? '') as '' | `/${string}`;
const out = process.env.BIELD_OUT ?? 'build';

export default defineConfig({
	plugins: [
		tailwindcss(),
		sveltekit({
			compilerOptions: {
				// Force runes mode for the project, except for libraries. Can be removed in svelte 6.
				runes: ({ filename }) =>
					filename.split(/[/\\]/).includes('node_modules') ? undefined : true
			},
			// A single-page app that the Go binary embeds and serves. The Go side
			// (internal/api/ui.go) serves 200.html for every path that isn't a file.
			adapter: adapter({ pages: out, assets: out, fallback: '200.html' }),
			paths: { base }
		})
	],
	resolve: {
		// noVNC's package only exports its VNC client. The video view uses its
		// keyboard and touch gestures without that.
		alias: {
			'novnc-input': fileURLToPath(new URL('node_modules/@novnc/novnc/core/input', import.meta.url))
		}
	},
	// `make dev` runs the Go server with --dev-ui, which proxies the web UI to
	// Vite. Open Bield's tailnet URL, not Vite's, so the API sees requests
	// arrive over the tailnet as it does in production.
	server: {
		host: '127.0.0.1',
		strictPort: true
	}
});
