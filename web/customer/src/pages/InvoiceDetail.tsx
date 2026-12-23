import { useQuery } from '@tanstack/react-query';
import { Link, useParams } from 'react-router-dom';
import { invoicesApi } from '../api/invoices';
import { ErrorBox } from '../components/ErrorBox';
import { HeldNotice } from '../components/HeldNotice';
import { PaymentCard } from '../components/PaymentCard';
import { StatusBadge } from '../components/StatusBadge';
import { useState } from 'react';
import { isProcessing, PROCESSING_REFRESH_MS } from '../util/payment';

const HELD_REFRESH_MS = 10_000;

export function InvoiceDetail() {
  const { id = '' } = useParams();
  const [downloadError, setDownloadError] = useState<Error | null>(null);
  const [isDownloading, setIsDownloading] = useState(false);
  const q = useQuery({
    queryKey: ['customer-invoice', id],
    queryFn: () => invoicesApi.get(id),
    enabled: !!id,
    // While held, the answer to the dispute releases it without any action here.
    refetchInterval: (query) => {
      const data = query.state.data;
      if (!data) return false;
      return isProcessing(data) ? PROCESSING_REFRESH_MS : data.on_hold ? HELD_REFRESH_MS : false;
    },
  });

  if (q.isLoading) return <p className="muted">Loading invoice...</p>;
  // A failed refresh keeps the invoice on screen.
  if (q.error && !q.data) return <ErrorBox error={q.error} />;
  if (!q.data) return null;

  const invoice = q.data;

  return (
    <>
      <div className="card">
        <div className="row" style={{ justifyContent: 'space-between', marginBottom: 12 }}>
          <Link to="/invoices" className="muted">Back to invoices</Link>
          {invoice.on_hold ? <span className="badge pending">On hold</span> : <StatusBadge status={invoice.status} />}
        </div>
        <h2>Invoice {invoice.id.slice(0, 8)}</h2>
        <dl className="kv">
          <dt>Amount</dt>
          <dd>{currency(invoice.amount)}</dd>
          <dt>Job</dt>
          <dd>
            {invoice.job_id ? (
              <Link to={`/jobs/${invoice.job_id}`}>{invoice.job_id}</Link>
            ) : (
              'Not linked'
            )}
          </dd>
          <dt>Customer</dt>
          <dd>{invoice.customer_id ?? 'Not linked'}</dd>
          <dt>Created</dt>
          <dd>{new Date(invoice.created_at).toLocaleString()}</dd>
          <dt>Updated</dt>
          <dd>{new Date(invoice.updated_at).toLocaleString()}</dd>
          <dt>Invoice ID</dt>
          <dd><code>{invoice.id}</code></dd>
        </dl>
      </div>

      {invoice.on_hold && <HeldNotice jobId={invoice.job_id} />}
      <PaymentCard key={invoice.id} invoice={invoice} />

      <div className="card">
        <h2>Documents</h2>
        <ErrorBox error={downloadError} />
        <button
          disabled={isDownloading}
          onClick={async () => {
            setDownloadError(null);
            setIsDownloading(true);
            try {
              await invoicesApi.downloadPdf(invoice.id);
            } catch (err) {
              setDownloadError(err instanceof Error ? err : new Error(String(err)));
            } finally {
              setIsDownloading(false);
            }
          }}
        >
          {isDownloading ? 'Downloading...' : 'Download PDF'}
        </button>
      </div>
    </>
  );
}

function currency(amount: number) {
  return amount.toLocaleString(undefined, {
    style: 'currency',
    currency: 'USD',
  });
}
