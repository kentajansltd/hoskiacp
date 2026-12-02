<script>
	import { onMount } from 'svelte';
	import { get, post, put, del } from '$lib/api.js';

	const blank = () => ({ name: '', max_sites: 1, max_aliases: 5, max_dbs: 1, disk_mb: 1024, php_max_children: 5, shell: 'nologin' });

	let packages = $state([]);
	let error = $state('');
	let notice = $state('');
	let busy = $state(false);
	let editing = $state(null); // null | 'new' | package name
	let form = $state(blank());
	let confirmDelete = $state('');

	async function load() {
		try {
			packages = (await get('/packages')).data;
		} catch (e) {
			error = e.message;
		}
	}
	onMount(load);

	function startNew() {
		editing = 'new';
		form = blank();
	}
	function startEdit(p) {
		editing = p.name;
		form = { ...p };
	}

	async function save(ev) {
		ev.preventDefault();
		busy = true;
		error = notice = '';
		const body = {
			name: form.name, max_sites: +form.max_sites, max_aliases: +form.max_aliases, max_dbs: +form.max_dbs,
			disk_mb: +form.disk_mb, php_max_children: +form.php_max_children, shell: form.shell
		};
		try {
			if (editing === 'new') {
				await post('/packages', body);
				notice = `${body.name} paketi oluşturuldu.`;
			} else {
				const res = await put('/packages/' + encodeURIComponent(editing), body);
				notice = `${body.name} güncellendi; kullanıcılarına yeniden uygulandı (iş #${res.job_id}).`;
			}
			editing = null;
			await load();
		} catch (e) {
			error = e.message;
		} finally {
			busy = false;
		}
	}

	async function remove(name) {
		busy = true;
		error = notice = '';
		try {
			await del('/packages/' + encodeURIComponent(name));
			notice = `${name} silindi.`;
			confirmDelete = '';
			await load();
		} catch (e) {
			error = e.message;
		} finally {
			busy = false;
		}
	}
</script>

<div class="row">
	<h1>Paketler</h1>
	<span class="spacer"></span>
	<button class="primary" onclick={startNew}>Yeni paket</button>
</div>

{#if error}<div class="error">{error}</div>{/if}
{#if notice}<div class="notice">{notice}</div>{/if}

{#if editing}
	<form class="card" onsubmit={save}>
		<h2>{editing === 'new' ? 'Yeni paket' : editing + ' paketini düzenle'}</h2>
		<div class="grid">
			<label>Ad <input bind:value={form.name} required disabled={editing !== 'new'} /></label>
			<label>En çok site <input type="number" min="0" bind:value={form.max_sites} /></label>
			<label>En çok takma ad <input type="number" min="0" bind:value={form.max_aliases} /></label>
			<label>En çok veritabanı <input type="number" min="0" bind:value={form.max_dbs} /></label>
			<label>Disk (MB) <input type="number" min="0" bind:value={form.disk_mb} /></label>
			<label>PHP alt süreç sayısı <input type="number" min="1" max="500" bind:value={form.php_max_children} /></label>
			<label>Kabuk
				<select bind:value={form.shell}>
					<option value="nologin">nologin (yalnız SFTP)</option>
					<option value="bash">bash</option>
					<option value="sh">sh</option>
				</select>
			</label>
		</div>
		<p class="muted">Site, veritabanı ve disk limitleri sonraki fazlarda uygulanır. PHP alt süreç sayısı ve kabuk hemen uygulanır.</p>
		<div class="row">
			<button class="primary" disabled={busy}>Kaydet</button>
			<button type="button" onclick={() => (editing = null)}>Vazgeç</button>
		</div>
	</form>
{/if}

<div class="card">
	<table>
		<thead>
			<tr><th>Ad</th><th>Site</th><th>Takma ad</th><th>VT</th><th>Disk</th><th>PHP alt süreç</th><th>Kabuk</th><th>Kullanıcı</th><th></th></tr>
		</thead>
		<tbody>
			{#each packages as p (p.name)}
				<tr>
					<td><strong>{p.name}</strong></td>
					<td>{p.max_sites}</td>
					<td>{p.max_aliases}</td>
					<td>{p.max_dbs}</td>
					<td>{p.disk_mb} MB</td>
					<td>{p.php_max_children}</td>
					<td>{p.shell}</td>
					<td>{p.user_count}</td>
					<td class="actions">
						<button onclick={() => startEdit(p)}>Düzenle</button>
						{#if p.name !== 'default'}
							{#if confirmDelete === p.name}
								<button class="danger" disabled={busy} onclick={() => remove(p.name)}>Evet, sil</button>
								<button onclick={() => (confirmDelete = '')}>Vazgeç</button>
							{:else}
								<button class="danger" disabled={p.user_count > 0} title={p.user_count > 0 ? 'Kullanıcısı olan paket silinemez' : ''} onclick={() => (confirmDelete = p.name)}>Sil</button>
							{/if}
						{/if}
					</td>
				</tr>
			{/each}
		</tbody>
	</table>
</div>

<style>
	.actions { white-space: nowrap; text-align: right; }
	.actions button { margin-left: .25rem; }
</style>
