// SPDX-License-Identifier: MIT
'use strict';
'require view';
'require rpc';
'require poll';

var status = rpc.declare({ object: 'bield', method: 'status', reject: true });
var configure = rpc.declare({
	object: 'bield', method: 'configure', params: [ 'hub', 'interval', 'device', 'enabled' ], reject: true
});
var enroll = rpc.declare({ object: 'bield', method: 'enroll', params: [ 'hub', 'code' ], reject: true });
var unenroll = rpc.declare({ object: 'bield', method: 'unenroll', reject: true });

// Parse locally so the pasted command never leaves the browser. The agent
// validates the reviewed URL and code again before contacting the hub.
function parseInstall(text) {
	var match = /^curl\s+-fsSL\s+(['"]?)(https?:\/\/[a-zA-Z0-9][a-zA-Z0-9.-]*(?::[0-9]+)?)\/api\/agent\/install\/([A-Z2-7]{1,128})\1\s*\|\s*bash$/.exec(text);
	return match && { hub: match[2], code: match[3] };
}

function row(label, control, hint) {
	return E('div', { 'class': 'cbi-value' }, [
		E('label', { 'class': 'cbi-value-title', 'for': control.id }, [ label ]),
		E('div', { 'class': 'cbi-value-field' }, [
			control,
			hint ? E('div', { 'class': 'cbi-value-description' }, [ hint ]) : ''
		])
	]);
}

return view.extend({
	load: function() { return status(); },

	render: function(data) {
		var writable = L.hasViewPermission();
		var fields = [
			[ 'summary', _('Reporting') ], [ 'result', _('Last result') ],
			[ 'attempt', _('Last attempt') ], [ 'success', _('Last accepted heartbeat') ],
			[ 'network', _('Traffic device') ], [ 'version', _('Agent version') ]
		];
		var values = {};
		var table = E('table', { 'class': 'table' }, fields.map(function(field) {
			values[field[0]] = E('td', { 'class': 'td' });
			return E('tr', { 'class': 'tr' }, [
				E('th', { 'class': 'th left', 'style': 'width:35%' }, [ field[1] ]), values[field[0]]
			]);
		}));

		var summary = E('div', { 'class': 'cbi-section' }, [ E('h3', {}, [ _('Status') ]), table ]);
		var hub = E('input', { id: 'bield-hub', type: 'text', 'class': 'cbi-input-text',
			placeholder: 'https://bield.example.ts.net', maxlength: 260, value: data.hub });
		var interval = E('input', { id: 'bield-interval', type: 'number', min: 10, max: 60,
			'class': 'cbi-input-text', value: data.interval });
		var device = E('input', { id: 'bield-device', type: 'text', 'class': 'cbi-input-text',
			placeholder: _('Automatic'), maxlength: 15, value: data.device });
		var enabled = E('input', { id: 'bield-enabled', type: 'checkbox' });
		enabled.checked = data.enabled === '1';
		var command = E('input', { id: 'bield-command', type: 'password', 'class': 'cbi-input-text',
			style: 'width:30em;max-width:100%', placeholder: _('Paste the Linux command'), maxlength: 2048, autocomplete: 'new-password' });
		var target = E('input', { id: 'bield-target', type: 'text', 'class': 'cbi-input-text',
			style: 'width:30em;max-width:100%', maxlength: 260, value: data.hub, placeholder: 'https://bield.example.ts.net' });
		var code = E('input', { id: 'bield-code', type: 'password', 'class': 'cbi-input-text',
			style: 'width:30em;max-width:100%', maxlength: 128, autocomplete: 'new-password' });
		var message = E('p', { role: 'status', 'aria-live': 'polite' });
		var busy = false;

		var reviewing = false;
		function review(origin, value) {
			reviewing = true;
			target.value = origin;
			code.value = value;
			command.value = '';
			message.textContent = '';
			update();
		}

		function update() {
			var paired = data.enrolled === '1';
			var active = data.enabled === '1';
			values.summary.textContent = !paired ? _('Not enrolled') : !active ? _('Paused') :
				data.running === 'true' ? _('Running') : _('Stopped');
			fields.slice(1).forEach(function(f) { values[f[0]].textContent = data[f[0]] || '—'; });
			if (paired) {
				hub.value = data.hub;
				reviewing = false;
				command.value = code.value = '';
			}
			hub.disabled = busy || paired;
			enabled.disabled = interval.disabled = device.disabled = save.disabled = busy;
			summary.style.display = paired || !writable || !active ? '' : 'none';
			settings.style.display = paired || !active ? '' : 'none';
			pair.style.display = paired || !active ? 'none' : '';
			paste.style.display = reviewing ? 'none' : '';
			details.style.display = reviewing ? '' : 'none';
			remove.style.display = paired ? '' : 'none';
			remove.disabled = command.disabled = target.disabled = code.disabled = busy;
			add.disabled = busy || !target.value.trim() || !code.value.trim();
		}

		function refresh() {
			return status().then(function(current) {
				data = current;
				update();
			}, function() {
				values.summary.textContent = _('Status unavailable');
			});
		}

		function action(fn) {
			if (busy) return;
			busy = true;
			update();
			message.textContent = _('Working…');
			return fn().then(function(reply) {
				message.textContent = reply.message || _('No response from the agent.');
				if (reply.ok) {
					code.value = '';
					hub.value = hub.value.trim().replace(/\/$/, '');
					device.value = device.value.trim();
				}
			}).catch(function() {
				message.textContent = _('Request failed. Check status before trying again.');
			}).then(function() {
				busy = false;
				return refresh();
			});
		}

		function button(text, style, handler) {
			return E('button', { type: 'button', 'class': 'cbi-button ' + style, click: handler }, [ text ]);
		}

		var save = button(_('Save settings'), 'cbi-button-apply', function() {
			return action(function() {
				return configure(hub.value.trim(), interval.value, device.value.trim(), enabled.checked ? '1' : '0');
			});
		});
		var add = button(_('Enroll and start'), 'cbi-button-action', function() {
			var origin = target.value.trim().replace(/\/$/, '');
			var value = code.value.trim();
			if (!/^https?:\/\/[a-zA-Z0-9][a-zA-Z0-9.-]*(?::[0-9]+)?$/.test(origin) ||
				!/^[A-Z2-7]{1,128}$/.test(value)) {
				message.textContent = _('Check the hub URL and enrollment code.');
				return;
			}
			var question = _('Send this enrollment code to %s?').format(origin);
			if (data.hub && data.hub !== origin)
				question = _('This will replace the saved hub %s.').format(data.hub) + '\n' + question;
			if (!window.confirm(question)) return;
			code.value = '';
			return action(function() { return enroll(origin, value); });
		});
		var remove = button(_('Unenroll'), 'cbi-button-negative', function() {
			if (window.confirm(_('Stop reporting and revoke this router’s enrollment?')))
				return action(unenroll);
		});
		command.addEventListener('input', function() {
			var text = command.value.trim();
			var parsed = parseInstall(text);
			if (parsed) review(parsed.hub, parsed.code);
			else message.textContent = text ? _('Paste the full Linux command or enter the details manually.') : '';
		});
		var paste = E('div', {}, [
			row(_('Install command'), command,
				_('Copy the Linux command from Bield → Agents → Add agent. You can review the details before enrollment.')),
			button(_('Enter details manually'), '', function() { review(data.hub, ''); })
		]);
		var details = E('div', {}, [
			row(_('Hub URL'), target, _('Check that this is your Bield hub.')),
			row(_('Enrollment code'), code),
			add, ' ', button(_('Start over'), '', function() {
				if (busy) return;
				reviewing = false;
				code.value = message.textContent = '';
				update();
				command.focus();
			})
		]);
		var pair = E('div', { 'class': 'cbi-section' }, [ E('h3', {}, [ _('Connect this router') ]), paste, details ]);
		[ code, target ].forEach(function(input) {
			input.addEventListener('input', update);
			input.addEventListener('change', update);
		});
		var settings = E('div', { 'class': 'cbi-section' }, [
				E('h3', {}, [ _('Settings') ]),
				row(_('Enable reporting'), enabled, _('Clear to pause without losing enrollment.')),
				row(_('Hub URL'), hub, _('Use the trusted Tailscale address, including the port. Unenroll to change it.')),
				row(_('Interval (seconds)'), interval, _('10 to 60 seconds. The default is 15.')),
				row(_('Traffic device'), device, _('Leave blank for the default IPv4 route, or enter a device such as eth0.')),
				save, ' ', remove
		]);
		update();
		poll.add(function() { if (!busy) return refresh(); }, 5);
		return E('div', {}, [
			E('h2', {}, [ _('Bield') ]),
			writable ? pair : '',
			writable ? message : '',
			summary,
			writable ? settings : ''
		]);
	},

	handleSave: null,
	handleSaveApply: null,
	handleReset: null
});
