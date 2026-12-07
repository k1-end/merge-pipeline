import { useEffect, useState } from 'react';
import { Link, useLocation, useNavigate, useRevalidator, useRouteLoaderData } from 'react-router';
import { api, loginPath } from '../api';

export function Notice({ error }) {
    if (!error) return null;
    return <div className="alert alert-danger" role="alert">
        <div>{error.message}</div>
        {error.fields && <ul className="mb-0">{Object.entries(error.fields).map(([field, text]) => <li key={field}>{text}</li>)}</ul>}
    </div>;
}

export function useMutation() {
    const { csrf_token: token } = useRouteLoaderData('staff');
    const navigate = useNavigate();
    const { revalidate } = useRevalidator();
    const [pending, setPending] = useState(false);
    const [error, setError] = useState(null);
    const [result, setResult] = useState(null);
    async function send(path, { method = 'POST', body, destination } = {}) {
        setPending(true);
        setError(null);
        setResult(null);
        try {
            const response = await api(path, { method, body, token });
            if (destination) navigate(typeof destination === 'function' ? destination(response) : destination);
            else {
                setResult(response);
                void revalidate();
            }
        } catch (failure) {
            if (failure.status === 401) navigate(loginPath(window.location.href), { replace: true });
            else setError(failure);
        } finally {
            setPending(false);
        }
    }
    return { send, pending, error, result };
}

export function PageHeading({ title, subtitle, action }) {
    useEffect(() => { document.title = `${title} · Merge Pipeline`; }, [title]);
    return <div className="app-page-title"><div><h1>{title}</h1>{subtitle}</div>{action}</div>;
}

export function Panel({ title, children, narrow = false }) {
    return <section className={`card mb-3${narrow ? ' admin-narrow' : ''}`}>
        {title && <div className="card-header"><h2>{title}</h2></div>}
        <div className="card-body">{children}</div>
    </section>;
}

export function Badge({ children }) {
    return <span className="badge text-bg-light">{children}</span>;
}

export function DataTable({ data, columns, children, empty = 'No results.' }) {
    const { pathname, search } = useLocation();
    const { items, page } = data;
    const last = page ? Math.max(1, Math.ceil(page.total / page.size)) : 1;
    function pageURL(number) {
        const params = new URLSearchParams(search);
        params.set('page', number);
        return `${pathname}?${params}`;
    }
    return <section className="card" aria-label="Results">
        <div className="table-responsive"><table className="table table-hover align-middle mb-0 admin-table">
            <thead><tr>{columns.map((column) => <th scope="col" key={column}>{column}</th>)}</tr></thead>
            <tbody>{items.map(children)}{!items.length && <tr><td colSpan={columns.length}>{empty}</td></tr>}</tbody>
        </table></div>
        {last > 1 && <nav className="card-footer d-flex gap-3" aria-label="Pagination">
            {page.number > 1 && <Link to={pageURL(page.number - 1)}>Previous</Link>}
            <span>Page {page.number} of {last}</span>
            {page.number < last && <Link to={pageURL(page.number + 1)}>Next</Link>}
        </nav>}
    </section>;
}

export function PostButton({ action, children, primary = false, confirm, fields, method, destination }) {
    const { send, pending, error, result } = useMutation();
    return <div>
        <button className={`btn ${primary ? 'btn-primary' : 'btn-outline-secondary'} btn-sm`} type="button" disabled={pending}
            onClick={() => {
                if (!confirm || window.confirm(confirm)) void send(action, { method, body: fields, destination });
            }}>{children}</button>
        <Notice error={error} />
        {result?.job_id && <p className="mb-0" role="status">Queued <Link to={`/dashboard/jobs/${result.job_id}`}>job #{result.job_id}</Link>.</p>}
        {result?.ok && <p className="mb-0" role="status">Connection verified.</p>}
    </div>;
}
