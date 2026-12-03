import { Form, Link, usePage } from '@inertiajs/react';
import { useState } from 'react';
import { Notices } from './AdminUi';

export default function AdminLayout({ children }) {
    const [menuOpen, setMenuOpen] = useState(false);
    const { navigation, logoutUrl, routeName } = usePage().props;
    const overviewUrl = navigation.Operations.dashboard.url;

    return (
        <div className="app-container">
            <a className="visually-hidden-focusable skip-link" href="#main-content">Skip to content</a>
            <header className="app-header header-shadow">
                <div className="d-flex align-items-center gap-3">
                    <button className="btn btn-outline-secondary btn-sm d-lg-none" type="button"
                        aria-controls="app-sidebar" aria-expanded={menuOpen}
                        onClick={() => setMenuOpen(!menuOpen)}>
                        Menu
                    </button>
                    <Link className="app-brand" href={overviewUrl}>Merge Pipeline</Link>
                </div>
                <Form action={logoutUrl} method="post" disableWhileProcessing>
                    <button className="btn btn-outline-secondary btn-sm" type="submit">Sign out</button>
                </Form>
            </header>
            <div className="app-main">
                <nav id="app-sidebar" className={`app-sidebar sidebar-shadow${menuOpen ? ' is-open' : ''}`} aria-label="Dashboard">
                    {Object.entries(navigation).map(([section, links]) => (
                        <div className="app-sidebar__inner" key={section}>
                            <h2 className="app-sidebar__heading">{section}</h2>
                            <ul className="list-unstyled mb-0">
                                {Object.entries(links).map(([name, { label, url }]) => {
                                    const current = name === routeName;
                                    const active = current || routeName?.startsWith(`${name}.`);
                                    return (
                                        <li key={name}>
                                            <Link className={`app-nav-link${active ? ' is-active' : ''}`} href={url}
                                                aria-current={current ? 'page' : undefined} onClick={() => setMenuOpen(false)}>{label}</Link>
                                        </li>
                                    );
                                })}
                            </ul>
                        </div>
                    ))}
                </nav>
                <main className="app-main__inner" id="main-content" tabIndex={-1}>
                    <Notices />
                    {children}
                </main>
            </div>
        </div>
    );
}
