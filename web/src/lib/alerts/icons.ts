import CircleAlert from '@lucide/svelte/icons/circle-alert';
import Info from '@lucide/svelte/icons/info';
import OctagonAlert from '@lucide/svelte/icons/octagon-alert';
import type { AlertSeverity } from '#lib/api/types.js';
import type { Icon } from '#lib/icon.js';

export const severityIcons: Record<AlertSeverity, Icon> = {
	critical: OctagonAlert,
	warning: CircleAlert,
	info: Info
};
