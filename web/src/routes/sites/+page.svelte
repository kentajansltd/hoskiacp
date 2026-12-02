<script>
	import { onMount } from 'svelte';
	import { session } from '$lib/session.svelte.js';
	import { get, post, del, fmtDate } from '$lib/api.js';

	const isAdmin = $derived(session.user?.role === 'admin');

	let sites = $state([]);
	let users = $state([]);
	let packages = $state([]);
	let filterUser = $state('');
	let error = $state('');
	let notice = $state('');
	let busy = $state(false);
	let showForm = $state(false);
	let form = $state({ user: '', domain: '', aliases: '', www: true });
	let confirmDelete = $state('');
	let aliasFor = $state('');
	let newAlias = $state('');

	// Limits for the current user (users see their own package).
	const myPackage = $derived(packages.find((p) => p.name === session.user?.package));

	async function load() {
		try {
			const q = isAdmin && filterUser ? '?user=' + encodeURIComponent(filterUser) : '';
			const reqs = [get('/sites' + q), get('/packages')];
			if (isAdmin) reqs.push(get('/users'));
			const [s, p, u] = await Promise.all(reqs);
			sites = s.data;
			packages = p.data;
			if (u) users = u.data.filter((x) => x.role === 'user' && x.status === 'active');
		} catch (e) {
			error = e.message;
		}
	}
	onMount(load);

	function fail(e) {
		error = e.jobId ? `${e.message} (ayrıntı: İşler → #${e.jobId})` : e.message;
		notice = '';
	}

	function splitAliases(s) {
		return s
			.split(/[\s,]+/)
			.map((x) => x.trim())
			.filter(Boolean);
	}

	async function create(ev) {
		ev.preventDefault();
		busy = true;
		error = notice = '';
		try {
			const body = { domain: form.domain, aliases: splitAliases(form.aliases), no_www: !form.www };
			if (isAdmin) body.user = form.user;
			const res = await post('/sites', body);
			notice = `${res.data.domain} oluşturuldu (iş #${res.job_id}). nginx birkaç saniye içinde yeniden yüklenir.`;
			form = { user: form.user, domain: '', aliases: '', www: true };
			showForm = false;
			await load();
		} catch (e) {
			fail(e);
		} finally {
			busy = false;
		}
	}

	async function remove(domain) {
		busy = true;
		error = notice = '';
		try {
			const res = await del('/sites/' + encodeURIComponent(domain));
			notice = `${domain} ve dosyaları silindi (iş #${res.job_id}).`;
			confirmDelete = '';
			await load();
		} catch (e) {
			fail(e);
		} finally {
			busy = false;
		}
	}

	async function addAlias(ev) {
		ev.preventDefault();
		busy = true;
		error = notice = '';
		try {
			const res = await post(`/sites/${encodeURIComponent(aliasFor)}/aliases`, { alias: newAlias });
			notice = `${newAlias}, ${aliasFor} sitesine eklendi (iş #${res.job_id}).`;
			aliasFor = '';
			newAlias = '';
			await load();
		} catch (e) {
			fail(e);
		} finally {
			busy = false;
		}
	}

	async function removeAlias(domain, alias) {
		busy = true;
		error = notice = '';
		try {
			const res = await del(`/sites/${encodeURIComponent(domain)}/aliases/${encodeURIComponent(alias)}`);
			notice = `${alias} kaldırıldı (iş #${res.job_id}).`;
			await load();
		} catch (e) {
			fail(e);
		} finally {
			busy = false;
		}
	}

	// The API sends Unicode forms of punycode (xn--) names for display.
	const show = (s) => s.display || s.domain;
	const showAlias = (s, i) => s.aliases_display?.[i] || s.aliases[i];

	const statusClass = (s) => (s === 'active' ? 'ok' : s === 'deleting' ? 'bad' : 'warn');
	const statusText = { active: 'aktif', provisioning: 'hazırlanıyor', deleting: 'siliniyor' };
</script>

