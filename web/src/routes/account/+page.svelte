<script>
	import { session } from '$lib/session.svelte.js';
	import { post } from '$lib/api.js';

	let current = $state('');
	let next = $state('');
	let again = $state('');
	let error = $state('');
	let notice = $state('');
	let busy = $state(false);

	async function submit(e) {
		e.preventDefault();
		error = notice = '';
		if (next !== again) {
			error = 'Yeni şifreler eşleşmiyor.';
			return;
		}
		busy = true;
		try {
			await post('/auth/password', { current_password: current, password: next });
			notice = 'Şifreniz değişti. Diğer cihazlardaki oturumlar kapatıldı.';
			current = next = again = '';
		} catch (err) {
			error = err.message;
		} finally {
			busy = false;
		}
	}
</script>

<h1>Hesabım</h1>
<div class="card">
	<p><strong>{session.user.name}</strong> · {session.user.email}</p>
	{#if session.user.role === 'user'}<p class="muted">Paket: {session.user.package}</p>{/if}
</div>

<form class="card narrow" onsubmit={submit}>
	<h2>Panel şifresini değiştir</h2>
	{#if error}<div class="error">{error}</div>{/if}
	{#if notice}<div class="notice">{notice}</div>{/if}
	<label>Mevcut şifre <input type="password" bind:value={current} required autocomplete="current-password" /></label>
	<label>Yeni şifre <input type="password" bind:value={next} required minlength="10" autocomplete="new-password" /></label>
	<label>Yeni şifre (tekrar) <input type="password" bind:value={again} required minlength="10" autocomplete="new-password" /></label>
	<p class="muted">En az 10 karakter; büyük harf, küçük harf ve rakam içermeli.</p>
	<button class="primary" disabled={busy}>Kaydet</button>
</form>

<style>
	.narrow { max-width: 480px; }
</style>
