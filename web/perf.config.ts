import { defineConfig, devices } from '@playwright/test';

// Weighs and times the pages for `make perf`, which starts the demo they come
// from and says where it is.
export default defineConfig({
	testDir: 'perf',
	// One page at a time, so they don't slow each other down.
	workers: 1,
	timeout: 120_000,
	reporter: 'list',
	use: {
		...devices['Desktop Chrome'],
		baseURL: process.env.BIELD_PERF_URL,
		// The HTTP/2 server in front of the demo signs its own certificate.
		ignoreHTTPSErrors: true,
		// Without this, the browser drops its first connection and tries again.
		launchOptions: { args: ['--ignore-certificate-errors'] }
	}
});