<div class="row">
	<h1>Web siteleri</h1>
	<span class="spacer"></span>
	{#if isAdmin}
		<select class="filter" bind:value={filterUser} onchange={load} aria-label="Kullanıcıya göre süz">
			<option value="">Tüm kullanıcılar</option>
			{#each users as u}<option value={u.name}>{u.name}</option>{/each}
		</select>
	{/if}
	<button class="primary" onclick={() => (showForm = !showForm)}>{showForm ? 'Vazgeç' : 'Yeni site'}</button>
</div>

{#if !isAdmin && myPackage}
	<p class="muted">Paket sınırı: {sites.length} / {myPackage.max_sites} site, site başına {myPackage.max_aliases} takma ad.</p>
{/if}

{#if error}<div class="error">{error}</div>{/if}
{#if notice}<div class="notice">{notice}</div>{/if}

{#if showForm}
	<form class="card" onsubmit={create}>
		<h2>Yeni site</h2>
		<div class="grid">
			{#if isAdmin}
				<label>Kullanıcı
					<select bind:value={form.user} required>
						<option value="" disabled>Seçin</option>
						{#each users as u}<option value={u.name}>{u.name}</option>{/each}
					</select>
				</label>
			{/if}
			<label>Alan adı <input bind:value={form.domain} required placeholder="ornek.com" autocomplete="off" /></label>
			<label>Ek takma adlar <input bind:value={form.aliases} placeholder="ornek.net, ornek.org" autocomplete="off" /></label>
		</div>
		<label class="check"><input type="checkbox" bind:checked={form.www} /> www. takma adını da ekle</label>
		<p class="muted">
			Site <code>~/web/&lt;alan adı&gt;/public_html</code> dizininde açılır ve kullanıcının mevcut PHP {session.user.php_version || '8.3'} havuzunu kullanır.
			Türkçe karakterli alan adları otomatik olarak punycode'a çevrilir.
		</p>
		<button class="primary" disabled={busy}>{busy ? 'Oluşturuluyor…' : 'Oluştur'}</button>
	</form>
{/if}

{#if aliasFor}
	<form class="card" onsubmit={addAlias}>
		<h2>{show(sites.find((x) => x.domain === aliasFor) || { domain: aliasFor })} için takma ad</h2>
		<label>Takma ad <input bind:value={newAlias} required placeholder="ornek.net" autocomplete="off" /></label>
		<div class="row">
			<button class="primary" disabled={busy}>Ekle</button>
			<button type="button" onclick={() => (aliasFor = '')}>Vazgeç</button>
		</div>
	</form>
{/if}

<div class="card">
	<table>
		<thead>
			<tr>
				<th>Alan adı</th>
				{#if isAdmin}<th>Kullanıcı</th>{/if}
				<th>Takma adlar</th>
				<th>Durum</th>
				<th>Oluşturma</th>
				<th></th>
			</tr>
		</thead>
		<tbody>
			{#each sites as s (s.domain)}
				<tr>
					<td>
						<a href={'http://' + s.domain} target="_blank" rel="noopener noreferrer"><strong>{show(s)}</strong></a>
						{#if show(s) !== s.domain}<br /><span class="muted small">{s.domain}</span>{/if}
					</td>
					{#if isAdmin}<td>{s.user}</td>{/if}
					<td>
						{#each s.aliases as a, i}
							<span class="chip" title={a}>{showAlias(s, i)}
								<button class="x" title="Kaldır" aria-label={`${a} takma adını kaldır`} disabled={busy} onclick={() => removeAlias(s.domain, a)}>×</button>
							</span>
						{:else}<span class="muted">-</span>{/each}
					</td>
					<td><span class="badge {statusClass(s.status)}">{statusText[s.status] || s.status}</span></td>
					<td class="muted">{fmtDate(s.created_at)}</td>
					<td class="actions">
						<button onclick={() => { aliasFor = s.domain; newAlias = ''; }} disabled={s.status !== 'active'}>Takma ad</button>
						{#if confirmDelete === s.domain}
							<button class="danger" disabled={busy} onclick={() => remove(s.domain)}>Evet, dosyalarıyla sil</button>
							<button onclick={() => (confirmDelete = '')}>Vazgeç</button>
						{:else}
							<button class="danger" onclick={() => (confirmDelete = s.domain)}>Sil</button>
						{/if}
					</td>
				</tr>
			{:else}
				<tr><td colspan={isAdmin ? 6 : 5} class="muted">Henüz site yok.</td></tr>
			{/each}
		</tbody>
	</table>
</div>

<style>
	.actions { white-space: nowrap; text-align: right; }
	.actions button { margin-left: .25rem; }
	.filter { width: auto; }
	.check { display: flex; gap: .5rem; align-items: center; color: var(--text); }
	.check input { width: auto; margin: 0; }
	.chip { display: inline-flex; align-items: center; gap: .2rem; border: 1px solid var(--line); border-radius: 99px; padding: 0 .2rem 0 .55rem; margin: 0 .25rem .25rem 0; font-size: .85rem; }
	.chip .x { border: 0; padding: 0 .35rem; background: transparent; color: var(--muted); line-height: 1.4; }
	.chip .x:hover { color: var(--danger); }
	.small { font-size: .8rem; }
</style>
