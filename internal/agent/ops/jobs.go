package ops

import (
	"context"
	"encoding/json"
)

type listArgs struct {
	Limit int `json:"limit"`
}

type idArgs struct {
	ID int64 `json:"id"`
}

func init() {
	register("job.list", opSpec{h: func(ctx context.Context, s *Service, c *Call, raw json.RawMessage) (any, int64, error) {
		if err := requireAdmin(c); err != nil {
			return nil, 0, err
		}
		a, err := decode[listArgs](raw)
		if err != nil {
			return nil, 0, err
		}
		j, err := s.State.ListJobs(ctx, a.Limit)
		return j, 0, err
	}})
	register("job.get", opSpec{h: func(ctx context.Context, s *Service, c *Call, raw json.RawMessage) (any, int64, error) {
		if err := requireAdmin(c); err != nil {
			return nil, 0, err
		}
		a, err := decode[idArgs](raw)
		if err != nil {
			return nil, 0, err
		}
		j, err := s.State.GetJob(ctx, a.ID)
		return j, 0, notFoundOr(err, "iş")
	}})
	register("audit.list", opSpec{h: func(ctx context.Context, s *Service, c *Call, raw json.RawMessage) (any, int64, error) {
		if err := requireAdmin(c); err != nil {
			return nil, 0, err
		}
		a, err := decode[listArgs](raw)
		if err != nil {
			return nil, 0, err
		}
		e, err := s.State.ListAudit(ctx, a.Limit)
		return e, 0, err
	}})
}
