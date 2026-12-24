// The account menu can paint healthy status green, and so can the address of
// the map in another dashboard. Off, nothing changes.

/** Where this browser keeps the switch. Not a hub setting. */
export const healthyGreenKey = 'bield.healthy.green';

/**
 * `data-healthy` on `<html>`, or null to leave the lamp.
 * The map in another dashboard goes by `?healthy=` in its address, since the
 * browser keeps a framed page's storage apart from Bield's own tab.
 */
export function healthyAttribute(
	enabled: boolean,
	routeId: string | null | undefined,
	param: string | null
): 'green' | null {
	const green = routeId === '/embed/map' ? param === 'green' : enabled;
	return green ? 'green' : null;
}
