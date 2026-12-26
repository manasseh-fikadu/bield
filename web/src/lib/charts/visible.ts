/**
 * Calls `run` when el comes on screen and then every `ms` milliseconds while it
 * stays there, so a long list doesn't load every row. Returns what stops it.
 */
export function whileVisible(el: Element, run: () => void, ms: number): () => void {
	let timer: ReturnType<typeof setInterval> | undefined;
	const watch = new IntersectionObserver(([entry]) => {
		clearInterval(timer);
		if (entry.isIntersecting) {
			run();
			timer = setInterval(run, ms);
		}
	});
	watch.observe(el);
	return () => {
		clearInterval(timer);
		watch.disconnect();
	};
}
