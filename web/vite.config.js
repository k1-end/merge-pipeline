import { defineConfig } from 'vite';
import react from '@vitejs/plugin-react';

export default defineConfig({
    plugins: [react()],
    server: { proxy: Object.fromEntries(['/api', '/admin'].map((path) => [path, process.env.GO_WEB_URL || 'http://127.0.0.1:8080'])) },
});
