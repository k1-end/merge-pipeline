import { redirect } from 'react-router';

export class APIError extends Error {
    constructor(status, payload) {
        super(payload.message || `Request failed (${status}).`);
        this.status = status;
        this.code = payload.code;
        this.fields = payload.fields;
    }
}

export async function api(path, { method = 'GET', body, token, signal } = {}) {
    const headers = { Accept: 'application/json' };
    if (token) headers['X-CSRF-Token'] = token;
    if (body !== undefined) headers['Content-Type'] = 'application/json';
    const response = await fetch(`/api/v1${path}`, {
        method, headers, signal, credentials: 'same-origin', redirect: 'error',
        body: body === undefined ? undefined : JSON.stringify(body),
    });
    if (response.status === 204) return null;
    const payload = await response.json();
    if (!response.ok) throw new APIError(response.status, payload);
    return payload;
}

export function loginPath(requestURL) {
    const url = new URL(requestURL);
    return `/admin/login?${new URLSearchParams({ next: url.pathname + url.search })}`;
}

export async function read(request, path) {
    try {
        return await api(path, { signal: request.signal });
    } catch (error) {
        if (error.status === 401) throw redirect(loginPath(request.url));
        throw error;
    }
}

export function localTime(value) {
    return value ? new Date(value).toLocaleString() : '—';
}

export function externalURL(value) {
    try {
        const url = new URL(value);
        return ['https:', 'http:'].includes(url.protocol) && !url.username && !url.password ? url.href : undefined;
    } catch {
        return undefined;
    }
}
