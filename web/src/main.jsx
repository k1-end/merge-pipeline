import 'bootstrap/dist/css/bootstrap.min.css';
import './admin.css';
import { useState } from 'react';
import { createRoot } from 'react-dom/client';
import { createBrowserRouter, Link, NavLink, Outlet, RouterProvider, redirect, useLoaderData, useNavigate, useNavigation, useRouteError } from 'react-router';
import { api, read } from './api';
import { Field } from './components/AdminFields';
import { Notice, PageHeading, Panel, PostButton } from './components/AdminUi';
import { Dashboard, Configuration, Requests, Reviews, Jobs, Job, SyncLogs } from './pages/Lists';
import { Settings, SizeLabels, RequestDetail, ReviewDetail, ExecutionLog } from './pages/Details';

const sections = {
    Operations: { '': 'Overview', 'merge-requests': 'Merge requests', reviews: 'Reviews', jobs: 'Jobs', 'sync-logs': 'Sync logs' },
    Configuration: { sources: 'Git sources', projects: 'Projects', providers: 'AI providers', 'size-labels': 'Size labels' },
};

function Layout() {
    const [menuOpen, setMenuOpen] = useState(false);
    const navigation = useNavigation();
    return <div className="app-container">
        <a className="visually-hidden-focusable skip-link" href="#main-content">Skip to content</a>
        <header className="app-header header-shadow">
            <div className="d-flex gap-3 align-items-center">
                <button className="btn btn-outline-secondary btn-sm d-lg-none" type="button" aria-controls="app-sidebar"
                    aria-expanded={menuOpen} onClick={() => setMenuOpen(!menuOpen)}>Menu</button>
                <Link className="app-brand" to="/dashboard">Merge Pipeline</Link>
            </div>
            <PostButton method="DELETE" action="/session" destination="/admin/login">Sign out</PostButton>
        </header>
        <div className="app-main">
            <nav id="app-sidebar" className={`app-sidebar sidebar-shadow${menuOpen ? ' is-open' : ''}`} aria-label="Dashboard">
                {Object.entries(sections).map(([section, links]) => <div className="app-sidebar__inner" key={section}>
                    <h2 className="app-sidebar__heading">{section}</h2><ul className="list-unstyled mb-0">
                        {Object.entries(links).map(([path, title]) => <li key={path}>
                            <NavLink end={!path} to={path ? `/dashboard/${path}` : '/dashboard'} onClick={() => setMenuOpen(false)}
                                className={({ isActive }) => `app-nav-link${isActive ? ' is-active' : ''}`}>{title}</NavLink>
                        </li>)}
                    </ul>
                </div>)}
                <a className="app-nav-link" href="/admin/queues/">River UI</a>
            </nav>
            <main className="app-main__inner" id="main-content" tabIndex={-1} aria-busy={navigation.state === 'loading'}>
                {navigation.state === 'loading' && <span className="visually-hidden" role="status">Loading…</span>}
                <Outlet />
            </main>
        </div>
    </div>;
}

async function loginLoader({ request }) {
    const url = new URL(request.url);
    const requested = url.searchParams.get('next');
    const nextURL = new URL(requested?.startsWith('/') ? requested : '/dashboard', url.origin);
    const validPath = ['/dashboard', '/admin/queues'].some((prefix) => nextURL.pathname === prefix || nextURL.pathname.startsWith(`${prefix}/`));
    const next = nextURL.origin === url.origin && validPath
        ? nextURL.pathname + nextURL.search : '/dashboard';
    try {
        await api('/session', { signal: request.signal });
        if (!next.startsWith('/admin/queues')) return redirect(next);
        return { next, signedIn: true };
    } catch (failure) {
        if (failure.status !== 401) throw failure;
    }
    return { next };
}

