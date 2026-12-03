import { createInertiaApp } from '@inertiajs/react';
import { createRoot } from 'react-dom/client';
import 'bootstrap/dist/css/bootstrap.min.css';
import './admin.css';
import AdminLayout from './components/AdminLayout';

const pages = import.meta.glob('./pages/*.jsx');

createInertiaApp({
    title: (title) => `${title} · Merge Pipeline`,
    resolve: (name) => pages[`./pages/${name}.jsx`](),
    layout: (name) => name === 'Login' ? null : AdminLayout,
    setup({ el, App, props }) {
        createRoot(el).render(<App {...props} />);
    },
});
