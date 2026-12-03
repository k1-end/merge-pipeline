import { Form, Head, Link, usePage } from '@inertiajs/react';

export function Notices() {
    const { flash, errors } = usePage().props;
    const validation = Object.entries(errors ?? {});

    return <>
        {flash?.status && <p className="alert alert-success" role="status">{flash.status}</p>}
        {flash?.error && <p className="alert alert-danger" role="alert">{flash.error}</p>}
        {validation.length > 0 && <ul className="alert alert-danger list-unstyled" role="alert">
            {validation.map(([field, message]) => <li key={field}>{message}</li>)}
        </ul>}
    </>;
}

export function PageHeading({ title, subtitle, action }) {
    return <>
        <Head title={title} />
        <div className="app-page-title">
            <div><h1>{title}</h1>{subtitle}</div>
            {action}
        </div>
    </>;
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

export function DataTable({ items, columns, children, empty }) {
    return <section className="card" aria-label="Results">
        <div className="table-responsive">
            <table className="table table-hover align-middle mb-0 admin-table">
                <thead><tr>{columns.map((column) => <th scope="col" key={column}>{column}</th>)}</tr></thead>
                <tbody>
                    {items.data.map(children)}
                    {!items.data.length && <tr><td colSpan={columns.length} className="text-body-secondary py-4">{empty}</td></tr>}
                </tbody>
            </table>
        </div>
        {items.last_page > 1 && <nav className="card-footer d-flex flex-wrap align-items-center gap-3" aria-label="Pagination">
            {items.prev_page_url && <Link href={items.prev_page_url}>Previous</Link>}
            <span>Page {items.current_page} of {items.last_page}</span>
            {items.next_page_url && <Link href={items.next_page_url}>Next</Link>}
        </nav>}
    </section>;
}

export function PostButton({ action, children, primary = false, confirm, fields = [] }) {
    return <Form action={action} method="post" onBefore={confirm ? () => window.confirm(confirm) : undefined}
        options={{ preserveScroll: true }} disableWhileProcessing>
        {fields.map(([name, value]) => <input type="hidden" key={name} name={name} value={value ?? ''} />)}
        <button className={`btn ${primary ? 'btn-primary' : 'btn-outline-secondary'} btn-sm`} type="submit">{children}</button>
    </Form>;
}
