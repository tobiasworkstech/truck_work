import { useQuery } from '@tanstack/react-query';
import { Link, useParams } from 'react-router-dom';
import { invoicesApi } from '../api/invoices';
import { ErrorBox } from '../components/ErrorBox';
import { StatusBadge } from '../components/StatusBadge';
import { useState } from 'react';

export function InvoiceDetail() {
  const { id = '' } = useParams();
  const [downloadError, setDownloadError] = useState<Error | null>(null);
  const [isDownloading, setIsDownloading] = useState(false);
  const q = useQuery({
    queryKey: ['customer-invoice', id],
    queryFn: () => invoicesApi.get(id),
    enabled: !!id,
  });

  if (q.isLoading) return <p className="muted">Loading invoice...</p>;
  if (q.error) return <ErrorBox error={q.error} />;
  if (!q.data) return null;

  const invoice = q.data;

  return (
    <>
      <div className="card">
        <div className="row" style={{ justifyContent: 'space-between', marginBottom: 12 }}>
          <Link to="/invoices" className="muted">Back to invoices</Link>
          <StatusBadge status={invoice.status} />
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
