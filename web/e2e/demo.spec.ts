import { createServer } from 'node:http';
import type { AddressInfo } from 'node:net';
import { expect, test, type Page } from '@playwright/test';

// What every page says when it can't load its data.
const loadError = /Couldn't load|Can't reach Bield/;

// The app opens its stream again whenever a faked one ends, so a test can end while its route is
// still loading a snapshot, and Playwright counts that as a failure.
test.afterEach(({ page }) => page.unrouteAll({ behavior: 'ignoreErrors' }));

/** The text, where it's shown: some pages have a list for phones and a table for wider screens. */
function shown(page: Page, text: string | RegExp, exact = false) {
	return page.getByText(text, { exact }).locator('visible=true').first();
}

/** The link to a device's page, where it's shown. */
function deviceLink(page: Page, name: string) {
	return page
		.locator('a[href^="/devices/"]')
		.filter({ hasText: name })
		.locator('visible=true')
		.first();
}

/** Opens a page and collects what the browser logs as wrong while it settles. */
async function visit(page: Page, path: string) {
	const problems: string[] = [];
	page.on('pageerror', (e) => problems.push(`error: ${e.message}`));
	page.on('console', (m) => {
		if (m.type() === 'error') {
			problems.push(`console: ${m.text()}`);
		}
	});
	await page.goto(path);
	// The live stream is what fills the pages in.
	await expect(page.getByRole('note').filter({ hasText: 'made-up machines' })).toBeVisible();
	return problems;
}

test('the overview shows the demo tailnet', async ({ page }) => {
	const problems = await visit(page, '/');

	await expect(page).toHaveTitle(/Bield demo/);
	await expect(page.getByText(loadError)).toHaveCount(0);
	// Alex's machines, with their state.
	await expect(shown(page, 'Garage Pi', true)).toBeVisible();
	await expect(shown(page, 'NAS', true)).toBeVisible();
	expect(problems).toEqual([]);
});

