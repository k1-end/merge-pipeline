import { Link, useLoaderData, useLocation, useNavigate, useRevalidator } from 'react-router';
import { useEffect } from 'react';
import { Badge, DataTable, PageHeading, Panel, PostButton } from '../components/AdminUi';
import { Field } from '../components/AdminFields';
import { localTime } from '../api';

const dashboard = '/dashboard';
const readable = (state) => state || '—';

export function usePolling(active = true) {
    const { revalidate } = useRevalidator();
    useEffect(() => {
        if (!active) return;
        const timer = setInterval(() => { if (!document.hidden) void revalidate(); }, 3000);
        return () => clearInterval(timer);
    }, [active, revalidate]);
}

export function Dashboard() {
    const data = useLoaderData();
    usePolling();
    return <>
        <PageHeading title="Operations dashboard" action={<PostButton action="/sync" primary>Sync merge requests</PostButton>} />
        <dl className="row g-3 mb-3">
            {Object.entries({ active: 'Active projects', open: 'Open merge requests', pending: 'Pending reviews', unresolved: 'Unresolved findings' }).map(([key, label]) =>
                <div key={key} className="col-6 col-xl-3"><div className="card widget-chart h-100">
                    <dt className="widget-subheading">{label}</dt><dd className="widget-numbers">{data.metrics[key]}</dd>
                </div></div>)}
        </dl>
        <Panel title="Recent jobs"><JobTable data={{ items: data.jobs }} /><Link to={`${dashboard}/jobs`}>All jobs</Link></Panel>
        <div className="row">
            <div className="col-lg-6"><Panel title="Recently opened merge requests"><Activity items={data.recent} type="merge-requests" /></Panel></div>
            <div className="col-lg-6"><Panel title="Recent reviews"><Activity items={data.reviews} type="reviews" /></Panel></div>
        </div>
    </>;
}

function Activity({ items, type }) {
    return items.length ? <ul className="mb-0">{items.map((item) => <li key={item.id}>
        <Link to={`${dashboard}/${type}/${item.id}`}>{item.title}</Link> · <Badge>{item.status || item.state}</Badge> · {localTime(item.opened_at || item.created_at)}
    </li>)}</ul> : <p className="mb-0">No recent activity.</p>;
}

const config = {
    sources: { title: 'Git sources', add: 'Add Git source', details: (item) => <>{item.source_type} · {item.base_url}</> },
    providers: { title: 'AI providers', add: 'Add AI provider', details: (item) => <>{item.provider_type} · {item.model_name}{item.is_default && ' · Default'}</> },
    projects: { title: 'Projects', add: 'Add project', details: (item) => <>{item.full_name} · {item.source} · {item.provider || 'Active default provider'}<br />Cache: {item.cache_status} {item.cache_error}<br />Last sync: {localTime(item.last_synced_at)}</> },
};

export function Configuration({ type }) {
    const data = useLoaderData();
    const { title, add, details } = config[type];
    return <>
        <PageHeading title={title} action={<Link className="btn btn-primary" to={`${dashboard}/${type}/add`}>{add}</Link>} />
        <DataTable data={data} columns={['Name', 'Details', 'Status', 'Actions']}>{(item) => <tr key={item.id}>
            <td><Link to={`${dashboard}/${type}/${item.id}/edit`}>{item.name}</Link></td>
            <td>{details(item)}</td><td><Badge>{item.is_active ? 'Active' : 'Inactive'}</Badge></td>
            <td><div className="admin-actions">
                {type === 'sources' && <><PostButton action={`/sources/${item.id}/test`}>Test connection</PostButton><PostButton action={`/sources/${item.id}/discover`}>Discover projects</PostButton></>}
                {type === 'projects' && <><PostButton action={`/projects/${item.id}/sync`}>Sync</PostButton><PostButton action={`/projects/${item.id}/clone-cache`}>Clone / refresh cache</PostButton></>}
                {type === 'providers' && <Link to={`${dashboard}/providers/${item.id}/edit`}>Settings and connection test</Link>}
            </div></td>
        </tr>}</DataTable>
    </>;
}

