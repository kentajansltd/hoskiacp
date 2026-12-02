<script>
	import { goto } from '$app/navigation';
	import { session } from '$lib/session.svelte.js';
	import { post } from '$lib/api.js';

	let username = $state('');
	let password = $state('');
	let error = $state('');
	let busy = $state(false);

	async function submit(e) {
		e.preventDefault();
		error = '';
		busy = true;
		try {
			const res = await post('/auth/login', { username, password });
			session.user = res.user;
			session.csrf = res.csrf;
			password = '';
			goto('/');
		} catch (err) {
			error = err.message;
		} finally {
			busy = false;
		}
	}
</script>

<div class="wrap">
	<form class="card" onsubmit={submit}>
		<h1>HoskiaCP</h1>
		{#if error}<div class="error">{error}</div>{/if}
		<label>Kullanıcı adı <input bind:value={username} autocomplete="username" required /></label>
		<label>Şifre <input type="password" bind:value={password} autocomplete="current-password" required /></label>
		<button class="primary" disabled={busy}>{busy ? 'Giriş yapılıyor…' : 'Giriş yap'}</button>
	</form>
</div>

<style>
	.wrap { min-height: 100vh; display: grid; place-items: center; padding: 1rem; }
	form { width: 100%; max-width: 360px; }
	button { width: 100%; margin-top: .5rem; }
</style>
