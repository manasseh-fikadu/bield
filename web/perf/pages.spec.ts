import { writeFileSync } from 'node:fs';
import { expect, test, type Browser } from '@playwright/test';

const mbit = 1e6 / 8;
/** A home connection, and a tailnet's relay, which is slow and far away. */
const networks = {
	fast: { latency: 40, downloadThroughput: 10 * mbit, uploadThroughput: 5 * mbit },
	slow: { latency: 150, downloadThroughput: 2 * mbit, uploadThroughput: mbit }
};

/** Opens a page as someone's first visit, and says what it took. */
async function visit(browser: Browser, path: string, network?: keyof typeof networks) {
	const context = await browser.newContext();
	const page = await context.newPage();
	// The first-run setup would take over the overview.
	await page.addInitScript(() => sessionStorage.setItem('bield:setup-sent', '1'));
	const cdp = await context.newCDPSession(page);
	await cdp.send('Network.enable');
	if (network) {
		await cdp.send('Network.emulateNetworkConditions', { offline: false, ...networks[network] });
	}
	let bytes = 0;
	let requests = 0;
	const protocols = new Set<string | undefined>();
	cdp.on('Network.responseReceived', (e) => protocols.add(e.response.protocol));
	cdp.on('Network.loadingFinished', (e) => {
		requests++;
		bytes += e.encodedDataLength;
	});

	const start = Date.now();
	await page.goto(path, { waitUntil: 'commit' });
	// It says so once the first snapshot is in, which is when a page has its data.
	await page.waitForFunction(() => document.body?.innerText.includes('made-up machines'));
	const data = Date.now() - start;
	// What a page loads after that, such as its charts.
	await page.waitForTimeout(1500);
	const paint = await page.evaluate(
		() => performance.getEntriesByName('first-contentful-paint')[0]?.startTime ?? 0
	);
	expect([...protocols]).toContain('h2');
	expect(paint).toBeGreaterThan(0);
	await context.close();
	return { kb: bytes / 1000, requests, paint, data };
}

/** The middle one of a few times. */
const median = (times: number[]) => times.sort((a, b) => a - b)[times.length >> 1];

test('pages', async ({ browser }) => {
	const results: Record<string, number> = {};
	// Starts the browser's own caches, such as its compiled code.
	await visit(browser, '/');
	for (const [name, path] of [
		['home', '/'],
		['device', `/devices/${process.env.BIELD_PERF_DEVICE}`],
		['docker', '/docker'],
		['terminal', '/terminal'],
		['settings', '/settings']
	]) {
		// Every visit weighs the same, so one is enough.
		const page = await visit(browser, path);
		results[`page.${name}.kb`] = page.kb;
		if (name === 'home') {
			results['page.home.requests'] = page.requests;
		}
	}
	for (const network of ['fast', 'slow'] as const) {
		const visits = [];
		for (let i = 0; i < 5; i++) {
			visits.push(await visit(browser, '/', network));
		}
		results[`page.home.${network}.paint`] = median(visits.map((v) => v.paint));
		results[`page.home.${network}.data`] = median(visits.map((v) => v.data));
	}
	writeFileSync(process.env.BIELD_PERF_OUT!, JSON.stringify(results));
});
