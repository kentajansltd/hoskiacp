<script>
	import { onMount } from 'svelte';
	import { get, fmtDate } from '$lib/api.js';

	let jobs = $state([]);
	let open = $state(null);
	let error = $state('');

	const statusText = { running: 'çalışıyor', succeeded: 'başarılı', rolled_back: 'geri alındı', failed: 'başarısız', interrupted: 'yarıda kaldı' };
	const stepText = { running: 'çalışıyor', done: 'tamam', failed: 'hata', undone: 'geri alındı', undo_failed: 'geri alınamadı' };
	const cls = (s) => (s === 'succeeded' || s === 'done' ? 'ok' : s === 'rolled_back' || s === 'undone' || s === 'running' ? 'warn' : 'bad');

	async function load() {
		try {
			jobs = (await get('/jobs?limit=100')).data;
		} catch (e) {
			error = e.message;
		}
	}
	onMount(load);

	async function toggle(id) {
		if (open?.id === id) {
			open = null;
			return;
		}
		try {
			open = (await get('/jobs/' + id)).data;
		} catch (e) {
			error = e.message;
		}
	}
</script>

<div class="row">
	<h1>İşler</h1>
	<span class="spacer"></span>
	<button onclick={load}>Yenile</button>
</div>
{#if error}<div class="error">{error}</div>{/if}

<div class="card">
	<table>
		<thead><tr><th>#</th><th>Tür</th><th>Hedef</th><th>Aktör</th><th>Durum</th><th>Başlangıç</th></tr></thead>
		<tbody>
			{#each jobs as j (j.id)}
				<tr class="click" onclick={() => toggle(j.id)}>
					<td>{j.id}</td>
					<td><code>{j.kind}</code></td>
					<td>{j.target}</td>
					<td>{j.actor}</td>
					<td><span class="badge {cls(j.status)}">{statusText[j.status] || j.status}</span></td>
					<td class="muted">{fmtDate(j.started_at)}</td>
				</tr>
				{#if open?.id === j.id}
					<tr>
						<td></td>
						<td colspan="5">
							{#if open.error}<div class="error">{open.error}</div>{/if}
							<ol>
								{#each open.steps || [] as s}
									<li>{s.name} <span class="badge {cls(s.status)}">{stepText[s.status] || s.status}</span>
										{#if s.error}<div class="muted"><code>{s.error}</code></div>{/if}
									</li>
								{/each}
							</ol>
						</td>
					</tr>
				{/if}
			{:else}
				<tr><td colspan="6" class="muted">Henüz iş yok.</td></tr>
			{/each}
		</tbody>
	</table>
</div>

<style>
	.click { cursor: pointer; }
	.click:hover { background: var(--bg); }
	ol { margin: 0; padding-left: 1.25rem; }
	li { margin: .2rem 0; }
</style>
