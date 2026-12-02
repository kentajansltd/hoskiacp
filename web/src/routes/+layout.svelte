<script>
	import '../app.css';
	import { onMount } from 'svelte';
	import { goto } from '$app/navigation';
	import { page } from '$app/state';
	import { session } from '$lib/session.svelte.js';
	import { get, post } from '$lib/api.js';

	let { children } = $props();

	onMount(async () => {
		try {
			const me = await get('/auth/me');
			session.user = me.user;
			session.csrf = me.csrf;
		} catch {
			session.user = null;
		}
		session.loaded = true;
	});

	$effect(() => {
		if (!session.loaded) return;
		const onLogin = page.url.pathname === '/login';
		if (!session.user && !onLogin) goto('/login');
		if (session.user && onLogin) goto('/');
	});

	const isAdmin = $derived(session.user?.role === 'admin');
	const links = $derived(
		isAdmin
			? [
					['/', 'Özet'],
					['/users', 'Kullanıcılar'],
					['/sites', 'Siteler'],
					['/packages', 'Paketler'],
					['/jobs', 'İşler'],
					['/audit', 'Denetim kaydı']
				]
			: [
					['/', 'Özet'],
					['/sites', 'Siteler']
				]
	);

	async function logout() {
		try {
			await post('/auth/logout');
		} finally {
			session.user = null;
			session.csrf = '';
			goto('/login');
		}
	}
</script>

{#if !session.loaded}
	<p class="loading muted">Yükleniyor…</p>
{:else if session.user}
	<div class="shell">
		<aside>
			<div class="brand">HoskiaCP</div>
			<nav>
				{#each links as [href, label]}
					<a {href} class:active={page.url.pathname === href}>{label}</a>
				{/each}
			</nav>
			<div class="who">
				<a href="/account">{session.user.name}</a>
				<span class="muted">{session.user.role === 'admin' ? 'yönetici' : 'kullanıcı'}</span>
				<button onclick={logout}>Çıkış</button>
			</div>
		</aside>
		<main>{@render children()}</main>
	</div>
{:else if page.url.pathname === '/login'}
	{@render children()}
{/if}

<style>
	.loading { padding: 2rem; }
	.shell { display: grid; grid-template-columns: 220px 1fr; min-height: 100vh; }
	aside { background: var(--panel); border-right: 1px solid var(--line); padding: 1.25rem 1rem; display: flex; flex-direction: column; gap: 1.5rem; }
	.brand { font-weight: 700; font-size: 1.15rem; }
	nav { display: flex; flex-direction: column; gap: .15rem; }
	nav a { color: var(--text); padding: .45rem .6rem; border-radius: 6px; }
	nav a.active, nav a:hover { background: var(--bg); }
	.who { margin-top: auto; display: flex; flex-direction: column; gap: .35rem; align-items: flex-start; }
	main { padding: 1.75rem 2rem; max-width: 1200px; width: 100%; }
	@media (max-width: 760px) {
		.shell { grid-template-columns: 1fr; }
		aside { border-right: 0; border-bottom: 1px solid var(--line); }
		main { padding: 1rem; }
	}
</style>
