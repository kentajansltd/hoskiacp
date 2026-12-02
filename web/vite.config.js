import { sveltekit } from '@sveltejs/kit/vite';
import { defineConfig } from 'vite';

export default defineConfig({
	plugins: [sveltekit()],
	server: {
		// npm run dev: forward API calls to a local hoskia-web.
		proxy: { '/api': 'http://127.0.0.1:8083' }
	}
});
