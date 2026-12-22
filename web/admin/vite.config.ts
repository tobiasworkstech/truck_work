import { defineConfig } from 'vite';
import react from '@vitejs/plugin-react';

const dispatchTarget = process.env.DISPATCH_URL ?? 'http://localhost:8081';
const ticketTarget = process.env.TICKET_URL ?? 'http://localhost:8082';
const trackingTarget = process.env.TRACKING_URL ?? 'http://localhost:8083';
const truckTarget = process.env.TRUCK_URL ?? 'http://localhost:8084';
const invoiceTarget = process.env.INVOICE_URL ?? 'http://localhost:8085';
const payoutTarget = process.env.PAYOUT_URL ?? 'http://localhost:8086';

export default defineConfig({
  plugins: [react()],
  server: {
    port: 5173,
    proxy: {
      '/api/dispatch': {
        target: dispatchTarget,
        changeOrigin: true,
        rewrite: (p) => p.replace(/^\/api\/dispatch/, ''),
      },
      '/api/tickets': {
        target: ticketTarget,
        changeOrigin: true,
        rewrite: (p) => p.replace(/^\/api\/tickets/, ''),
      },
      '/api/tracking': {
        target: trackingTarget,
        changeOrigin: true,
        rewrite: (p) => p.replace(/^\/api\/tracking/, '/tracking'),
      },
      '/api/trucks': {
        target: truckTarget,
        changeOrigin: true,
        rewrite: (p) => p.replace(/^\/api\/trucks/, '/trucks'),
      },
      '/api/invoices': {
        target: invoiceTarget,
        changeOrigin: true,
        rewrite: (p) => p.replace(/^\/api\/invoices/, '/invoices'),
      },
      '/api/payouts': {
        target: payoutTarget,
        changeOrigin: true,
        rewrite: (p) => p.replace(/^\/api\/payouts/, '/payouts'),
      },
    },
  },
});