export function Requests() {
    const { data, projects } = useLoaderData();
    const { search } = useLocation();
    const navigate = useNavigate();
    const params = new URLSearchParams(search);
    const filters = Object.fromEntries(['project', 'author', 'name', 'status', 'review_status'].map((name) => [name, params.get(name) || '']));
    return <>
        <PageHeading title="Merge requests" action={<PostButton action="/merge-requests/review-filtered" fields={filters} confirm="Queue reviews matching these filters?">Review filtered requests</PostButton>} />
        <Panel title="Filters">
            <form key={search} className="admin-fields" onSubmit={(event) => {
                event.preventDefault();
                const next = new URLSearchParams([...new FormData(event.currentTarget)].filter(([, value]) => value));
                navigate({ search: next.toString() });
            }}>
                <div className="admin-field-grid">
                    <Field label="Project" name="project" as="select" defaultValue={filters.project}>
                        <option value="">All projects</option>{projects.map((project) => <option key={project.id} value={project.id}>{project.name}</option>)}
                    </Field>
                    <Field label="Author" name="author" defaultValue={filters.author} />
                    <Field label="Name" name="name" defaultValue={filters.name} />
                    <Field label="State" name="status" as="select" defaultValue={filters.status || 'opened'}>
                        {['opened', 'draft', 'closed', 'merged'].map((state) => <option key={state}>{state}</option>)}
                    </Field>
                    <Field label="Review status" name="review_status" as="select" defaultValue={filters.review_status}>
                        <option value="">Any status</option>{['none', 'pending', 'processing', 'completed', 'failed', 'cancelled'].map((status) => <option key={status}>{status}</option>)}
                    </Field>
                </div>
                <div className="admin-actions"><button className="btn btn-primary">Apply filters</button><Link to={`${dashboard}/merge-requests`}>Clear filters</Link></div>
            </form>
        </Panel>
        <DataTable data={data} columns={['Request', 'Author', 'State', 'Size', 'Review', 'Updated']}>{(item) => <tr key={item.id}>
            <td><Link to={`${dashboard}/merge-requests/${item.id}`}>#{item.external_iid} {item.title}</Link><br />{item.project}</td>
            <td>{item.author_username}</td><td><Badge>{item.state}</Badge></td><td>{readable(item.size)}</td>
            <td>{item.latest_review ? <Link to={`${dashboard}/reviews/${item.latest_review.id}`}>{item.latest_review.status}</Link> : '—'}</td>
            <td>{localTime(item.updated_at)}</td>
        </tr>}</DataTable>
    </>;
}

export function Reviews() {
    const data = useLoaderData();
    return <><PageHeading title="Reviews" /><DataTable data={data} columns={['Review', 'Provider', 'Status', 'Cost USD', 'Created']}>{(item) => <tr key={item.id}>
        <td><Link to={`${dashboard}/reviews/${item.id}`}>#{item.id} {item.title}</Link></td><td>{item.provider}</td>
        <td><Badge>{item.status}</Badge></td><td>{item.cost_usd}</td><td>{localTime(item.created_at)}</td>
    </tr>}</DataTable></>;
}

function JobTable({ data }) {
    return <DataTable data={data} columns={['Job', 'Kind', 'Queue', 'State', 'Review', 'Actions']}>{(item) => <tr key={item.id}>
        <td><Link to={`${dashboard}/jobs/${item.id}`}>#{item.id}</Link></td><td>{item.kind}</td><td>{item.queue}</td><td><Badge>{item.state}</Badge></td>
        <td>{item.review_id && <Link to={`${dashboard}/reviews/${item.review_id}`}>Review #{item.review_id}</Link>}</td>
        <td>{item.cancellable && <PostButton action={`/jobs/${item.id}/cancel`}>Cancel review</PostButton>}</td>
    </tr>}</DataTable>;
}

export function Jobs() {
    const data = useLoaderData();
    usePolling();
    return <><PageHeading title="Jobs" action={<a href="/admin/queues/">Open River UI</a>} /><JobTable data={data} /></>;
}

export function Job() {
    const job = useLoaderData();
    usePolling(!['completed', 'cancelled', 'discarded'].includes(job.state));
    return <><Link to={`${dashboard}/jobs`}>← Jobs</Link><PageHeading title={`Job #${job.id}`} />
        <p>Attempt {job.attempt} of {job.max_attempts}</p><JobTable data={{ items: [job] }} /></>;
}

export function SyncLogs() {
    const data = useLoaderData();
    return <><PageHeading title="Sync logs" /><DataTable data={data} columns={['Project', 'Operation', 'Status', 'New', 'Updated', 'Errors', 'Started']}>{(item) => <tr key={item.id}>
        <td><Link to={`${dashboard}/projects/${item.project_id}/edit`}>{item.project || `Project #${item.project_id}`}</Link></td>
        <td>{item.operation}</td><td><Badge>{item.status}</Badge></td><td>{item.new}</td><td>{item.updated}</td>
        <td>{item.errors.join('; ') || '—'}</td><td>{localTime(item.started_at)}</td>
    </tr>}</DataTable></>;
}
