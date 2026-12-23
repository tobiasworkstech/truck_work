-- A payout for a job can be paid through a provider only once the job is known
-- to be completed. Jobs completed before that was recorded are marked from
-- payout-svc's own records: only jobs.completed creates a draft payout, so a
-- payout still in draft, or whose amount was set while it was one, is for a
-- completed job. payout-svc also re-reads the retained jobs.completed events.
INSERT INTO payout_job_drivers AS d (job_id, driver_id, completed)
SELECT p.job_id, p.driver_id, true
FROM payouts p
WHERE p.job_id IS NOT NULL
  AND (p.status = 'draft' OR EXISTS (
        SELECT 1 FROM audit_log a
        WHERE a.resource_id = p.id AND a.action = 'payout.set_amount' AND a.before->>'status' = 'draft'))
ON CONFLICT (job_id) DO UPDATE SET completed = true
    WHERE d.driver_id = EXCLUDED.driver_id AND NOT d.released;
