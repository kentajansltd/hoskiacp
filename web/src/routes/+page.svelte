<script>
	import { onMount } from 'svelte';
	import { session } from '$lib/session.svelte.js';
	import { get } from '$lib/api.js';

	let stats = $state(null);
	let error = $state('');

	onMount(async () => {
		if (session.user?.role !== 'admin') return;
		try {
			const [users, packages, jobs] = await Promise.all([get('/users'), get('/packages'), get('/jobs?limit=200')]);
			const failed = jobs.data.filter((j) => j.status !== 'succeeded' && j.status !== 'running').length;
			stats = {
				users: users.data.filter((u) => u.role === 'user').length,
				admins: users.data.filter((u) => u.role === 'admin').length,
				packages: packages.data.length,
				failed
			};
		} catch (e) {
			error = e.message;
		}
	});
</script>

<h1>Hoş geldiniz, {session.user.name}</h1>
{#if error}<div class="error">{error}</div>{/if}

{#if session.user.role === 'admin'}
	{#if stats}
		<div class="tiles">
			<a class="card tile" href="/users"><span class="n">{stats.users}</span><span class="muted">kullanıcı</span></a>
			<a class="card tile" href="/users"><span class="n">{stats.admins}</span><span class="muted">yönetici</span></a>
			<a class="card tile" href="/packages"><span class="n">{stats.packages}</span><span class="muted">paket</span></a>
			<a class="card tile" href="/jobs"><span class="n">{stats.failed}</span><span class="muted">başarısız iş (son 200)</span></a>
		</div>
	{/if}
{:else}
	<div class="card">
		<p>Paketiniz: <strong>{session.user.package}</strong> · PHP {session.user.php_version}</p>
		<p class="muted">Web siteleri, veritabanları ve SSL sonraki sürümlerde bu ekrana eklenecek.</p>
	</div>
{/if}

<style>
	.tiles { display: grid; grid-template-columns: repeat(auto-fill, minmax(180px, 1fr)); gap: 1rem; }
	.tile { display: flex; flex-direction: column; color: var(--text); }
	.n { font-size: 2rem; font-weight: 700; }
</style>