test('what someone types while the search loads ends up in it', async ({ page }) => {
	const problems = await visit(page, '/');
	let release = () => {};
	const held = new Promise<void>((resolve) => (release = resolve));
	await page.route(/\/_app\/immutable\/.+\.js$/, async (route) => {
		await held;
		await route.continue();
	});

	await page.keyboard.press('Control+k');
	await page.keyboard.type('nass');
	await page.keyboard.press('Backspace');
	release();
	const search = page.getByPlaceholder('Search pages, devices and actions…');
	await expect(search).toHaveValue('nas');
	await expect(search).toBeFocused();
	await page.getByRole('option', { name: 'NAS', exact: false }).first().click();
	await expect(page).toHaveURL(/\/devices\//);

	await page.getByRole('button', { name: 'Search pages and devices' }).click();
	await expect(search).toHaveValue('');
	await page.keyboard.press('Control+k');
	await expect(search).toBeHidden();
	expect(problems).toEqual([]);
});

test("the overview's numbers open what they count", async ({ page }) => {
	const problems = await visit(page, '/');
	const main = page.getByRole('main');

	await main.getByRole('link', { name: /^Checks passing/ }).click();
	await expect(page).toHaveURL(/\/checks/);
	await page.goto('/');
	await main.getByRole('link', { name: /^Containers up/ }).click();
	await expect(page).toHaveURL(/\/docker/);
	expect(problems).toEqual([]);
});

for (const [path, heading] of [
	['/devices', 'Devices'],
	['/alerts', 'Alerts'],
	['/checks', 'Checks'],
	['/threads', 'Threads'],
	['/inference', 'Inference'],
	['/docker', /^\d+ of \d+ running/],
	['/activity', 'Activity'],
	['/devices/coding', 'AI usage'],
	['/settings', 'Settings']
] as const) {
	test(`${path} loads without errors`, async ({ page }) => {
		const problems = await visit(page, path);

		const named = typeof heading === 'string' ? { name: heading, exact: true } : { name: heading };
		await expect(page.getByRole('heading', named).first()).toBeVisible();
		await expect(page.getByText(loadError)).toHaveCount(0);
		expect(problems).toEqual([]);
	});
}

test('the devices page lists the twelve machines', async ({ page }) => {
	await visit(page, '/devices');

	for (const name of ['NAS', 'Homelab', 'Garage Pi', 'MacBook Pro', 'iPhone', "Sam's iPad"]) {
		await expect(shown(page, name, true)).toBeVisible();
	}
});

test('the devices page picks machines by tag and by route', async ({ page }) => {
	const problems = await visit(page, '/devices');
	const main = page.getByRole('main');

	// Only the NAS is tagged storage. New York VPS goes through a DERP relay.
	await expect(shown(page, 'storage', true)).toBeVisible();
	await main.getByLabel('Tag', { exact: true }).selectOption('tag:storage');
	await expect(deviceLink(page, 'NAS')).toBeVisible();
	await expect(deviceLink(page, 'Homelab')).toHaveCount(0);

	await main.getByLabel('Tag', { exact: true }).selectOption('');
	await main.getByLabel('Route', { exact: true }).selectOption('derp');
	await expect(deviceLink(page, 'New York VPS')).toBeVisible();
	await expect(deviceLink(page, 'NAS')).toHaveCount(0);
	expect(problems).toEqual([]);
});

test('the peer relay page suggests a machine for the devices on DERP', async ({ page }) => {
	const problems = await visit(page, '/devices');
	const main = page.getByRole('main');

	// New York VPS goes through DERP, and Frankfurt VPS is a server Bield
	// reaches directly at a public address.
	await main.getByRole('link', { name: 'peer relay', exact: true }).click();
	await expect(page.getByRole('heading', { name: 'Peer relay' })).toBeVisible();
	await expect(main.getByRole('link', { name: 'New York VPS' })).toBeVisible();
	await expect(main.getByRole('combobox', { name: /^Relay/ })).toHaveValue(/.+/);
	await expect(main.getByText('Frankfurt VPS (suggested)')).toBeAttached();
	await expect(shown(page, 'sudo tailscale set --relay-server-port=40000')).toBeVisible();
	await expect(shown(page, '"tailscale.com/cap/relay"')).toBeVisible();

	await main.getByLabel('UDP port', { exact: true }).fill('41000');
	await expect(shown(page, 'sudo tailscale set --relay-server-port=41000')).toBeVisible();
	expect(problems).toEqual([]);
});

test('the alerts page has what is wrong in the demo', async ({ page }) => {
	await visit(page, '/alerts');

	await expect(shown(page, /Disk \d+% full on NAS/)).toBeVisible();
	await expect(shown(page, 'Garage Pi is offline')).toBeVisible();
	// An admin snoozed the failing check, so it's on the next tab.
	await page.getByRole('tab', { name: /Snoozed/ }).click();
	await expect(shown(page, 'Garage camera is failing')).toBeVisible();
});

test('a device page shows its numbers and what it can do', async ({ page }) => {
	const problems = await visit(page, '/devices');
	await deviceLink(page, 'NAS').click();

	await expect(page).toHaveURL(/\/devices\/[^/]+$/);
	await expect(page.getByRole('heading', { name: 'NAS' }).first()).toBeVisible();
	await expect(page.getByRole('main').getByRole('link', { name: 'Docker' }).first()).toBeVisible();
	await expect(page.getByText(loadError)).toHaveCount(0);
	expect(problems).toEqual([]);
});

test('a laptop shows its battery, temperature and swap, and their history', async ({ page }) => {
	const problems = await visit(page, '/devices');
	await deviceLink(page, 'MacBook Pro').click();

	await expect(page.getByRole('heading', { name: 'MacBook Pro' }).first()).toBeVisible();
	const main = page.getByRole('main');
	for (const label of ['Battery', 'Temperature', 'Swap']) {
		await expect(main.locator('span').getByText(label, { exact: true })).toBeVisible();
	}
	for (const title of ['Disk', 'Load, 1 minute', 'Temperature', 'Battery']) {
		await expect(main.getByRole('heading', { name: title, exact: true })).toBeVisible();
	}
	expect(problems).toEqual([]);
});

test("a device page's charts say their values and share the time pointed at", async ({ page }) => {
	const problems = await visit(page, '/devices');
	await deviceLink(page, 'NAS').click();

	const network = page.getByRole('slider', { name: /^Network/ });
	await network.scrollIntoViewIfNeeded();
	await expect(network).toBeVisible();
	const box = (await network.boundingBox())!;
	const pointed = page.locator('[role="slider"][aria-valuenow]');
	await expect(pointed).toHaveCount(0);
	await page.mouse.move(box.x + box.width / 2, box.y + box.height / 2);
	await expect.poll(() => pointed.count()).toBeGreaterThan(2);
	expect(problems).toEqual([]);
});

test('a device page remembers the time range of its charts', async ({ page }) => {
	const problems = await visit(page, '/devices');
	await deviceLink(page, 'NAS').click();

	const hour = page
		.getByRole('radiogroup', { name: 'Time range' })
		.getByRole('radio', { name: '1h', exact: true });
	await expect(hour).not.toBeChecked();
	await hour.click();
	await expect(hour).toBeChecked();

	await page.reload();
	await expect(hour).toBeChecked();

	await page.goto('/devices');
	await deviceLink(page, 'MacBook Pro').click();
	await expect(page.getByRole('heading', { name: 'MacBook Pro' }).first()).toBeVisible();
	await expect(hour).toBeChecked();
	expect(problems).toEqual([]);
});

test('a device page shows every disk and its history', async ({ page }) => {
	const problems = await visit(page, '/devices');
	await deviceLink(page, 'NAS').click();

	const main = page.getByRole('main');
	await expect(main.getByRole('heading', { name: 'Disks', exact: true })).toBeVisible();
	for (const mount of ['/', '/mnt/backup', '/mnt/photos']) {
		await expect(main.getByText(mount, { exact: true }).first()).toBeVisible();
	}
	await expect(main.locator('span').getByText('Disk I/O', { exact: true })).toBeVisible();
	for (const title of [
		'Disk',
		'Disk /mnt/backup',
		'Disk /mnt/photos',
		'Disk I/O nvme0n1',
		'Disk I/O sda'
	]) {
		await expect(main.getByRole('heading', { name: title, exact: true })).toBeVisible();
	}
	expect(problems).toEqual([]);
});

test('a device page shows its temperature sensors and fans', async ({ page }) => {
	const problems = await visit(page, '/devices');
	await deviceLink(page, 'NAS').click();

	const main = page.getByRole('main');
	await expect(main.getByRole('heading', { name: 'Sensors', exact: true })).toBeVisible();
	for (const name of ['CPU Package id 0', 'nvme0', 'nct6798 SYSTIN']) {
		await expect(main.locator('dl > div', { hasText: name }).getByText(/^\d+°C$/)).toBeVisible();
	}
	await expect(
		main.locator('dl > div', { hasText: 'nct6798 fan2' }).getByText(/^\d+ rpm$/)
	).toBeVisible();

	await expect(main.getByRole('slider', { name: /^Temperature, CPU, over/ })).toBeVisible();
	await main.getByLabel('Temperature to show').selectOption('sda');
	await expect(main.getByRole('slider', { name: /^Temperature, sda, over/ })).toBeVisible();
	await expect(main.getByRole('slider', { name: /^Fan, nct6798 fan1, over/ })).toBeVisible();
	expect(problems).toEqual([]);
});

test('a device page shows the health of its drives', async ({ page }) => {
	const problems = await visit(page, '/devices');
	await deviceLink(page, 'NAS').click();

	const card = page.getByRole('main').locator('section', {
		has: page.getByRole('heading', { name: 'Drive health' })
	});
	await expect(card.getByRole('listitem')).toHaveCount(3);
	await expect(card.getByRole('listitem').filter({ hasText: 'nvme0n1' })).toHaveText(
		/Samsung SSD 980 500GB\s*Healthy\s*6% of its wear used · 39°C · on for 330 days/
	);
	await expect(card.getByRole('listitem').filter({ hasText: 'sdb' })).toHaveText(
		/Healthy\s*8 replaced sectors/
	);
	expect(problems).toEqual([]);
});

test('a device page shows its RAID arrays and ZFS pools', async ({ page }) => {
	const problems = await visit(page, '/devices');
	await deviceLink(page, 'NAS').click();

	const main = page.getByRole('main');
	const card = main.locator('section', {
		has: page.getByRole('heading', { name: 'RAID and ZFS' })
	});
	await expect(card.getByRole('listitem').filter({ hasText: 'md0' })).toHaveText(
		/RAID 1\s*Healthy\s*2 drives/
	);
	await expect(card.getByRole('listitem').filter({ hasText: 'photos' })).toHaveText(
		/ZFS pool\s*Healthy/
	);
	expect(problems).toEqual([]);
});

test('a device page and the inference page show its GPUs', async ({ page }) => {
	const problems = await visit(page, '/devices');
	await deviceLink(page, 'Desktop').click();

	const main = page.getByRole('main');
	const card = main.locator('section', { has: page.getByRole('heading', { name: 'GPUs' }) });
	const nvidia = card.getByRole('listitem').filter({ hasText: 'NVIDIA GeForce RTX 4070' });
	for (const [label, value] of [
		['Usage', /^\d+%$/],
		['Memory', /^\d\.\d GB of 12\.0 GB$/],
		['Power', /^\d+ W$/],
		['Temperature', /^\d+°C$/]
	] as const) {
		await expect(nvidia.locator('dl > div', { hasText: label }).getByText(value)).toBeVisible();
	}

	const chart = (title: string, gpu: string) =>
		main.getByRole('slider', { name: new RegExp(`^${title}, ${gpu}, over`) });
	for (const title of ['GPU', 'GPU memory', 'GPU power', 'GPU temperature']) {
		await expect(chart(title, 'NVIDIA GeForce RTX 4070')).toBeVisible();
	}
	// The other GPU doesn't say how much memory it has or what it draws.
	await main.getByLabel('GPU to show', { exact: true }).selectOption('AMD Radeon Graphics');
	await expect(chart('GPU temperature', 'AMD Radeon Graphics')).toBeVisible();
	await expect(main.getByRole('slider', { name: /^GPU (memory|power)/ })).toHaveCount(0);

	await page.goto('/inference');
	await expect(main.getByText(/NVIDIA GeForce RTX 4070: \d+% busy, .* GB free/)).toBeVisible();
	expect(problems).toEqual([]);
});

test('the AI usage page adds up what the AI tools used, and a device has a card', async ({
	page
}) => {
	const problems = await visit(page, '/devices/coding');

	await expect(shown(page, /API estimate/)).toBeVisible();
	await expect(shown(page, 'Claude Code')).toBeVisible();
	await expect(shown(page, 'Codex')).toBeVisible();
	// The demo has a budget for every machine together.
	await expect(shown(page, /Budget for the last 7 days/)).toBeVisible();
	await page.getByRole('tab', { name: 'Limits' }).click();
	await expect(shown(page, /Codex · weekly limit/)).toBeVisible();
	await expect(page.getByText(loadError)).toHaveCount(0);

	await visit(page, '/devices');
	await deviceLink(page, 'MacBook Pro').click();
	await expect(page.getByRole('heading', { name: 'AI usage' })).toBeVisible();

	// The card is far down the page, so a link under the device's name says it's there and jumps to it.
	const jump = page.locator('a[href="#ai-usage"]');
	await expect(jump).toBeVisible();
	await jump.click();
	await expect(page.getByRole('heading', { name: 'AI usage' })).toBeInViewport();
	// The card has every range of the AI usage page.
	await page.getByLabel('AI usage range').selectOption('30d');
	await expect(jump).toContainText('30 days');
	expect(problems).toEqual([]);
});

test('the agents page has the rarer actions in a menu', async ({ page }) => {
	const problems = await visit(page, '/devices/agents');

	await page
		.getByRole('button', { name: "More for NAS's agent" })
		.locator('visible=true')
		.first()
		.click();
	await expect(page.getByRole('menuitem', { name: 'Revoke' })).toBeVisible();
	expect(problems).toEqual([]);
});

test('an admin picks the machines whose agents to update, and sees how far it is', async ({
	page
}) => {
	const old = ['NAS', 'Desktop', 'MacBook Pro'];
	const ids = new Map<string, string>();
	await page.route('**/api/stream', async (route) => {
		const snap = await (await page.request.get('/api/snapshot')).json();
		for (const d of snap.devices) {
			if (old.includes(d.name)) {
				ids.set(d.name, d.id);
				d.agent = { ...d.agent, version: '1.8.1', outdated: true };
				d.ssh = { ...d.ssh, state: d.name === 'MacBook Pro' ? 'not-set-up' : 'ok' };
			}
		}
		await route.fulfill({
			contentType: 'text/event-stream',
			body: `event: snapshot\ndata: ${JSON.stringify(snap)}\n\n`
		});
	});
	const rollout = (state: string, running: boolean) => ({
		action: 'update',
		by: 'alex@example.com',
		startedAt: new Date().toISOString(),
		running,
		machines: [{ id: ids.get('NAS'), name: 'NAS', state, from: '1.8.1', to: '1.9.1' }]
	});
	let now: object | undefined;
	await page.route('**/api/agents/rollout', async (route) => {
		switch (route.request().method()) {
			case 'POST':
				now = rollout('running', true);
				return route.fulfill({ status: 202, json: now });
			case 'DELETE':
				now = undefined;
				return route.fulfill({ status: 204 });
		}
		return now ? route.fulfill({ json: now }) : route.fulfill({ status: 204 });
	});

	await page.clock.install();
	await visit(page, '/devices/agents');
	const main = page.getByRole('main');
	await main.getByRole('button', { name: 'Update all 2' }).click();
	const dialog = page.getByRole('dialog');
	await expect(dialog.getByText("Bield can't log in to MacBook Pro now.")).toBeVisible();
	await dialog.getByRole('checkbox', { name: /^Desktop/ }).uncheck();
	const sent = page.waitForRequest((r) => r.method() === 'POST');
	await dialog.getByRole('button', { name: 'Update 1 agent' }).click();
	expect((await sent).postDataJSON()).toEqual({ action: 'update', devices: [ids.get('NAS')] });
	await expect(dialog).toHaveCount(0);

	const progress = main.getByRole('region', { name: 'Agent update' });
	await expect(progress.getByText('Updating agents: 0 of 1 done')).toBeVisible();
	now = rollout('done', false);
	await expect(progress.getByText('Updated 1 agent')).toBeVisible();
	await expect(progress.getByText('Now v1.9.1')).toBeVisible();
	await progress.getByRole('button', { name: 'Hide' }).click();
	await expect(progress).toHaveCount(0);

	// One that starts from the command line or another browser shows up too.
	now = rollout('running', true);
	await page.clock.fastForward(15_000);
	await expect(progress.getByText('Updating agents: 0 of 1 done')).toBeVisible();
});

test('the threads page counts its rows, and searches and filters them in the URL', async ({
	page
}) => {
	const problems = await visit(page, '/threads');
	const main = page.getByRole('main');
	const rows = main.locator('li[data-state]');

	await expect(shown(page, 'Fix flaky login test', true)).toBeVisible();
	await expect(shown(page, 'api-gateway', true)).toBeVisible();
	const all = await rows.count();
	// Work laptop's agent stopped reporting, so its thread is greyed and counts for nothing.
	const stale = main.locator('section').filter({ hasText: 'Work laptop' });
	await expect(stale.getByText(/^Stopped reporting, last seen/)).toBeVisible();
	await expect(stale.locator('li[data-stale]')).toHaveCount(1);
	// The demo's threads change state every minute, so the counts and rows are read together.
	await expect(async () => {
		for (const [label, state] of [
			['Waiting on you', 'waiting'],
			['Working', 'working'],
			['Idle', 'idle']
		]) {
			const count = await main.locator('dt', { hasText: label }).locator('+ dd').innerText();
			await expect(rows.and(page.locator(`[data-state="${state}"]:not([data-stale])`))).toHaveCount(
				Number(count)
			);
		}
	}).toPass();

	await main.getByLabel('Search threads').fill('FLAKY');
	await expect(page).toHaveURL(/[?&]q=FLAKY/);
	await expect(rows).toHaveCount(1);
	await expect(shown(page, 'Fix flaky login test', true)).toBeVisible();

	await main.getByLabel('Search threads').fill('');
	await main.getByLabel('Tool').selectOption('codex');
	await expect(page).toHaveURL(/[?&]tool=codex/);
	await expect(shown(page, 'Add retries to the webhook sender', true)).toBeVisible();
	await expect(main.getByText('Fix flaky login test')).toHaveCount(0);

	// A link with the filters opens the page with them.
	await page.goto('/threads?state=idle');
	await expect(main.getByLabel('State')).toHaveValue('idle');
	await expect(rows.first()).toBeVisible();
	await expect(rows.and(page.locator(':not([data-state="idle"])'))).toHaveCount(0);

	// The search box follows the URL when a link, or going back or forward,
	// changes it, even while it has the focus.
	await page.goto('/threads?q=flaky');
	const search = main.getByLabel('Search threads');
	await expect(search).toHaveValue('flaky');
	await expect(rows).toHaveCount(1);
	const menu = page.getByRole('button', { name: 'Open the page list' });
	if (await menu.isVisible()) {
		await menu.click();
	}
	await page
		.getByRole('navigation', { name: 'Pages' })
		.locator('visible=true')
		.getByRole('link', { name: /^Threads/ })
		.click();
	await expect(page).not.toHaveURL(/[?&]q=/);
	await expect(search).toHaveValue('');
	await expect(rows).toHaveCount(all);
	await search.fill('login');
	await expect(page).toHaveURL(/[?&]q=login/);
	await expect(search).toBeFocused();
	await page.goBack();
	await expect(page).toHaveURL(/[?&]q=flaky/);
	await expect(search).toHaveValue('flaky');
	await expect(rows).toHaveCount(1);
	await search.focus();
	await page.goForward();
	await expect(page).toHaveURL(/[?&]q=login/);
	await expect(search).toHaveValue('login');
	expect(problems).toEqual([]);
});

test("a thread's Open goes to the terminal at its pane, which the demo turns off", async ({
	page
}) => {
	await visit(page, '/threads');
	const row = page
		.getByRole('main')
		.locator('li[data-state]')
		.filter({ hasText: /tmux main:/ });
	const target = (
		await row
			.first()
			.getByText(/^tmux main:/)
			.innerText()
	).replace(/^tmux /, '');
	await row.first().getByRole('link', { name: 'Open' }).click();

	await expect(page).toHaveURL(
		new RegExp(
			`/terminal\\?device=[^&]+&session=main&pane=${target.split(':')[1].replace('.', '\\.')}$`
		)
	);
	await expect(page.getByText('Terminals are turned off in this demo')).toBeVisible();
});

test('a viewer sees no titles or projects of threads', async ({ page }, info) => {
	const made = await page.request.post('/api/tokens', {
		headers: { 'x-bield': '1' },
		data: { name: `e2e-viewer-${info.project.name}-${Date.now()}`, role: 'viewer', days: 1 }
	});
	expect(made.ok()).toBe(true);
	const { token, secret } = await made.json();
	// Every request of the page goes as the viewer the token is.
	await page.route('**/api/**', (route) =>
		route.continue({
			headers: { ...route.request().headers(), authorization: `Bearer ${secret}` }
		})
	);
	try {
		const problems = await visit(page, '/threads');
		const main = page.getByRole('main');

		await expect(shown(page, /^claude · 7c1a3f20$/)).toBeVisible();
		// The MacBook's titles and projects, and a tmux pane, which only admins get.
		for (const hidden of [
			'Fix flaky login test',
			'Add retries to the webhook sender',
			'bield',
			'api-gateway',
			'dotfiles'
		]) {
			await expect(main.getByText(hidden, { exact: true })).toHaveCount(0);
		}
		await expect(main.getByText(/tmux|main:1\.0/)).toHaveCount(0);
		await expect(main.getByRole('button', { name: 'Stop' })).toHaveCount(0);
		await expect(main.getByRole('link', { name: 'Open' })).toHaveCount(0);
		expect(problems).toEqual([]);
	} finally {
		await page.unroute('**/api/**');
		await page.request.delete(`/api/tokens/${token.id}`, { headers: { 'x-bield': '1' } });
	}
});

test("a thread's Stop asks first, naming it and its machine, and the demo turns it off", async ({
	page
}) => {
	const problems = await visit(page, '/threads');
	const row = page
		.getByRole('main')
		.locator('section')
		.filter({ hasText: 'MacBook Pro' })
		.locator('li', { hasText: 'Fix flaky login test' });
	await row.getByRole('button', { name: 'Stop Fix flaky login test', exact: true }).click();
	const dialog = page.getByRole('dialog');
	await expect(dialog.getByRole('heading', { name: 'Stop Fix flaky login test?' })).toBeVisible();
	await expect(dialog.getByText('On MacBook Pro')).toBeVisible();
	await dialog.getByRole('button', { name: 'Stop', exact: true }).click();
	await expect(page.getByText('Stopping threads is turned off in this demo')).toBeVisible();
	await expect(dialog).toBeVisible();
	expect(problems.filter((p) => !p.includes('403'))).toEqual([]);
});

test("Settings' Check for updates finds the demo's made-up release", async ({ page }) => {
	const problems = await visit(page, '/settings');

	await expect(page.getByText(/You're on Bield /)).toBeVisible();
	await page.getByRole('button', { name: 'Check for updates' }).click();
	const result = page.getByRole('status').filter({ hasText: 'Checked' });
	await expect(result).toContainText(/Bield v\d+\.\d+\.\d+ is out\./);
	await expect(result).toContainText('Checked just now.');
	await expect(result.getByRole('link', { name: "What's new" })).toBeVisible();

	// Until the switch is saved, the button would go by the old setting.
	const button = page.getByRole('button', { name: 'Check for updates' });
	const toggle = page.getByRole('switch', { name: /Check for new releases/ });
	await toggle.click();
	await expect(button).toBeDisabled();
	await expect(page.getByRole('status').filter({ hasText: 'Save first.' })).toBeVisible();
	await toggle.click();
	await expect(button).toBeEnabled();
	expect(problems).toEqual([]);
});

test('the inference page shows every runner of the demo, and searches and filters them', async ({
	page
}) => {
	const problems = await visit(page, '/inference');
	const main = page.getByRole('main');
	const machine = (name: string) =>
		main.locator('section', { has: page.locator(`[data-machine="${name}"]`) });

	// A runner that went away counts for nothing.
	for (const [label, value] of [
		['Runners', '9'],
		['Models', '9'],
		['Loaded', '6']
	]) {
		await expect(main.locator('dt', { hasText: label }).locator('+ dd')).toHaveText(value);
	}
	// Bield's own machine has no agent, which the page says though others have runners.
	await expect(main.getByText(/needs an agent there to find its runners/)).toBeVisible();
	// Bield's /v1 is where the demo listens, and an admin can make a token for it.
	await expect(main.locator('code', { hasText: /^https?:\/\/[^/]+\/v1$/ })).toBeVisible();
	await expect(main.getByRole('button', { name: 'Copy address' })).toBeVisible();
	await expect(main.getByRole('link', { name: 'Make one in Settings' })).toHaveAttribute(
		'href',
		/\/settings\?tab=tokens$/
	);
	const desktop = machine('Desktop');
	await expect(desktop.getByText('brightwing:8b', { exact: true })).toBeVisible();
	await expect(desktop.getByText(/^\d+ requests? in the last hour/).first()).toBeVisible();
	await expect(desktop.getByText('served over SSH · found', { exact: false })).toBeVisible();
	await expect(desktop.getByText(':11434', { exact: true })).toBeVisible();
	await expect(desktop.getByText('ollama.service', { exact: true })).toBeVisible();
	await expect(desktop.locator('li[data-status="gone"]')).toContainText(/llama\.cpp.*went away/);
	await expect(desktop.locator('li[data-status="gone"]').getByRole('button')).toHaveCount(0);
	await expect(machine('New York VPS')).toContainText(
		"Needs its own API key; Bield can't use it yet."
	);
	await expect(machine('New York VPS')).toContainText('not served: it needs its own key');
	await expect(machine('NAS').locator('li[data-status="stopped"]')).toContainText(
		"not served: it isn't running"
	);
	await expect(machine('Frankfurt VPS')).toContainText('HTTP 502 from /v1/models');
	await expect(machine('Frankfurt VPS')).toContainText('not served: it answers with an error');
	await expect(machine('Work laptop').getByText(/^Stopped reporting, last seen/)).toBeVisible();
	await expect(machine('Work laptop').getByRole('button', { name: /^Stop / })).toHaveCount(0);

	await main.getByLabel('Search models').fill('BRIGHTWING');
	await expect(page).toHaveURL(/[?&]q=BRIGHTWING/);
	await expect(main.locator('section')).toHaveCount(1);
	await expect(desktop.getByText('tallfern-coder:14b')).toHaveCount(0);

	await main.getByLabel('Search models').fill('');
	await main.getByLabel('State').selectOption('gone');
	await expect(page).toHaveURL(/[?&]state=gone/);
	await expect(main.locator('li[data-status]')).toHaveCount(1);

	await page.goto('/inference?kind=nothing');
	await main.getByRole('button', { name: 'Show every runner' }).click();
	await expect(page).toHaveURL(/\/inference$/);
	await expect(main.locator('section').first()).toBeVisible();
	expect(problems).toEqual([]);
});

test('the inference page starts and stops services and containers, which is off in the demo', async ({
	page
}) => {
	await visit(page, '/inference');
	const main = page.getByRole('main');
	const dialog = page.getByRole('dialog');

	// LM Studio is a desktop app.
	await expect(main.getByRole('button', { name: /LM Studio/ })).toHaveCount(0);
	await expect(
		main.getByText(/Bield can't start or stop it: it isn't a systemd service or Docker container/)
	).not.toHaveCount(0);

	await main.getByRole('button', { name: 'Start Ollama on NAS' }).click();
	await expect(dialog).toContainText('Starts the systemd service ollama.service.');
	await dialog.getByRole('button', { name: 'Cancel' }).click();
	await expect(dialog).toHaveCount(0);

	await main.getByRole('button', { name: 'Stop Ollama on Desktop' }).click();
	await expect(dialog).toContainText('Stops the systemd service ollama.service.');
	await dialog.getByRole('button', { name: 'Stop', exact: true }).click();
	await expect(
		page.getByText('Starting and stopping model runners is turned off in this demo')
	).toBeVisible();
	await expect(dialog).toBeVisible();
});

test('the inference page says when the switch is off or nothing is found', async ({ page }) => {
	let list = { find: false, leftOut: [], runners: [] };
	await page.route('**/api/inference', (route) => route.fulfill({ json: list }));
	const problems = await visit(page, '/inference');
	const main = page.getByRole('main');

	await expect(main.getByText("Bield isn't looking for model runners")).toBeVisible();
	await main.getByRole('link', { name: 'Open Settings' }).click();
	await expect(page).toHaveURL(/\/settings\?tab=inference$/);
	await expect(page.getByRole('switch', { name: /Find local model runners/ })).toBeChecked();

	list = { ...list, find: true };
	await page.goto('/inference');
	await expect(main.getByText('No runners found')).toBeVisible();
	await expect(main.getByText(/Bield looks for Ollama, LM Studio, vLLM/)).toBeVisible();
	await expect(main.getByText(/needs an agent there to find its runners/)).toBeVisible();
	await expect(main.getByRole('button', { name: 'Install the agent' })).toBeVisible();
	expect(problems).toEqual([]);
});

test('the install dialog on the machine Bield runs on says when its agent reports', async ({
	page
}) => {
	// The stream sends one snapshot and ends, so the page connects again for the next.
	let enrolledAt: string | null = null;
	await page.route('**/api/stream', async (route) => {
		const snap = await (await page.request.get('/api/snapshot')).json();
		if (enrolledAt) {
			const hub = snap.devices.find((d: { measuredBy?: string }) => d.measuredBy === 'hub');
			hub.agent = { version: '1.7.0', enrolledAt, lastSeen: snap.generatedAt };
		}
		await route.fulfill({
			contentType: 'text/event-stream',
			body: `event: snapshot\ndata: ${JSON.stringify(snap)}\n\n`
		});
	});
	const problems = await visit(page, '/inference');
	const main = page.getByRole('main');

	await main.getByRole('button', { name: 'Install the agent' }).click();
	const dialog = page.getByRole('dialog');
	await expect(dialog.getByText('Waiting for a machine to enroll')).toBeVisible();
	enrolledAt = new Date(Date.now() + 60_000).toISOString();
	await expect(dialog.getByText(/is reporting\./)).toBeVisible({ timeout: 15_000 });
	await dialog.getByRole('button', { name: 'Done' }).click();
	await expect(main.getByText(/needs an agent there to find its runners/)).toHaveCount(0);
	expect(problems.filter((p) => !p.includes('/api/stream'))).toEqual([]);
});

test('an admin adds ports for model runners, and old agents are named', async ({ page }) => {
	await page.route('**/api/stream', async (route) => {
		const snap = await (await page.request.get('/api/snapshot')).json();
		const desktop = snap.devices.find((d: { name: string }) => d.name === 'Desktop');
		desktop.agent.version = '1.7.1';
		desktop.settings.runnerPorts = [9000];
		await route.fulfill({
			contentType: 'text/event-stream',
			body: `event: snapshot\ndata: ${JSON.stringify(snap)}\n\n`
		});
	});
	await visit(page, '/inference');
	const main = page.getByRole('main');
	const note = main.getByText(/^Desktop has extra ports to look at, but its agent 1\.7\.1/);
	await expect(note).toBeVisible();
	await note.getByRole('link', { name: 'Update it' }).click();

	await main.getByRole('button', { name: 'Edit' }).click();
	const dialog = page.getByRole('dialog');
	const ports = dialog.getByLabel('Extra ports for model runners');
	await expect(ports).toHaveValue('9000');
	await expect(dialog.getByText(/Its agent is version 1\.7\.1, which ignores these/)).toBeVisible();
	await ports.fill('9000, 70000');
	await expect(dialog.getByText('Ports are numbers from 1 to 65535')).toBeVisible();
	await expect(dialog.getByRole('button', { name: 'Save' })).toBeDisabled();

	await ports.fill('9001, 9000');
	const saved = page.waitForRequest((r) => r.method() === 'PUT' && r.url().endsWith('/settings'));
	await page.route('**/api/devices/*/settings', (route) =>
		route.fulfill({ json: { displayName: '', runnerPorts: [9000, 9001] } })
	);
	await dialog.getByRole('button', { name: 'Save' }).click();
	expect((await saved).postDataJSON().runnerPorts).toEqual([9001, 9000]);
	await expect(dialog).toHaveCount(0);
});

test('an admin has a machine measured by its node_exporter', async ({ page }) => {
	await page.route('**/api/stream', async (route) => {
		const snap = await (await page.request.get('/api/snapshot')).json();
		const desktop = snap.devices.find((d: { name: string }) => d.name === 'Desktop');
		delete desktop.agent;
		desktop.measuredBy = 'node_exporter';
		desktop.exporter = {
			lastSeen: new Date().toISOString(),
			stale: false,
			error: 'nothing listens on port 9200 at its tailnet address'
		};
		desktop.settings.exporterPort = 9200;
		await route.fulfill({
			contentType: 'text/event-stream',
			body: `event: snapshot\ndata: ${JSON.stringify(snap)}\n\n`
		});
	});
	await visit(page, '/devices');
	const main = page.getByRole('main');
	await main.getByRole('link', { name: 'Desktop' }).first().click();
	await expect(main.getByText('from node_exporter')).toBeVisible();

	await main.getByRole('button', { name: 'Edit' }).click();
	const dialog = page.getByRole('dialog');
	const port = dialog.getByLabel('node_exporter port');
	await expect(port).toHaveValue('9200');
	await expect(dialog.getByText(/last try failed: nothing listens on port 9200/)).toBeVisible();
	await port.fill('70000');
	await expect(dialog.getByRole('alert')).toBeVisible();
	await expect(dialog.getByRole('button', { name: 'Save' })).toBeDisabled();

	await port.fill('9100');
	const saved = page.waitForRequest((r) => r.method() === 'PUT' && r.url().endsWith('/settings'));
	await page.route('**/api/devices/*/settings', (route) =>
		route.fulfill({ json: { displayName: '', exporterPort: 9100 } })
	);
	await dialog.getByRole('button', { name: 'Save' }).click();
	expect((await saved).postDataJSON().exporterPort).toBe(9100);
	await expect(dialog).toHaveCount(0);
});

test('a viewer sees no ports, processes, units or containers of runners', async ({
	page
}, info) => {
	const made = await page.request.post('/api/tokens', {
		headers: { 'x-bield': '1' },
		data: {
			name: `e2e-models-${info.project.name}-${Date.now()}`,
			role: 'viewer',
			days: 1
		}
	});
	expect(made.ok()).toBe(true);
	const { token, secret } = await made.json();
	await page.route('**/api/**', (route) =>
		route.continue({
			headers: { ...route.request().headers(), authorization: `Bearer ${secret}` }
		})
	);
	try {
		const problems = await visit(page, '/inference');
		const main = page.getByRole('main');

		await expect(main.getByText('brightwing:8b', { exact: true })).toBeVisible();
		await expect(main.getByText(/^:\d+$/)).toHaveCount(0);
		for (const hidden of ['ollama.service', 'llama-swap.service', 'python3', 'vllm', 'localai']) {
			await expect(main.getByText(hidden, { exact: true })).toHaveCount(0);
		}
		// Only admins make API tokens.
		await expect(main.getByText('Ask an admin for one.')).toBeVisible();
		await expect(main.getByRole('link', { name: 'Make one in Settings' })).toHaveCount(0);
		expect(problems).toEqual([]);
	} finally {
		await page.unroute('**/api/**');
		await page.request.delete(`/api/tokens/${token.id}`, { headers: { 'x-bield': '1' } });
	}
});

test('the Docker page lists containers, and its actions are off', async ({ page }) => {
	await visit(page, '/devices');
	await deviceLink(page, 'NAS').click();
	await page.getByRole('main').getByRole('link', { name: 'Docker' }).first().click();

	// A wide screen opens it beside the list, and a phone on a page of its own.
	await shown(page, 'jellyfin', true).click();
	await expect(
		page.getByRole('button', { name: /Restart/ }).locator('visible=true')
	).toBeDisabled();
});

for (const [path, what] of [
	['/terminal', 'Terminals'],
	['/files', 'Files']
] as const) {
	test(`${path} says it is turned off`, async ({ page }) => {
		await visit(page, path);

		await expect(page.getByText(`${what} are turned off in this demo`)).toBeVisible();
	});
}

test('another site can frame the map if an admin allows it, and nothing else', async ({
	page,
	baseURL
}, info) => {
	test.skip(info.project.name !== 'desktop', 'both projects would change the same setting');

	// A dashboard on another origin, which frames the page its own path names.
	const dashboard = createServer((req, res) => {
		res.setHeader('Content-Type', 'text/html');
		res.end(`<iframe src="${baseURL}${req.url}" width="400" height="700"></iframe>`);
	});
	await new Promise<void>((done) => dashboard.listen(0, '127.0.0.1', done));
	const site = `http://127.0.0.1:${(dashboard.address() as AddressInfo).port}`;
	const allow = async (frameOrigins: string[]) => {
		const res = await page.request.patch('/api/settings', {
			headers: { 'X-Bield': '1' },
			data: { general: { frameOrigins } }
		});
		expect(res.ok()).toBe(true);
	};
	const map = page.frameLocator('iframe');
	/** Opens the dashboard with a page of Bield's that the browser has to refuse. */
	const refused = async (path: string) => {
		const refusal = page.waitForEvent('console', (m) => m.text().includes('frame-ancestors'));
		await page.goto(site + path);
		await refusal;
		await expect(map.getByRole('heading')).toHaveCount(0);
	};

	try {
		await refused('/embed/map');

		await allow([site]);
		await page.emulateMedia({ colorScheme: 'light' });
		await page.goto(`${site}/embed/map`);
		await expect(map.getByRole('heading', { name: 'Network' })).toBeVisible();
		await expect(map.getByRole('link', { name: 'NAS' })).toBeVisible();
		await expect(map.locator('html')).toHaveAttribute('data-theme', 'light');
		await expect(map.getByRole('navigation')).toHaveCount(0);
		// The browser checks who frames Bield only when a page loads, so a link
		// that stayed in the frame would take the terminal in with it.
		expect(await map.locator('a').count()).toBeGreaterThan(5);
		await expect(map.locator('a:not([target="_blank"])')).toHaveCount(0);
		const opened = page.waitForEvent('popup');
		await map.getByRole('link', { name: 'NAS' }).click();
		await expect((await opened).getByRole('heading', { name: 'NAS' }).first()).toBeVisible();
		await expect(map.getByRole('heading', { name: 'Network' })).toBeVisible();

		await page.goto(`${site}/embed/map?theme=dark`);
		await expect(map.locator('html')).toHaveAttribute('data-theme', 'dark');
		await expect(map.locator('html')).not.toHaveAttribute('data-healthy');
		const lamp = map.locator('a .bg-healthy').first();
		await expect(lamp).toHaveCSS('background-color', 'rgb(221, 231, 243)');
		await page.goto(`${site}/embed/map?theme=dark&healthy=green`);
		await expect(lamp).toHaveCSS('background-color', 'rgb(108, 191, 126)');
		await refused('/');
		await refused('/terminal');
	} finally {
		await allow([]);
		dashboard.close();
	}
});
