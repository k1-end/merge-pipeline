import { Link } from '@inertiajs/react';
import { useState } from 'react';

export default function AdminLayout({ navigation, logoutUrl, csrf, children }) {
    const [menuOpen, setMenuOpen] = useState(false);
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
                <form action={logoutUrl} method="post">
                    <input type="hidden" name="_token" value={csrf} />
                    <button className="btn btn-outline-secondary btn-sm" type="submit">Sign out</button>
                </form>
            </header>
            <div className="app-main">
                <nav id="app-sidebar" className={`app-sidebar sidebar-shadow${menuOpen ? ' is-open' : ''}`} aria-label="Dashboard">
                    {Object.entries(navigation).map(([section, links]) => (
                        <div className="app-sidebar__inner" key={section}>
                            <h2 className="app-sidebar__heading">{section}</h2>
                            <ul className="list-unstyled mb-0">
                                {Object.entries(links).map(([name, { label, url }]) => (
                                    <li key={name}>
                                        {name === 'dashboard'
                                            ? <Link className="app-nav-link" href={url} aria-current="page" onClick={() => setMenuOpen(false)}>{label}</Link>
                                            : <a className="app-nav-link" href={url}>{label}</a>}
                                    </li>
                                ))}
                            </ul>
                        </div>
                    ))}
                </nav>
                <main className="app-main__inner" id="main-content">{children}</main>
            </div>
        </div>
    );
}
