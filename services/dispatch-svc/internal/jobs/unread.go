package jobs

import (
	"context"
	"fmt"

	"github.com/google/uuid"
)

// unread counts, per job, the other side's messages since reader last read.
// driverSide counts staff messages, and only those sent since the driver was
// given the job.
func (r *Repo) unread(ctx context.Context, jobIDs []uuid.UUID, reader string, driverSide bool) (map[uuid.UUID]int, error) {
	other := "driver"
	if driverSide {
		other = "staff"
	}
	rows, err := r.pool.Query(ctx, `
		SELECT m.job_id, count(*)
		FROM job_messages m
		JOIN jobs j ON j.id = m.job_id
		LEFT JOIN job_message_reads rd ON rd.job_id = m.job_id AND rd.reader = $2
		WHERE m.job_id = ANY($1) AND m.sender = $3
		  AND (rd.last_read_at IS NULL OR m.created_at > rd.last_read_at)
		  AND (NOT $4::bool OR j.driver_since IS NULL OR m.created_at >= j.driver_since)
		GROUP BY m.job_id`, jobIDs, reader, other, driverSide)
	if err != nil {
		return nil, fmt.Errorf("unread messages: %w", err)
	}
	defer rows.Close()
	out := map[uuid.UUID]int{}
	for rows.Next() {
		var id uuid.UUID
		var n int
		if err := rows.Scan(&id, &n); err != nil {
			return nil, fmt.Errorf("unread messages: %w", err)
		}
		out[id] = n
	}
	return out, rows.Err()
}

// Unread fills UnreadMessages on jobs.
func (s *Service) Unread(ctx context.Context, jobs []*Job, reader string, driverSide bool) error {
	if len(jobs) == 0 {
		return nil
	}
	ids := make([]uuid.UUID, len(jobs))
	for i, j := range jobs {
		ids[i] = j.ID
	}
	counts, err := s.repo.unread(ctx, ids, reader, driverSide)
	if err != nil {
		return err
	}
	for _, j := range jobs {
		n := counts[j.ID]
		j.UnreadMessages = &n
	}
	return nil
}
