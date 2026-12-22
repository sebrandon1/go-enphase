package lib

import (
	"context"
	"net/url"
	"strconv"
)

// evPath builds /api/v4/systems/{id}/ev_charger/... after validating the IDs.
func evPath(systemID, serial, suffix string) (string, error) {
	if err := validateSystemID(systemID); err != nil {
		return "", err
	}
	p := CloudBaseURL + "/api/v4/systems/" + systemID + "/ev_charger"
	if serial != "" {
		if err := validateSerial(serial); err != nil {
			return "", err
		}
		p += "/" + url.PathEscape(serial)
	}
	return p + suffix, nil
}

// ListEVChargers lists the IQ EV chargers in a system.
func (c *Client) ListEVChargers(systemID string) ([]EVCharger, error) {
	return c.ListEVChargersCtx(context.Background(), systemID)
}

// ListEVChargersCtx lists the IQ EV chargers in a system, respecting the context.
func (c *Client) ListEVChargersCtx(ctx context.Context, systemID string) ([]EVCharger, error) {
	u, err := evPath(systemID, "", "/devices")
	if err != nil {
		return nil, err
	}
	var r struct {
		Devices map[string][]EVCharger `json:"devices"`
	}
	if err := c.cloudGetCtx(ctx, u, &r); err != nil {
		return nil, err
	}
	return flatten(r.Devices), nil
}

// EVSessionOptions filters GetEVSessions. Zero values use the API defaults.
type EVSessionOptions struct {
	StartDate, EndDate string // YYYY-MM-DD
	Offset, Limit      int
}

// GetEVSessions returns a charger's charging sessions.
func (c *Client) GetEVSessions(systemID, serial string, opts EVSessionOptions) ([]EVSession, error) {
	return c.GetEVSessionsCtx(context.Background(), systemID, serial, opts)
}

// GetEVSessionsCtx returns a charger's charging sessions, respecting the context.
func (c *Client) GetEVSessionsCtx(ctx context.Context, systemID, serial string, opts EVSessionOptions) ([]EVSession, error) {
	u, err := evPath(systemID, serial, "/sessions")
	if err != nil {
		return nil, err
	}
	params := map[string]string{}
	if opts.StartDate != "" {
		params["start_date"] = opts.StartDate
	}
	if opts.EndDate != "" {
		params["end_date"] = opts.EndDate
	}
	if opts.Offset > 0 {
		params["offset"] = strconv.Itoa(opts.Offset)
	}
	if opts.Limit > 0 {
		params["limit"] = strconv.Itoa(opts.Limit)
	}
	var r struct {
		Sessions []EVSession `json:"sessions"`
	}
	if err := c.cloudGetWithParamsCtx(ctx, u, params, &r); err != nil {
		return nil, err
	}
	return r.Sessions, nil
}

// GetEVSchedules returns a charger's charging schedules.
func (c *Client) GetEVSchedules(systemID, serial string) ([]EVSchedule, error) {
	return c.GetEVSchedulesCtx(context.Background(), systemID, serial)
}

// GetEVSchedulesCtx returns a charger's charging schedules, respecting the context.
func (c *Client) GetEVSchedulesCtx(ctx context.Context, systemID, serial string) ([]EVSchedule, error) {
	u, err := evPath(systemID, serial, "/schedules")
	if err != nil {
		return nil, err
	}
	var r struct {
		Schedules []EVSchedule `json:"charger_schedules"`
	}
	if err := c.cloudGetCtx(ctx, u, &r); err != nil {
		return nil, err
	}
	return r.Schedules, nil
}

// GetEVLifetime returns daily EV charging energy (Wh) for a charger.
func (c *Client) GetEVLifetime(systemID, serial, startDate, endDate string) (*EVLifetime, error) {
	return c.GetEVLifetimeCtx(context.Background(), systemID, serial, startDate, endDate)
}

// GetEVLifetimeCtx returns daily EV charging energy, respecting the context.
func (c *Client) GetEVLifetimeCtx(ctx context.Context, systemID, serial, startDate, endDate string) (*EVLifetime, error) {
	u, err := evPath(systemID, serial, "/lifetime")
	if err != nil {
		return nil, err
	}
	params := map[string]string{}
	if startDate != "" {
		params["start_date"] = startDate
	}
	if endDate != "" {
		params["end_date"] = endDate
	}
	var r EVLifetime
	if err := c.cloudGetWithParamsCtx(ctx, u, params, &r); err != nil {
		return nil, err
	}
	return &r, nil
}
