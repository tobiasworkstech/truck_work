import { defineConfig } from 'vite';
import react from '@vitejs/plugin-react';

const dispatchTarget = process.env.DISPATCH_URL ?? 'http://localhost:8081';
const invoiceTarget = process.env.INVOICE_URL ?? 'http://localhost:8085';

export default defineConfig({
  plugins: [react()],
  server: {
    port: 5175,
    host: true,
    proxy: {
      '/api/dispatch': {
        target: dispatchTarget,
        changeOrigin: true,
        rewrite: (p) => p.replace(/^\/api\/dispatch/, ''),
      },
      '/api/invoices': {
        target: invoiceTarget,
        changeOrigin: true,
        rewrite: (p) => p.replace(/^\/api\/invoices/, ''),
      },
    },
  },
});
