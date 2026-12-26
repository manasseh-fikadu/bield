// Names for Tailscale's relays. On its own, since only a device's page needs them.

/** Where Tailscale's relays are, by the codes it gives them. */
const relayCities: Record<string, string> = {
	ams: 'Amsterdam',
	bom: 'Mumbai',
	dbi: 'Dubai',
	den: 'Denver',
	dfw: 'Dallas',
	fra: 'Frankfurt',
	hel: 'Helsinki',
	hkg: 'Hong Kong',
	iad: 'Ashburn',
	jnb: 'Johannesburg',
	lax: 'Los Angeles',
	lhr: 'London',
	mad: 'Madrid',
	mia: 'Miami',
	nai: 'Nairobi',
	nue: 'Nuremberg',
	nyc: 'New York City',
	ord: 'Chicago',
	par: 'Paris',
	sao: 'São Paulo',
	sea: 'Seattle',
	sfo: 'San Francisco',
	sin: 'Singapore',
	syd: 'Sydney',
	tok: 'Tokyo',
	tor: 'Toronto',
	waw: 'Warsaw'
};

/** A relay by its city, such as "Frankfurt (fra)", or by its code alone if it isn't one of Tailscale's. */
export function relayName(code: string | undefined): string | undefined {
	const city = code && relayCities[code];
	return city ? `${city} (${code})` : code;
}
