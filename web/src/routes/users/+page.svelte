<script>
	import { onMount } from 'svelte';
	import { session } from '$lib/session.svelte.js';
	import { get, post, put, del, fmtDate } from '$lib/api.js';

	let users = $state([]);
	let packages = $state([]);
	let error = $state('');
	let notice = $state('');
	let busy = $state(false);
	let showForm = $state(false);
	let form = $state({ name: '', email: '', password: '', package: 'default' });
	let confirmDelete = $state('');
	let pwFor = $state('');
	let newPw = $state('');

	async function load() {
		try {
			const [u, p] = await Promise.all([get('/users'), get('/packages')]);
			users = u.data;
			packages = p.data;
		} catch (e) {
			error = e.message;
		}
	}
	onMount(load);

	function report(e) {
		error = e.jobId ? `${e.message}` : e.message;
		notice = '';
	}

	async function create(ev) {
		ev.preventDefault();
		busy = true;
		error = notice = '';
		try {
			const res = await post('/users', form);
			notice = `${res.data.name} oluşturuldu (iş #${res.job_id}).`;
			form = { name: '', email: '', password: '', package: 'default' };
			showForm = false;
			await load();
		} catch (e) {
			report(e);
		} finally {
			busy = false;
		}
	}

	async function remove(name) {
		busy = true;
		error = notice = '';
		try {
			const res = await del('/users/' + encodeURIComponent(name));
			notice = `${name} silindi (iş #${res.job_id}).`;
			confirmDelete = '';
			await load();
		} catch (e) {
			report(e);
		} finally {
			busy = false;
		}
	}

	async function changePackage(name, pkg) {
		busy = true;
		error = notice = '';
		try {
			const res = await put(`/users/${encodeURIComponent(name)}/package`, { package: pkg });
			notice = `${name} için paket ${pkg} oldu (iş #${res.job_id}).`;
		} catch (e) {
			report(e);
		} finally {
			busy = false;
			await load();
		}
	}

	async function setPassword(ev) {
		ev.preventDefault();
		busy = true;
		error = notice = '';
		try {
			await put(`/users/${encodeURIComponent(pwFor)}/password`, { password: newPw });
			notice = `${pwFor} için panel şifresi değişti.`;
			pwFor = '';
			newPw = '';
		} catch (e) {
			report(e);
		} finally {
			busy = false;
		}
	}

	const statusClass = (s) => (s === 'active' ? 'ok' : s === 'deleting' ? 'bad' : 'warn');
	const statusText = { active: 'aktif', provisioning: 'hazırlanıyor', deleting: 'siliniyor' };
</script>

<div class="row">
	<h1>Kullanıcılar</h1>
	<span class="spacer"></span>
	<button class="primary" onclick={() => (showForm = !showForm)}>{showForm ? 'Vazgeç' : 'Yeni kullanıcı'}</button>
</div>

{#if error}<div class="error">{error}</div>{/if}
{#if notice}<div class="notice">{notice}</div>{/if}

{#if showForm}
	<form class="card" onsubmit={create}>
		<h2>Yeni kullanıcı</h2>
		<div class="grid">
			<label>Kullanıcı adı <input bind:value={form.name} required pattern="[a-z][a-z0-9]{'{'}2,31{'}'}" title="küçük harfle başlar, 3-32 küçük harf/rakam" /></label>
			<label>E-posta <input type="email" bind:value={form.email} required /></label>
			<label>Panel şifresi <input type="password" bind:value={form.password} required minlength="10" autocomplete="new-password" /></label>
			<label>Paket
				<select bind:value={form.package}>
					{#each packages as p}<option value={p.name}>{p.name}</option>{/each}
				</select>
			</label>
		</div>
		<p class="muted">Panel şifresi SFTP şifresinden ayrıdır. Linux kullanıcısı, ev dizini ve PHP-FPM havuzu birlikte oluşturulur.</p>
		<button class="primary" disabled={busy}>{busy ? 'Oluşturuluyor…' : 'Oluştur'}</button>
	</form>
{/if}

{#if pwFor}
	<form class="card" onsubmit={setPassword}>
		<h2>{pwFor} için yeni panel şifresi</h2>
		<label>Yeni şifre <input type="password" bind:value={newPw} required minlength="10" autocomplete="new-password" /></label>
		<div class="row">
			<button class="primary" disabled={busy}>Kaydet</button>
			<button type="button" onclick={() => (pwFor = '')}>Vazgeç</button>
		</div>
	</form>
{/if}

<div class="card">
	<table>
		<thead>
			<tr><th>Ad</th><th>Rol</th><th>Paket</th><th>Linux UID</th><th>Durum</th><th>Oluşturma</th><th></th></tr>
		</thead>
		<tbody>
			{#each users as u (u.name)}
				<tr>
					<td><strong>{u.name}</strong><br /><span class="muted">{u.email}</span></td>
					<td>{u.role === 'admin' ? 'yönetici' : 'kullanıcı'}</td>
					<td>
						{#if u.role === 'user'}
							<select value={u.package} disabled={busy || u.status !== 'active'} onchange={(e) => changePackage(u.name, e.currentTarget.value)}>
								{#each packages as p}<option value={p.name}>{p.name}</option>{/each}
							</select>
						{:else}<span class="muted">-</span>{/if}
					</td>
					<td>{u.linux_uid ?? '-'}</td>
					<td><span class="badge {statusClass(u.status)}">{statusText[u.status] || u.status}</span></td>
					<td class="muted">{fmtDate(u.created_at)}</td>
					<td class="actions">
						{#if u.name !== session.user.name}
							<button onclick={() => { pwFor = u.name; newPw = ''; }}>Şifre</button>
							{#if confirmDelete === u.name}
								<button class="danger" disabled={busy} onclick={() => remove(u.name)}>Evet, sil</button>
								<button onclick={() => (confirmDelete = '')}>Vazgeç</button>
							{:else}
								<button class="danger" onclick={() => (confirmDelete = u.name)}>Sil</button>
							{/if}
						{/if}
					</td>
				</tr>
			{:else}
				<tr><td colspan="7" class="muted">Kullanıcı yok.</td></tr>
			{/each}
		</tbody>
	</table>
</div>

<style>
	.actions { white-space: nowrap; text-align: right; }
	.actions button { margin-left: .25rem; }
	td select { width: auto; }
</style>
