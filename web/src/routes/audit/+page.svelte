<script>
	import { onMount } from 'svelte';
	import { get, fmtDate } from '$lib/api.js';

	let entries = $state([]);
	let error = $state('');

	onMount(async () => {
		try {
			entries = (await get('/audit?limit=200')).data;
		} catch (e) {
			error = e.message;
		}
	});
</script>

<h1>Denetim kaydı</h1>
<p class="muted">Kayıtlar yalnız eklenir, silinemez.</p>
{#if error}<div class="error">{error}</div>{/if}
<div class="card">
	<table>
		<thead><tr><th>Zaman</th><th>Aktör</th><th>İşlem</th><th>Hedef</th><th>Sonuç</th><th>IP</th></tr></thead>
		<tbody>
			{#each entries as e (e.id)}
				<tr>
					<td class="muted">{fmtDate(e.at)}</td>
					<td>{e.actor}{#if e.impersonator} <span class="muted">({e.impersonator} adına)</span>{/if}</td>
					<td><code>{e.action}</code></td>
					<td>{e.target}</td>
					<td><span class="badge {e.result === 'ok' ? 'ok' : 'bad'}">{e.result}</span></td>
					<td class="muted">{e.ip || '-'}</td>
				</tr>
			{:else}
				<tr><td colspan="6" class="muted">Kayıt yok.</td></tr>
			{/each}
		</tbody>
	</table>
</div>
