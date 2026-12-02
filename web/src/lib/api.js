import { goto } from '$app/navigation';
import { session } from './session.svelte.js';

export class ApiError extends Error {
	constructor(status, code, message, jobId) {
		super(message);
		this.status = status;
		this.code = code;
		this.jobId = jobId || 0;
	}
}

/**
 * Calls the HoskiaCP API. Mutations carry the CSRF token; a 401 sends the
 * browser back to the login page.
 */
export async function api(method, path, body) {
	const headers = {};
	if (method !== 'GET') {
		headers['Content-Type'] = 'application/json';
		if (session.csrf) headers['X-CSRF-Token'] = session.csrf;
	}
	let res;
	try {
		res = await fetch('/api' + path, {
			method,
			headers,
			credentials: 'same-origin',
			body: method === 'GET' ? undefined : JSON.stringify(body ?? {})
		});
	} catch {
		throw new ApiError(0, 'network', 'Sunucuya ulaşılamadı');
	}
	let data = null;
	try {
		data = await res.json();
	} catch {
		/* empty body */
	}
	if (!res.ok) {
		const err = data?.error || {};
		if (res.status === 401 && path !== '/auth/login') {
			session.user = null;
			session.csrf = '';
			goto('/login');
		}
		throw new ApiError(res.status, err.code || 'error', err.message || `Hata ${res.status}`, data?.job_id);
	}
	return data;
}

export const get = (p) => api('GET', p);
export const post = (p, b) => api('POST', p, b);
export const put = (p, b) => api('PUT', p, b);
export const del = (p) => api('DELETE', p);

export function fmtDate(s) {
	if (!s) return '';
	const d = new Date(s);
	return isNaN(d) ? s : d.toLocaleString('tr-TR');
}
