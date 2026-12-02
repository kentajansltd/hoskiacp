import adapter from '@sveltejs/adapter-static';

/** @type {import('@sveltejs/kit').Config} */
export default {
	kit: {
		// The build is embedded in the Go binary (internal/webui).
		adapter: adapter({
			pages: '../internal/webui/dist',
			assets: '../internal/webui/dist',
			fallback: 'index.html',
			strict: false
		}),
		alias: { $lib: 'src/lib' }
	}
};