function Login() {
    const { next, signedIn } = useLoaderData();
    const navigate = useNavigate();
    const [pending, setPending] = useState(false);
    const [error, setError] = useState(null);
    async function signIn(event) {
        event.preventDefault();
        const form = event.currentTarget;
        const body = Object.fromEntries(new FormData(form));
        setPending(true);
        setError(null);
        try {
            const { csrf_token: token } = await api('/auth/csrf');
            await api('/session', { method: 'POST', token, body });
            if (next.startsWith('/admin/queues')) window.location.replace(next);
            else navigate(next, { replace: true });
        } catch (failure) {
            form.elements.password.value = '';
            setError(failure);
        } finally {
            setPending(false);
        }
    }
    if (signedIn) return <main className="container py-5"><a href={next}>Continue to River UI</a></main>;
    return <main className="container py-5" style={{ maxWidth: '32rem' }}>
        <PageHeading title="Staff sign in" />
        <Panel><form onSubmit={signIn} noValidate>
            <fieldset disabled={pending} className="admin-fields">
                <Field label="Email" name="email" type="email" autoComplete="username" required />
                <Field label="Password" name="password" type="password" autoComplete="current-password" required />
                <Notice error={error} /><button className="btn btn-primary" type="submit">Sign in</button>
            </fieldset>
        </form></Panel>
    </main>;
}

function RouteError() {
    const error = useRouteError();
    return <main className="container py-4"><PageHeading title={error?.status === 404 ? 'Page not found' : 'Unable to load this page'} />
        <Notice error={error?.message ? error : null} /><Link to="/dashboard">Back to dashboard</Link>
    </main>;
}

const load = (path) => ({ request, params }) => read(request, typeof path === 'function' ? path(params) : path);
const list = (path) => ({ request }) => read(request, path + new URL(request.url).search);

async function allOptions(request, path) {
    const items = [];
    for (let page = 1; ; page++) {
        const response = await read(request, `${path}${path.includes('?') ? '&' : '?'}per_page=100&page=${page}`);
        items.push(...response.items);
        if (!response.items.length || page * response.page.size >= response.page.total) return items;
    }
}

const configurationRoutes = ['sources', 'projects', 'providers'].flatMap((type) => {
    async function settingsLoader({ request, params }) {
        const [item, options, sources, providers] = await Promise.all([
            params.id ? read(request, `/${type}/${params.id}`) : null,
            type === 'providers' ? read(request, '/providers/options') : null,
            type === 'projects' && !params.id ? allOptions(request, '/sources') : [],
            type === 'projects' ? allOptions(request, '/providers') : [],
        ]);
        return { item, options, sources, providers };
    }
    return [
        { path: type, loader: list(`/${type}`), element: <Configuration type={type} /> },
        { path: `${type}/add`, loader: settingsLoader, element: <Settings type={type} /> },
        { path: `${type}/:id/edit`, loader: settingsLoader, element: <Settings type={type} /> },
    ];
});

const router = createBrowserRouter([
    { path: '/', loader: () => redirect('/dashboard') },
    { path: '/admin', loader: () => redirect('/dashboard') },
    { path: '/admin/login', loader: loginLoader, element: <Login />, errorElement: <RouteError /> },
    { path: '/dashboard', id: 'staff', loader: load('/session'), element: <Layout />, errorElement: <RouteError />, children: [
        { index: true, loader: load('/dashboard'), element: <Dashboard /> },
        { path: 'merge-requests', loader: async ({ request }) => {
            const [data, projects] = await Promise.all([list('/merge-requests')({ request }), allOptions(request, '/projects')]);
            return { data, projects };
        }, element: <Requests /> },
        { path: 'merge-requests/:id', loader: load(({ id }) => `/merge-requests/${id}`), element: <RequestDetail /> },
        { path: 'reviews', loader: list('/reviews'), element: <Reviews /> },
        { path: 'reviews/:id', loader: load(({ id }) => `/reviews/${id}`), element: <ReviewDetail /> },
        { path: 'reviews/:id/execution-log', loader: ({ params }) => ({ id: params.id }), element: <ExecutionLog /> },
        { path: 'jobs', loader: list('/jobs'), element: <Jobs /> },
        { path: 'queue-status', loader: () => redirect('/dashboard/jobs') },
        { path: 'jobs/:id', loader: load(({ id }) => `/jobs/${id}`), element: <Job /> },
        { path: 'sync-logs', loader: list('/sync-logs'), element: <SyncLogs /> },
        { path: 'size-labels', loader: load('/size-labels'), element: <SizeLabels /> },
        ...configurationRoutes,
    ] },
    { path: '*', element: <main className="container py-4"><PageHeading title="Page not found" /><Link to="/dashboard">Back to dashboard</Link></main> },
]);

createRoot(document.getElementById('root')).render(<RouterProvider router={router} />);
