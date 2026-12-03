import { createInertiaApp } from '@inertiajs/react';
import { createRoot } from 'react-dom/client';
import 'bootstrap/dist/css/bootstrap.min.css';
import './admin.css';

const pages = import.meta.glob('./pages/*.jsx');

createInertiaApp({
    title: (title) => `${title} · Merge Pipeline`,
    resolve: (name) => pages[`./pages/${name}.jsx`](),
    setup({ el, App, props }) {
        createRoot(el).render(<App {...props} />);
    },
});
